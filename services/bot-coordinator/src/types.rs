use serde::{Deserialize, Serialize};

/// Mirrors the BotCommand consumed by bot-worker.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BotCommand {
    pub command_type: String,
    pub submission_id: String,
    pub target_url: String,
    pub load_profile: LoadProfile,
    pub worker_id: String,
}

/// Mirrors the LoadProfile in bot-worker.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct LoadProfile {
    pub profile_type: String,
    pub initial_bots: u32,
    pub target_bots: u32,
    pub orders_per_second: u32,
    pub duration_secs: u32,
    pub step_interval_secs: u32,
}

/// Submission status document written by upload-api / sandbox-runner under
/// "submission:{id}". Only the fields the coordinator needs are deserialised.
#[derive(Debug, Deserialize)]
pub struct SubmissionStatus {
    pub submission_id: String,
    pub status: String,
    #[serde(default)]
    pub host_port: u16,
}

/// Benchmark run state stored under "run:{submission_id}".
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct RunState {
    pub run_id: String,
    pub submission_id: String,
    pub status: String, // "running" | "completed"
    pub current_profile: String,
    pub started_at: u64, // unix seconds
    pub profiles_completed: Vec<String>,
}

/// Subset of bot-worker's TelemetrySnapshot needed to detect run completion.
/// Full wire format: infra/schemas/telemetry.json.
#[derive(Debug, Deserialize)]
pub struct TelemetrySnapshot {
    pub submission_id: String,
    /// "incremental" | "final"
    #[serde(rename = "type")]
    pub snapshot_type: String,
    /// Must match the active profile: bots from the PREVIOUS profile publish
    /// staggered finals while draining, which would otherwise be mistaken
    /// for the current profile's completion.
    pub profile_type: String,
}

/// Event published to "submission-events" when all profiles are done.
/// Carries no archive_path, so sandbox-runner's consumer skips it.
#[derive(Debug, Serialize)]
pub struct ScoringReadyEvent {
    pub submission_id: String,
    pub status: String, // "scoring-ready"
    pub run_id: String,
    pub updated_at_ns: u64,
}
