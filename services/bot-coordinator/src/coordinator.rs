use std::time::{Duration, SystemTime, UNIX_EPOCH};

use rdkafka::config::ClientConfig;
use rdkafka::consumer::{Consumer, StreamConsumer};
use rdkafka::message::Message;
use rdkafka::producer::{FutureProducer, FutureRecord};
use redis::aio::MultiplexedConnection;
use redis::AsyncCommands;
use tracing::{info, warn};
use uuid::Uuid;

use crate::config::Config;
use crate::types::{BotCommand, LoadProfile, RunState, ScoringReadyEvent, TelemetrySnapshot};

const WORKER_ID: &str = "coordinator";

/// Runs the full three-profile benchmark sequence for one submission.
/// The "run:{id}" key has already been claimed (SET NX) by the caller.
pub async fn run_benchmark(
    cfg: Config,
    mut redis: MultiplexedConnection,
    producer: FutureProducer,
    submission_id: String,
    host_port: u16,
) {
    let run_id = Uuid::new_v4().to_string();
    let target_url = format!("http://{}:{}", cfg.target_host, host_port);

    let mut run = RunState {
        run_id: run_id.clone(),
        submission_id: submission_id.clone(),
        status: "running".to_owned(),
        current_profile: String::new(),
        started_at: now_secs(),
        profiles_completed: Vec::new(),
    };

    info!(submission_id = %submission_id, run_id = %run_id, target_url = %target_url, "benchmark run starting");

    for profile in profiles(&cfg) {
        let name = profile.profile_type.clone();
        run.current_profile = name.clone();
        save_run(&mut redis, &run).await;

        run_profile(&cfg, &producer, &submission_id, &target_url, &profile).await;

        run.profiles_completed.push(name);
        save_run(&mut redis, &run).await;
    }

    // All profiles done — mark completed and announce scoring readiness.
    run.status = "completed".to_owned();
    run.current_profile = String::new();
    save_run(&mut redis, &run).await;

    publish_scoring_ready(&producer, &submission_id, &run_id).await;
    info!(submission_id = %submission_id, run_id = %run_id, "benchmark run completed");
}

/// Publishes the "start" command, waits for a "final" telemetry snapshot
/// (or times out at duration + 30 s), then publishes "stop".
async fn run_profile(
    cfg: &Config,
    producer: &FutureProducer,
    submission_id: &str,
    target_url: &str,
    profile: &LoadProfile,
) {
    info!(
        submission_id,
        profile = %profile.profile_type,
        duration_secs = profile.duration_secs,
        "profile starting"
    );

    // Subscribe BEFORE publishing the start command so the final snapshot
    // cannot slip past us. Unique group id per profile run: each wait gets
    // its own offsets, starting from latest.
    let consumer = match telemetry_consumer(cfg, submission_id) {
        Ok(c) => Some(c),
        Err(e) => {
            warn!(err = %e, "telemetry consumer unavailable — will rely on timeout only");
            None
        }
    };

    publish_command(producer, submission_id, target_url, profile, "start").await;

    let wait = Duration::from_secs(profile.duration_secs as u64 + 30);
    let got_final = match &consumer {
        Some(c) => wait_for_final(c, submission_id, &profile.profile_type, wait).await,
        None => {
            tokio::time::sleep(wait).await;
            false
        }
    };

    if got_final {
        info!(submission_id, profile = %profile.profile_type, "final telemetry received");
    } else {
        warn!(submission_id, profile = %profile.profile_type, "timed out waiting for final telemetry");
    }

    // Always send stop: idempotent cleanup for stragglers either way.
    publish_command(producer, submission_id, target_url, profile, "stop").await;
}

/// Blocks until a "final" snapshot for `submission_id` AND `profile_type`
/// arrives on bot-telemetry, or `timeout` elapses. Matching the profile is
/// essential: bots from the previous profile drain asynchronously and publish
/// late finals that must not count for the profile currently running.
async fn wait_for_final(
    consumer: &StreamConsumer,
    submission_id: &str,
    profile_type: &str,
    timeout: Duration,
) -> bool {
    let deadline = tokio::time::Instant::now() + timeout;

    loop {
        let remaining = deadline.saturating_duration_since(tokio::time::Instant::now());
        if remaining.is_zero() {
            return false;
        }

        let msg = match tokio::time::timeout(remaining, consumer.recv()).await {
            Ok(Ok(m)) => m,
            Ok(Err(e)) => {
                warn!(err = %e, "telemetry consume error");
                tokio::time::sleep(Duration::from_secs(1)).await;
                continue;
            }
            Err(_) => return false, // deadline hit
        };

        let Some(payload) = msg.payload() else { continue };
        let Ok(snap) = serde_json::from_slice::<TelemetrySnapshot>(payload) else {
            continue;
        };

        if snap.submission_id == submission_id
            && snap.snapshot_type == "final"
            && snap.profile_type == profile_type
        {
            return true;
        }
    }
}

// ── Profile definitions ───────────────────────────────────────────────────────

fn profiles(cfg: &Config) -> Vec<LoadProfile> {
    vec![
        // Steady state: 50 bots, 100 orders/sec/bot.
        LoadProfile {
            profile_type: "steady".to_owned(),
            initial_bots: 50,
            target_bots: 50,
            orders_per_second: 100,
            duration_secs: cfg.steady_duration_secs,
            step_interval_secs: 0,
        },
        // Step-up: 10 bots, +10 every 15 s, up to 200.
        LoadProfile {
            profile_type: "stepup".to_owned(),
            initial_bots: 10,
            target_bots: 200,
            orders_per_second: 100,
            duration_secs: cfg.stepup_duration_secs,
            step_interval_secs: 15,
        },
        // Spike: 500 bots simultaneously.
        LoadProfile {
            profile_type: "spike".to_owned(),
            initial_bots: 500,
            target_bots: 500,
            orders_per_second: 100,
            duration_secs: cfg.spike_duration_secs,
            step_interval_secs: 0,
        },
    ]
}

// ── Kafka helpers ─────────────────────────────────────────────────────────────

fn telemetry_consumer(
    cfg: &Config,
    submission_id: &str,
) -> Result<StreamConsumer, rdkafka::error::KafkaError> {
    let consumer: StreamConsumer = ClientConfig::new()
        .set("bootstrap.servers", &cfg.redpanda_brokers)
        // Unique group per wait so offsets never carry over between profiles.
        .set("group.id", format!("bot-coordinator-{}-{}", submission_id, Uuid::new_v4()))
        .set("auto.offset.reset", "latest")
        .set("enable.auto.commit", "true")
        .create()?;
    consumer.subscribe(&["bot-telemetry"])?;
    Ok(consumer)
}

async fn publish_command(
    producer: &FutureProducer,
    submission_id: &str,
    target_url: &str,
    profile: &LoadProfile,
    command_type: &str,
) {
    let cmd = BotCommand {
        command_type: command_type.to_owned(),
        submission_id: submission_id.to_owned(),
        target_url: target_url.to_owned(),
        load_profile: profile.clone(),
        worker_id: WORKER_ID.to_owned(),
    };
    let payload = serde_json::to_string(&cmd).expect("BotCommand serialises");

    let record = FutureRecord::to("bot-commands")
        .key(submission_id)
        .payload(&payload);

    match producer.send(record, Duration::from_secs(10)).await {
        Ok(_) => info!(submission_id, command_type, profile = %profile.profile_type, "bot command published"),
        Err((e, _)) => warn!(err = %e, command_type, "failed to publish bot command"),
    }
}

async fn publish_scoring_ready(producer: &FutureProducer, submission_id: &str, run_id: &str) {
    let event = ScoringReadyEvent {
        submission_id: submission_id.to_owned(),
        status: "scoring-ready".to_owned(),
        run_id: run_id.to_owned(),
        updated_at_ns: now_ns(),
    };
    let payload = serde_json::to_string(&event).expect("event serialises");

    let record = FutureRecord::to("submission-events")
        .key(submission_id)
        .payload(&payload);

    match producer.send(record, Duration::from_secs(10)).await {
        Ok(_) => info!(submission_id, run_id, "scoring-ready event published"),
        Err((e, _)) => warn!(err = %e, "failed to publish scoring-ready event"),
    }
}

// ── Redis helpers ─────────────────────────────────────────────────────────────

pub fn run_key(submission_id: &str) -> String {
    format!("run:{submission_id}")
}

async fn save_run(redis: &mut MultiplexedConnection, run: &RunState) {
    let json = serde_json::to_string(run).expect("RunState serialises");
    if let Err(e) = redis
        .set::<_, _, ()>(run_key(&run.submission_id), json)
        .await
    {
        warn!(err = %e, submission_id = %run.submission_id, "failed to save run state");
    }
}

// ── Time helpers ──────────────────────────────────────────────────────────────

fn now_secs() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs()
}

fn now_ns() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos() as u64
}
