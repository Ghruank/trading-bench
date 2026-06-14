mod config;
mod coordinator;
mod types;

use std::time::Duration;

use rdkafka::config::ClientConfig;
use rdkafka::producer::FutureProducer;
use redis::aio::MultiplexedConnection;
use redis::AsyncCommands;
use tracing::{error, info, warn};

use config::Config;
use types::SubmissionStatus;

#[tokio::main]
async fn main() {
    tracing_subscriber::fmt()
        .with_max_level(tracing::Level::INFO)
        .json()
        .init();

    let cfg = Config::load();
    info!(?cfg, "bot-coordinator starting");

    let redis_client = redis::Client::open(cfg.redis_url()).expect("invalid redis url");
    let redis = redis_client
        .get_multiplexed_async_connection()
        .await
        .expect("failed to connect to redis");

    let producer: FutureProducer = ClientConfig::new()
        .set("bootstrap.servers", &cfg.redpanda_brokers)
        .set("message.timeout.ms", "10000")
        .create()
        .expect("failed to create kafka producer");

    info!("trigger loop started — polling redis every 3s");

    let mut ticker = tokio::time::interval(Duration::from_secs(3));
    loop {
        ticker.tick().await;
        if let Err(e) = poll_once(&cfg, redis.clone(), &producer).await {
            error!(err = %e, "poll iteration failed");
        }
    }
}

/// One trigger-loop iteration: find "running" submissions without an
/// existing benchmark run and start one for each.
async fn poll_once(
    cfg: &Config,
    mut redis: MultiplexedConnection,
    producer: &FutureProducer,
) -> redis::RedisResult<()> {
    // Collect keys first: the scan iterator borrows the connection.
    let keys: Vec<String> = {
        let mut iter = redis.scan_match::<_, String>("submission:*").await?;
        let mut keys = Vec::new();
        while let Some(key) = iter.next_item().await {
            keys.push(key);
        }
        keys
    };

    for key in keys {
        let raw: Option<String> = redis.get(&key).await?;
        let Some(raw) = raw else { continue };

        let Ok(sub) = serde_json::from_str::<SubmissionStatus>(&raw) else {
            warn!(key = %key, "unparseable submission record, skipping");
            continue;
        };

        if sub.status != "running" {
            continue;
        }
        if sub.host_port == 0 {
            warn!(submission_id = %sub.submission_id, "running submission has no host_port, skipping");
            continue;
        }

        // Claim the run atomically: SET NX loses to an existing run key,
        // which covers both completed runs and races between iterations.
        let claimed: bool = redis::cmd("SET")
            .arg(coordinator::run_key(&sub.submission_id))
            .arg(r#"{"status":"claiming"}"#)
            .arg("NX")
            .query_async(&mut redis)
            .await?;

        if !claimed {
            continue;
        }

        info!(
            submission_id = %sub.submission_id,
            host_port = sub.host_port,
            "new running submission — starting benchmark"
        );

        tokio::spawn(coordinator::run_benchmark(
            cfg.clone(),
            redis.clone(),
            producer.clone(),
            sub.submission_id,
            sub.host_port,
        ));
    }

    Ok(())
}
