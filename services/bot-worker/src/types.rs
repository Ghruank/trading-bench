use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum OrderType {
    Limit,
    Market,
    Cancel,
}

impl std::fmt::Display for OrderType {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            OrderType::Limit => write!(f, "limit"),
            OrderType::Market => write!(f, "market"),
            OrderType::Cancel => write!(f, "cancel"),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Side {
    Buy,
    Sell,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Order {
    pub order_id: String,
    pub order_type: OrderType,
    pub side: Side,
    pub price: Option<f64>,
    pub quantity: f64,
    pub timestamp_ns: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Fill {
    pub maker_order_id: String,
    pub taker_order_id: String,
    pub price: f64,
    pub quantity: f64,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BotCommand {
    pub command_type: String,
    pub submission_id: String,
    pub target_url: String,
    pub load_profile: LoadProfile,
    pub worker_id: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct LoadProfile {
    pub profile_type: String,
    pub initial_bots: u32,
    pub target_bots: u32,
    pub orders_per_second: u32,
    pub duration_secs: u32,
    pub step_interval_secs: u32,
}

/// Per-order latency observation; available for callers that want raw samples.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct LatencySample {
    pub submission_id: String,
    pub worker_id: String,
    pub order_id: String,
    pub latency_ns: u64,
    pub order_type: String,
    pub timestamp_ns: u64,
}

/// Histogram snapshot published to the "bot-telemetry" Redpanda topic every
/// 5 seconds ("incremental") and once when a bot exits ("final").
/// Wire format documented in infra/schemas/telemetry.json — keep in sync.
/// The histogram is cumulative; sample_count/tps/error/timeout are per-window.
#[derive(Debug, Serialize, Deserialize)]
pub struct TelemetrySnapshot {
    /// "incremental" or "final"
    #[serde(rename = "type")]
    pub snapshot_type: String,
    pub submission_id: String,
    pub worker_id: String,
    pub profile_type: String,
    pub window_start_ns: u64,
    pub window_end_ns: u64,
    pub sample_count: u64,
    /// V2-encoded HdrHistogram bytes, base64-encoded. Cumulative.
    pub histogram_b64: String,
    pub p50_ns: u64,
    pub p90_ns: u64,
    pub p99_ns: u64,
    pub tps_achieved: f64,
    pub error_count: u64,
    pub timeout_count: u64,
}
