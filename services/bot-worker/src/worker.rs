use std::collections::VecDeque;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Arc;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use base64::{engine::general_purpose, Engine as _};
use hdrhistogram::{
    serialization::{Serializer, V2Serializer},
    Histogram,
};
use rand::{rngs::StdRng, Rng, SeedableRng};
use rdkafka::producer::{FutureProducer, FutureRecord};
use redis::aio::MultiplexedConnection;
use redis::AsyncCommands;
use reqwest::Client;
use serde::{Deserialize, Serialize};
use tokio::sync::{watch, Mutex};
use tokio::task::JoinHandle;
use tokio::time::{self, Instant};
use tracing::{debug, info, warn};
use uuid::Uuid;

use crate::types::{Fill, Order, OrderType, Side, TelemetrySnapshot};

const BASE_PRICE: f64 = 100.0;
const PRICE_BAND: f64 = 0.10;
const MAX_OPEN_ORDERS: usize = 1_000;

/// Per-window failure counters, reset to zero on each snapshot publish.
#[derive(Default)]
struct Counters {
    errors: AtomicU64,
    timeouts: AtomicU64,
}

/// Tracks the boundary between telemetry windows.
struct WindowState {
    window_start_ns: u64,
    prev_sample_count: u64,
}

/// Everything the periodic publisher and the final publish need to share.
struct Telemetry {
    histogram: Mutex<Histogram<u64>>,
    counters: Counters,
    window: Mutex<WindowState>,
    submission_id: String,
    worker_id: String,
    profile_type: String,
}

pub struct BotWorker {
    pub bot_id: u32,
    target_url: String,
    orders_per_second: u32,
    client: Client,
    /// Limit-order IDs we can cancel later; capped at MAX_OPEN_ORDERS.
    open_orders: VecDeque<String>,
    telemetry: Arc<Telemetry>,
    producer: Arc<FutureProducer>,
    /// Connection used to capture the order log + contestant fills for the
    /// correctness validator. `None` when Redis was unreachable at startup, in
    /// which case capture is silently skipped (the load test still runs).
    redis: Option<MultiplexedConnection>,
}

/// One entry of the Redis "orderlog:{submission_id}" list. Field names match
/// what telemetry-ingester's correctness validator reads (`type`/`sent_at_ns`),
/// which differ from the wire Order's (`order_type`/`timestamp_ns`).
#[derive(Serialize)]
struct OrderLogEntry<'a> {
    order_id: &'a str,
    #[serde(rename = "type")]
    order_type: &'a OrderType,
    side: &'a Side,
    price: Option<f64>,
    quantity: f64,
    sent_at_ns: u64,
}

/// Subset of the contestant's /order response we read: the optional fills array.
/// Unknown fields (order_id, status, ...) are ignored; absent fills default to
/// empty, so a contestant that returns no fills is handled transparently.
#[derive(Deserialize)]
struct OrderResponse {
    #[serde(default)]
    fills: Vec<Fill>,
}

impl BotWorker {
    #[allow(clippy::too_many_arguments)]
    pub fn new(
        bot_id: u32,
        submission_id: String,
        worker_id: String,
        profile_type: String,
        target_url: String,
        orders_per_second: u32,
        producer: Arc<FutureProducer>,
        redis: Option<MultiplexedConnection>,
    ) -> Self {
        // 1 ns – 60 s range, 3 significant figures.
        let histogram =
            Histogram::new_with_bounds(1, 60_000_000_000, 3).expect("valid histogram bounds");
        Self {
            bot_id,
            target_url,
            orders_per_second,
            client: Client::builder()
                .timeout(Duration::from_secs(30))
                .build()
                .expect("reqwest client"),
            open_orders: VecDeque::new(),
            telemetry: Arc::new(Telemetry {
                histogram: Mutex::new(histogram),
                counters: Counters::default(),
                window: Mutex::new(WindowState {
                    window_start_ns: now_ns(),
                    prev_sample_count: 0,
                }),
                submission_id,
                worker_id,
                profile_type,
            }),
            producer,
            redis,
        }
    }

    /// Drive the bot for `duration`, stopping early if `stop_rx` fires.
    /// Publishes a "final" histogram snapshot before returning.
    pub async fn run(&mut self, duration: Duration, stop_rx: watch::Receiver<bool>) {
        if self.orders_per_second == 0 {
            return;
        }

        let expected_interval_ns = 1_000_000_000u64 / self.orders_per_second as u64;

        // Spawn a background task that ships a snapshot every 5 s.
        let (pub_stop_tx, pub_stop_rx) = watch::channel(false);
        let pub_handle: JoinHandle<()> = {
            let telemetry = Arc::clone(&self.telemetry);
            let producer = Arc::clone(&self.producer);
            tokio::spawn(async move {
                periodic_publisher(telemetry, producer, pub_stop_rx).await;
            })
        };

        self.bot_loop(duration, expected_interval_ns, stop_rx).await;

        // Signal publisher to stop and wait for it to drain.
        let _ = pub_stop_tx.send(true);
        let _ = pub_handle.await;

        // Ship the final snapshot covering everything since the last window.
        publish_snapshot(&self.telemetry, &self.producer, self.bot_id, "final").await;
    }

    async fn bot_loop(
        &mut self,
        duration: Duration,
        expected_interval_ns: u64,
        mut stop_rx: watch::Receiver<bool>,
    ) {
        let interval = Duration::from_nanos(expected_interval_ns);
        let mut ticker = time::interval(interval);
        let deadline = Instant::now() + duration;
        // StdRng is Send; ThreadRng is not and cannot be held across await points.
        let mut rng = StdRng::from_entropy();

        loop {
            tokio::select! {
                _ = ticker.tick() => {
                    if Instant::now() >= deadline {
                        break;
                    }
                    self.send_order(expected_interval_ns, &mut rng).await;
                }
                _ = stop_rx.changed() => break,
            }
        }
    }

    async fn send_order(&mut self, expected_interval_ns: u64, rng: &mut impl Rng) {
        let order = self.pick_order(rng);
        let order_id = order.order_id.clone();
        let order_type_str = order.order_type.to_string();

        // Capture the order into the Redis order log BEFORE sending, in send
        // sequence, so the correctness validator can replay it. Done before the
        // latency clock starts so the Redis round-trip is excluded from the
        // measured request latency (measurement integrity).
        self.log_order(&order, now_ns()).await;

        let send_ns = now_ns();

        let result = self
            .client
            .post(format!("{}/order", self.target_url))
            .json(&order)
            .send()
            .await;

        let latency_ns = now_ns().saturating_sub(send_ns);

        {
            let mut hist = self.telemetry.histogram.lock().await;
            if latency_ns > expected_interval_ns {
                // Coordinated-omission correction: fill in the missed intervals.
                let _ = hist.record_correct(latency_ns, expected_interval_ns);
            } else {
                let _ = hist.record(latency_ns);
            }
        }

        match result {
            Ok(resp) if resp.status().is_success() => {
                // Pull any fills out of the response body for the validator.
                self.capture_fills(resp).await;
                if matches!(order.order_type, OrderType::Limit) {
                    self.open_orders.push_back(order_id.clone());
                    if self.open_orders.len() > MAX_OPEN_ORDERS {
                        self.open_orders.pop_front();
                    }
                }
                debug!(order_id = %order_id, order_type = %order_type_str, latency_ns, "acked");
            }
            Ok(resp) => {
                self.telemetry
                    .counters
                    .errors
                    .fetch_add(1, Ordering::Relaxed);
                warn!(order_id = %order_id, status = %resp.status(), "rejected");
            }
            Err(e) if e.is_timeout() => {
                self.telemetry
                    .counters
                    .timeouts
                    .fetch_add(1, Ordering::Relaxed);
                warn!(order_id = %order_id, "request timed out");
            }
            Err(e) => {
                self.telemetry
                    .counters
                    .errors
                    .fetch_add(1, Ordering::Relaxed);
                warn!(order_id = %order_id, err = %e, "request error");
            }
        }
    }

    /// RPUSH the order onto "orderlog:{submission_id}" in send order. No-op when
    /// Redis is unavailable; failures are logged but never abort the load test.
    async fn log_order(&mut self, order: &Order, sent_at_ns: u64) {
        let key = format!("orderlog:{}", self.telemetry.submission_id);
        let Some(conn) = self.redis.as_mut() else {
            return;
        };
        let entry = OrderLogEntry {
            order_id: &order.order_id,
            order_type: &order.order_type,
            side: &order.side,
            price: order.price,
            quantity: order.quantity,
            sent_at_ns,
        };
        let json = match serde_json::to_string(&entry) {
            Ok(j) => j,
            Err(e) => {
                warn!(err = %e, "failed to serialise order log entry");
                return;
            }
        };
        if let Err(e) = conn.rpush::<_, _, ()>(&key, json).await {
            warn!(err = %e, "RPUSH orderlog failed");
        }
    }

    /// Parse the contestant's /order response and RPUSH each returned fill onto
    /// "fills:{submission_id}". Absent/non-JSON bodies are skipped silently —
    /// a contestant that returns no fills simply yields no capture (the
    /// validator then awards partial credit).
    async fn capture_fills(&mut self, resp: reqwest::Response) {
        if self.redis.is_none() {
            return;
        }
        let parsed = match resp.json::<OrderResponse>().await {
            Ok(p) => p,
            Err(_) => return,
        };
        if parsed.fills.is_empty() {
            return;
        }
        let key = format!("fills:{}", self.telemetry.submission_id);
        let Some(conn) = self.redis.as_mut() else {
            return;
        };
        for fill in &parsed.fills {
            let json = match serde_json::to_string(fill) {
                Ok(j) => j,
                Err(_) => continue,
            };
            if let Err(e) = conn.rpush::<_, _, ()>(&key, json).await {
                warn!(err = %e, "RPUSH fills failed");
                break;
            }
        }
    }

    fn pick_order(&mut self, rng: &mut impl Rng) -> Order {
        let roll: f64 = rng.gen();
        let quantity: f64 = rng.gen_range(1.0..=100.0);
        let order_id = Uuid::new_v4().to_string();
        let ts = now_ns();

        // 60% limit buy | 20% limit sell | 15% market | 5% cancel
        if roll < 0.60 {
            Order {
                order_id,
                order_type: OrderType::Limit,
                side: Side::Buy,
                price: Some(random_price(rng)),
                quantity,
                timestamp_ns: ts,
            }
        } else if roll < 0.80 {
            Order {
                order_id,
                order_type: OrderType::Limit,
                side: Side::Sell,
                price: Some(random_price(rng)),
                quantity,
                timestamp_ns: ts,
            }
        } else if roll < 0.95 {
            Order {
                order_id,
                order_type: OrderType::Market,
                side: if rng.gen_bool(0.5) {
                    Side::Buy
                } else {
                    Side::Sell
                },
                price: None,
                quantity,
                timestamp_ns: ts,
            }
        } else {
            // Cancel — fall back to a limit buy if no open orders exist.
            match self.open_orders.pop_front() {
                Some(cancel_id) => Order {
                    order_id: cancel_id,
                    order_type: OrderType::Cancel,
                    side: Side::Buy, // ignored by the protocol for cancels
                    price: None,
                    quantity: 0.0,
                    timestamp_ns: ts,
                },
                None => Order {
                    order_id,
                    order_type: OrderType::Limit,
                    side: Side::Buy,
                    price: Some(random_price(rng)),
                    quantity,
                    timestamp_ns: ts,
                },
            }
        }
    }
}

// ── Background publisher ──────────────────────────────────────────────────────

async fn periodic_publisher(
    telemetry: Arc<Telemetry>,
    producer: Arc<FutureProducer>,
    mut stop_rx: watch::Receiver<bool>,
) {
    let mut ticker = time::interval(Duration::from_secs(5));
    ticker.tick().await; // skip the immediate first tick

    loop {
        tokio::select! {
            _ = ticker.tick() => {
                publish_snapshot(&telemetry, &producer, u32::MAX, "incremental").await;
            }
            _ = stop_rx.changed() => break,
        }
    }
}

/// Builds and publishes a snapshot per infra/schemas/telemetry.json.
/// The histogram is cumulative; sample_count / tps / error / timeout counts
/// cover only the window since the previous snapshot, and the window state
/// and counters are reset for the next one.
async fn publish_snapshot(
    telemetry: &Arc<Telemetry>,
    producer: &FutureProducer,
    bot_id: u32,
    snapshot_type: &str,
) {
    let snapshot = {
        let hist = telemetry.histogram.lock().await;
        let mut window = telemetry.window.lock().await;

        let now = now_ns();
        let total = hist.len();
        let sample_count = total.saturating_sub(window.prev_sample_count);
        let window_start_ns = window.window_start_ns;
        let window_secs = now.saturating_sub(window_start_ns) as f64 / 1e9;
        let tps_achieved = if window_secs > 0.0 {
            sample_count as f64 / window_secs
        } else {
            0.0
        };

        // Roll the window forward and drain the failure counters.
        window.prev_sample_count = total;
        window.window_start_ns = now;
        let error_count = telemetry.counters.errors.swap(0, Ordering::Relaxed);
        let timeout_count = telemetry.counters.timeouts.swap(0, Ordering::Relaxed);

        let mut buf = Vec::new();
        V2Serializer::new().serialize(&*hist, &mut buf).ok();

        TelemetrySnapshot {
            snapshot_type: snapshot_type.to_owned(),
            submission_id: telemetry.submission_id.clone(),
            worker_id: telemetry.worker_id.clone(),
            profile_type: telemetry.profile_type.clone(),
            window_start_ns,
            window_end_ns: now,
            sample_count,
            histogram_b64: general_purpose::STANDARD.encode(&buf),
            p50_ns: hist.value_at_quantile(0.50),
            p90_ns: hist.value_at_quantile(0.90),
            p99_ns: hist.value_at_quantile(0.99),
            tps_achieved,
            error_count,
            timeout_count,
        }
        // Both mutex guards dropped here — locks released before the kafka send.
    };

    let payload = match serde_json::to_string(&snapshot) {
        Ok(s) => s,
        Err(e) => {
            warn!(err = %e, "failed to serialise telemetry snapshot");
            return;
        }
    };

    let record = FutureRecord::to("bot-telemetry")
        .key(&snapshot.submission_id)
        .payload(&payload);

    match producer.send(record, Duration::from_secs(5)).await {
        Ok(_) => info!(
            submission_id = %snapshot.submission_id,
            worker_id = %snapshot.worker_id,
            bot_id,
            snapshot_type,
            p99_ns = snapshot.p99_ns,
            sample_count = snapshot.sample_count,
            tps = snapshot.tps_achieved,
            "telemetry snapshot published"
        ),
        Err((e, _)) => warn!(err = %e, "failed to publish telemetry snapshot"),
    }
}

// ── Helpers ───────────────────────────────────────────────────────────────────

pub fn now_ns() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos() as u64
}

fn random_price(rng: &mut impl Rng) -> f64 {
    BASE_PRICE * (1.0 + rng.gen_range(-PRICE_BAND..=PRICE_BAND))
}
