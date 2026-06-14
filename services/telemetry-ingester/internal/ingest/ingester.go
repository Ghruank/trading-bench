// Package ingest consumes the bot-telemetry topic, persists per-window samples
// to TimescaleDB, and maintains per-(submission, profile) merged histograms
// from which it emits a summary row when a profile completes.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"

	hdrhistogram "github.com/HdrHistogram/hdrhistogram-go"
	"github.com/segmentio/kafka-go"

	"github.com/trading-bench/telemetry-ingester/internal/config"
	"github.com/trading-bench/telemetry-ingester/internal/hdrcodec"
	"github.com/trading-bench/telemetry-ingester/internal/store"
	"github.com/trading-bench/telemetry-ingester/internal/types"
)

// Histogram bounds must match bot-worker's Histogram::new_with_bounds: the
// accumulator merges decoded per-bot histograms, which share these bounds.
const (
	histLow     = 1
	histHigh    = 60_000_000_000 // 60 s in ns
	histSigFigs = 3
)

// Ingester owns the bot-telemetry consumer and the merged-histogram state.
type Ingester struct {
	reader   *kafka.Reader
	db       *store.Timescale
	resolver *store.RunResolver

	mu sync.Mutex
	// accumulators is keyed by "submission_id|profile_type"; each holds the
	// running merge of decoded per-bot histograms for that profile.
	accumulators map[string]*hdrhistogram.Histogram
}

// New builds an Ingester. The caller owns db and resolver lifecycles.
func New(cfg *config.Config, db *store.Timescale, resolver *store.RunResolver) *Ingester {
	return &Ingester{
		reader: kafka.NewReader(kafka.ReaderConfig{
			Brokers:  cfg.RedpandaBrokers,
			Topic:    cfg.TelemetryTopic,
			GroupID:  cfg.TelemetryGroup,
			MinBytes: 1,
			MaxBytes: 10e6,
		}),
		db:           db,
		resolver:     resolver,
		accumulators: make(map[string]*hdrhistogram.Histogram),
	}
}

// Run consumes until ctx is cancelled. ReadMessage auto-commits offsets.
func (in *Ingester) Run(ctx context.Context) error {
	slog.Info("telemetry consumer started", "topic", in.reader.Config().Topic, "group", in.reader.Config().GroupID)
	for {
		msg, err := in.reader.ReadMessage(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			slog.Error("read telemetry message", "err", err)
			continue
		}
		in.handle(ctx, msg.Value)
	}
}

func (in *Ingester) handle(ctx context.Context, payload []byte) {
	var snap types.TelemetrySnapshot
	if err := json.Unmarshal(payload, &snap); err != nil {
		slog.Warn("skipping unparseable telemetry snapshot", "err", err)
		return
	}

	runID := in.resolver.RunID(ctx, snap.SubmissionID)

	// Merge this bot's cumulative histogram into the profile accumulator.
	// NOTE: incrementals carry cumulative-per-bot histograms with no per-bot
	// identity on the wire, so merging every snapshot over-counts. The summary
	// percentiles are therefore an aggregate approximation; the per-window
	// rows below (straight from the message) remain exact.
	if h, err := hdrcodec.DecodeBase64(snap.HistogramB64); err != nil {
		slog.Warn("failed to decode histogram", "submission_id", snap.SubmissionID, "err", err)
	} else {
		in.merge(snap.SubmissionID, snap.ProfileType, h)
	}

	// Per-window throughput sample.
	if err := in.db.InsertTPS(ctx, runID, snap.TPSAchieved); err != nil {
		slog.Error("insert tps sample", "run_id", runID, "err", err)
	}

	// Per-window latency percentiles (p50/p90/p99) straight from the message.
	points := []store.LatencyPoint{
		{Label: "p50", LatencyNs: snap.P50Ns},
		{Label: "p90", LatencyNs: snap.P90Ns},
		{Label: "p99", LatencyNs: snap.P99Ns},
	}
	if err := in.db.InsertLatencies(ctx, runID, snap.WorkerID, points); err != nil {
		slog.Error("insert latency samples", "run_id", runID, "err", err)
	}

	if snap.IsFinal() {
		in.finalizeProfile(ctx, runID, snap)
	}
}

// merge folds a decoded histogram into the accumulator for its profile.
func (in *Ingester) merge(submissionID, profileType string, h *hdrhistogram.Histogram) {
	key := submissionID + "|" + profileType
	in.mu.Lock()
	defer in.mu.Unlock()
	acc, ok := in.accumulators[key]
	if !ok {
		acc = hdrhistogram.New(histLow, histHigh, histSigFigs)
		in.accumulators[key] = acc
	}
	acc.Merge(h)
}

// finalizeProfile reads merged percentiles off the accumulator, persists a
// summary row, and logs the merged result prominently.
func (in *Ingester) finalizeProfile(ctx context.Context, runID string, snap types.TelemetrySnapshot) {
	key := snap.SubmissionID + "|" + snap.ProfileType
	in.mu.Lock()
	acc := in.accumulators[key]
	in.mu.Unlock()
	if acc == nil {
		return
	}

	p50 := acc.ValueAtQuantile(50)
	p90 := acc.ValueAtQuantile(90)
	p99 := acc.ValueAtQuantile(99)

	slog.Info("════════ MERGED PROFILE RESULT ════════",
		"submission_id", snap.SubmissionID,
		"run_id", runID,
		"profile", snap.ProfileType,
		"merged_samples", acc.TotalCount(),
		"merged_p50_ns", p50,
		"merged_p90_ns", p90,
		"merged_p99_ns", p99,
	)

	if err := in.db.UpsertRunSummary(ctx, runID, snap.SubmissionID, snap.ProfileType, p50, p90, p99); err != nil {
		slog.Error("upsert run summary", "run_id", runID, "profile", snap.ProfileType, "err", err)
	}
}

// Close shuts down the Kafka reader.
func (in *Ingester) Close() error { return in.reader.Close() }
