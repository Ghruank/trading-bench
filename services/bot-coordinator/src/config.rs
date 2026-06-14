#[derive(Debug, Clone)]
pub struct Config {
    pub redpanda_brokers: String,
    pub redis_addr: String,
    #[allow(dead_code)] // informational for now; workers share a consumer group
    pub bot_workers_count: u32,
    pub steady_duration_secs: u32,
    pub stepup_duration_secs: u32,
    pub spike_duration_secs: u32,
    /// Host used to reach contestant containers. "localhost" standalone;
    /// "host.docker.internal" when the coordinator is containerised (DooD —
    /// contestant ports are bound on the host, not in this container).
    pub target_host: String,
}

impl Config {
    pub fn load() -> Self {
        Self {
            redpanda_brokers: env_or("REDPANDA_BROKERS", "localhost:9092"),
            redis_addr: env_or("REDIS_ADDR", "localhost:6379"),
            bot_workers_count: env_u32("BOT_WORKERS_COUNT", 4),
            steady_duration_secs: env_u32("STEADY_DURATION_SECS", 60),
            stepup_duration_secs: env_u32("STEPUP_DURATION_SECS", 120),
            spike_duration_secs: env_u32("SPIKE_DURATION_SECS", 30),
            target_host: env_or("TARGET_HOST", "localhost"),
        }
    }

    pub fn redis_url(&self) -> String {
        format!("redis://{}", self.redis_addr)
    }
}

fn env_or(key: &str, default: &str) -> String {
    std::env::var(key).unwrap_or_else(|_| default.to_owned())
}

fn env_u32(key: &str, default: u32) -> u32 {
    std::env::var(key)
        .ok()
        .and_then(|v| v.parse().ok())
        .unwrap_or(default)
}
