use std::sync::Arc;
use std::time::Duration;

use rdkafka::producer::FutureProducer;
use redis::aio::MultiplexedConnection;
use tokio::sync::watch;
use tokio::task::JoinSet;
use tokio::time::Instant;
use tracing::info;

use crate::types::LoadProfile;
use crate::worker::BotWorker;

// ── steady_state ──────────────────────────────────────────────────────────────

/// Spawns `profile.initial_bots` bots all at once and runs them for
/// `profile.duration_secs`.  Exits early if `stop_rx` fires.
pub async fn steady_state(
    submission_id: &str,
    worker_id: &str,
    target_url: &str,
    profile: &LoadProfile,
    producer: Arc<FutureProducer>,
    redis: Option<MultiplexedConnection>,
    stop_rx: watch::Receiver<bool>,
) {
    let duration = Duration::from_secs(profile.duration_secs as u64);
    info!(
        n_bots = profile.initial_bots,
        duration_secs = profile.duration_secs,
        "steady_state: starting"
    );

    let (shutdown_tx, _shutdown_rx) = watch::channel(false);
    let mut set: JoinSet<()> = JoinSet::new();

    for bot_id in 0..profile.initial_bots {
        spawn_bot(
            &mut set,
            &shutdown_tx,
            bot_id,
            submission_id,
            worker_id,
            target_url,
            profile,
            &producer,
            redis.clone(),
            duration,
        );
    }

    drain_with_stop(&mut set, &shutdown_tx, stop_rx).await;
    info!("steady_state: complete");
}

// ── step_up ───────────────────────────────────────────────────────────────────

/// Starts with `initial_bots`, then adds a cohort every `step_interval_secs`
/// until `target_bots` is reached or `duration_secs` elapses.
///
/// Records the bot count at which p99 crosses 1 s ("failure point") implicitly
/// through the histogram data published by each bot.
pub async fn step_up(
    submission_id: &str,
    worker_id: &str,
    target_url: &str,
    profile: &LoadProfile,
    producer: Arc<FutureProducer>,
    redis: Option<MultiplexedConnection>,
    mut stop_rx: watch::Receiver<bool>,
) {
    let total_duration = Duration::from_secs(profile.duration_secs as u64);
    let step_interval = Duration::from_secs(profile.step_interval_secs.max(1) as u64);

    let n_steps = (profile.duration_secs / profile.step_interval_secs.max(1)).max(1);
    let step_size = if profile.target_bots > profile.initial_bots {
        ((profile.target_bots - profile.initial_bots) / n_steps).max(1)
    } else {
        0
    };

    info!(
        initial_bots = profile.initial_bots,
        target_bots = profile.target_bots,
        step_size,
        n_steps,
        "step_up: starting"
    );

    let (shutdown_tx, _shutdown_rx) = watch::channel(false);
    let mut set: JoinSet<()> = JoinSet::new();
    let deadline = Instant::now() + total_duration;

    // Spawn the initial cohort.
    let mut active_bots = 0u32;
    for bot_id in 0..profile.initial_bots {
        spawn_bot(
            &mut set,
            &shutdown_tx,
            bot_id,
            submission_id,
            worker_id,
            target_url,
            profile,
            &producer,
            redis.clone(),
            total_duration,
        );
        active_bots += 1;
    }

    // Step up on a ticker until the deadline.
    let mut ticker = tokio::time::interval(step_interval);
    ticker.tick().await; // consume the immediate first tick

    loop {
        tokio::select! {
            _ = ticker.tick() => {
                let now = Instant::now();
                if now >= deadline || step_size == 0 || active_bots >= profile.target_bots {
                    break;
                }
                let remaining = deadline.saturating_duration_since(now);
                let end_id = (active_bots + step_size).min(profile.target_bots);
                for bot_id in active_bots..end_id {
                    spawn_bot(
                        &mut set,
                        &shutdown_tx,
                        bot_id,
                        submission_id,
                        worker_id,
                        target_url,
                        profile,
                        &producer,
                        redis.clone(),
                        remaining,
                    );
                }
                active_bots = end_id;
                info!(active_bots, "step_up: cohort added");
            }
            _ = tokio::time::sleep_until(deadline) => {
                info!("step_up: duration elapsed");
                break;
            }
            _ = stop_rx.changed() => {
                info!("step_up: stop signal received");
                break;
            }
        }
    }

    let _ = shutdown_tx.send(true);
    while set.join_next().await.is_some() {}
    info!("step_up: complete");
}

// ── spike_to_failure ──────────────────────────────────────────────────────────

/// Spawns all `target_bots` simultaneously at t=0, intentionally
/// overwhelming the contestant system.  Latency degradation and error
/// rate are captured through each bot's histogram.
pub async fn spike_to_failure(
    submission_id: &str,
    worker_id: &str,
    target_url: &str,
    profile: &LoadProfile,
    producer: Arc<FutureProducer>,
    redis: Option<MultiplexedConnection>,
    stop_rx: watch::Receiver<bool>,
) {
    let duration = Duration::from_secs(profile.duration_secs as u64);
    info!(
        target_bots = profile.target_bots,
        "spike_to_failure: spawning all bots simultaneously"
    );

    let (shutdown_tx, _shutdown_rx) = watch::channel(false);
    let mut set: JoinSet<()> = JoinSet::new();

    for bot_id in 0..profile.target_bots {
        spawn_bot(
            &mut set,
            &shutdown_tx,
            bot_id,
            submission_id,
            worker_id,
            target_url,
            profile,
            &producer,
            redis.clone(),
            duration,
        );
    }
    info!(
        n_bots = profile.target_bots,
        "spike_to_failure: all bots spawned"
    );

    drain_with_stop(&mut set, &shutdown_tx, stop_rx).await;
    info!("spike_to_failure: complete");
}

// ── helpers ───────────────────────────────────────────────────────────────────

#[allow(clippy::too_many_arguments)]
fn spawn_bot(
    set: &mut JoinSet<()>,
    shutdown_tx: &watch::Sender<bool>,
    bot_id: u32,
    submission_id: &str,
    worker_id: &str,
    target_url: &str,
    profile: &LoadProfile,
    producer: &Arc<FutureProducer>,
    redis: Option<MultiplexedConnection>,
    duration: Duration,
) {
    let mut bot = BotWorker::new(
        bot_id,
        submission_id.to_owned(),
        worker_id.to_owned(),
        profile.profile_type.clone(),
        target_url.to_owned(),
        profile.orders_per_second,
        Arc::clone(producer),
        redis,
    );
    let stop_rx = shutdown_tx.subscribe();
    set.spawn(async move { bot.run(duration, stop_rx).await });
}

/// Wait for all tasks in `set` to finish naturally, or propagate a stop signal
/// if `stop_rx` fires, then drain.
async fn drain_with_stop(
    set: &mut JoinSet<()>,
    shutdown_tx: &watch::Sender<bool>,
    mut stop_rx: watch::Receiver<bool>,
) {
    loop {
        tokio::select! {
            result = set.join_next() => {
                if result.is_none() {
                    return; // all bots finished naturally
                }
            }
            _ = stop_rx.changed() => {
                info!("drain_with_stop: stop signal, sending shutdown to all bots");
                let _ = shutdown_tx.send(true);
                break;
            }
        }
    }
    // Wait for bots to publish their final snapshots before returning.
    while set.join_next().await.is_some() {}
}
