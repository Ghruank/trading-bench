mod profiles;
mod types;
mod worker;

use std::sync::Arc;
use std::time::Duration;

use rdkafka::config::ClientConfig;
use rdkafka::consumer::{Consumer, StreamConsumer};
use rdkafka::message::Message;
use rdkafka::producer::FutureProducer;
use redis::aio::MultiplexedConnection;
use tokio::sync::watch;
use tracing::{error, info, warn};

use types::BotCommand;

#[tokio::main]
async fn main() {
    tracing_subscriber::fmt()
        .with_max_level(tracing::Level::INFO)
        .json()
        .init();

    let brokers = std::env::var("REDPANDA_BROKERS").unwrap_or_else(|_| "localhost:9092".to_owned());

    let consumer: StreamConsumer = ClientConfig::new()
        .set("bootstrap.servers", &brokers)
        .set("group.id", "bot-workers")
        .set("enable.auto.commit", "true")
        .set("auto.offset.reset", "earliest")
        .set("session.timeout.ms", "30000")
        .set("heartbeat.interval.ms", "3000")
        .create()
        .expect("failed to create Kafka consumer");

    consumer
        .subscribe(&["bot-commands"])
        .expect("failed to subscribe to bot-commands");

    let producer: Arc<FutureProducer> = Arc::new(
        ClientConfig::new()
            .set("bootstrap.servers", &brokers)
            .set("message.timeout.ms", "10000")
            .create()
            .expect("failed to create Kafka producer"),
    );

    // Optional Redis connection for capturing the order log + contestant fills
    // (consumed by telemetry-ingester's correctness validator). A connection
    // failure is non-fatal: load generation proceeds without capture.
    let redis_addr = std::env::var("REDIS_ADDR").unwrap_or_else(|_| "localhost:6379".to_owned());
    let redis_conn: Option<MultiplexedConnection> = match redis::Client::open(format!(
        "redis://{redis_addr}"
    )) {
        Ok(client) => match client.get_multiplexed_async_connection().await {
            Ok(conn) => {
                info!(redis_addr = %redis_addr, "connected to redis for order-log/fills capture");
                Some(conn)
            }
            Err(e) => {
                warn!(err = %e, "redis connection failed — order log/fills will not be captured");
                None
            }
        },
        Err(e) => {
            warn!(err = %e, "invalid redis url — order log/fills will not be captured");
            None
        }
    };

    info!(brokers = %brokers, "bot-worker started, consuming bot-commands");

    // Shutdown sender for the currently active run (replaced on each "start").
    let mut active_stop: Option<watch::Sender<bool>> = None;

    loop {
        let msg = match consumer.recv().await {
            Ok(m) => m,
            Err(e) => {
                error!(err = %e, "consumer error — retrying in 1s");
                tokio::time::sleep(Duration::from_secs(1)).await;
                continue;
            }
        };

        let payload = match msg.payload() {
            Some(p) => p,
            None => {
                warn!("empty message, skipping");
                continue;
            }
        };

        let cmd: BotCommand = match serde_json::from_slice(payload) {
            Ok(c) => c,
            Err(e) => {
                warn!(err = %e, "failed to parse bot command, skipping");
                continue;
            }
        };

        info!(
            command_type = %cmd.command_type,
            submission_id = %cmd.submission_id,
            "received bot command"
        );

        match cmd.command_type.as_str() {
            "start" => {
                // Cancel any in-progress run before starting a new one.
                if let Some(prev) = active_stop.take() {
                    info!("start: stopping previous run");
                    let _ = prev.send(true);
                }

                let (stop_tx, stop_rx) = watch::channel(false);
                active_stop = Some(stop_tx);

                let producer_clone = Arc::clone(&producer);
                let redis_clone = redis_conn.clone();
                let cmd_clone = cmd.clone();
                tokio::spawn(async move {
                    run_profile(cmd_clone, producer_clone, redis_clone, stop_rx).await;
                });
            }
            "stop" => match active_stop.take() {
                Some(tx) => {
                    info!(submission_id = %cmd.submission_id, "stop: signalling bots");
                    let _ = tx.send(true);
                }
                None => warn!(submission_id = %cmd.submission_id, "stop: no active run"),
            },
            other => warn!(command_type = %other, "unknown command type"),
        }
    }
}

async fn run_profile(
    cmd: BotCommand,
    producer: Arc<FutureProducer>,
    redis: Option<MultiplexedConnection>,
    stop_rx: watch::Receiver<bool>,
) {
    let p = &cmd.load_profile;
    info!(
        profile_type = %p.profile_type,
        submission_id = %cmd.submission_id,
        target_url = %cmd.target_url,
        "run_profile: starting"
    );

    match p.profile_type.as_str() {
        "steady" => {
            profiles::steady_state(
                &cmd.submission_id,
                &cmd.worker_id,
                &cmd.target_url,
                p,
                producer,
                redis,
                stop_rx,
            )
            .await
        }
        "stepup" => {
            profiles::step_up(
                &cmd.submission_id,
                &cmd.worker_id,
                &cmd.target_url,
                p,
                producer,
                redis,
                stop_rx,
            )
            .await
        }
        "spike" => {
            profiles::spike_to_failure(
                &cmd.submission_id,
                &cmd.worker_id,
                &cmd.target_url,
                p,
                producer,
                redis,
                stop_rx,
            )
            .await
        }
        other => {
            warn!(profile_type = %other, "unknown profile type — defaulting to steady");
            profiles::steady_state(
                &cmd.submission_id,
                &cmd.worker_id,
                &cmd.target_url,
                p,
                producer,
                redis,
                stop_rx,
            )
            .await
        }
    }

    info!(submission_id = %cmd.submission_id, "run_profile: complete");
}
