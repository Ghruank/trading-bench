// Package types holds the wire structs the ingester consumes off Redpanda.
package types

// TelemetrySnapshot mirrors infra/schemas/telemetry.json — the message
// bot-worker publishes to the "bot-telemetry" topic. The histogram is the
// bot's full CUMULATIVE HdrHistogram (base64 V2 bytes); sample_count,
// tps_achieved, error_count and timeout_count are per-window deltas.
type TelemetrySnapshot struct {
	// Type is "incremental" (periodic) or "final" (last snapshot of a profile).
	Type          string  `json:"type"`
	SubmissionID  string  `json:"submission_id"`
	WorkerID      string  `json:"worker_id"`
	ProfileType   string  `json:"profile_type"`
	WindowStartNs uint64  `json:"window_start_ns"`
	WindowEndNs   uint64  `json:"window_end_ns"`
	SampleCount   uint64  `json:"sample_count"`
	HistogramB64  string  `json:"histogram_b64"`
	P50Ns         int64   `json:"p50_ns"`
	P90Ns         int64   `json:"p90_ns"`
	P99Ns         int64   `json:"p99_ns"`
	TPSAchieved   float64 `json:"tps_achieved"`
	ErrorCount    uint64  `json:"error_count"`
	TimeoutCount  uint64  `json:"timeout_count"`
}

// IsFinal reports whether this is a bot's terminal snapshot for a profile.
func (t TelemetrySnapshot) IsFinal() bool { return t.Type == "final" }

// SubmissionEvent is the subset of the "submission-events" payloads the
// ingester cares about: the "scoring-ready" event bot-coordinator publishes
// when all profiles for a run are complete (see bot-coordinator types.rs).
type SubmissionEvent struct {
	SubmissionID string `json:"submission_id"`
	Status       string `json:"status"`
	RunID        string `json:"run_id"`
}

// IsScoringReady reports whether this event signals that a run is ready to be
// validated and scored.
func (e SubmissionEvent) IsScoringReady() bool { return e.Status == "scoring-ready" }
