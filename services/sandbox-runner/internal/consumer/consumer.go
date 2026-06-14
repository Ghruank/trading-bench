package consumer

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/segmentio/kafka-go"
	"github.com/trading-bench/sandbox-runner/internal/broker"
	"github.com/trading-bench/sandbox-runner/internal/config"
)

// Processor handles a single submission event.
type Processor interface {
	Process(ctx context.Context, event broker.Event)
}

// Run starts a blocking Kafka consumer loop. It fetches messages one at a time,
// skips status-update events published by sandbox-runner itself (identified by
// the absence of ArchivePath), and calls proc.Process synchronously so the
// consumer naturally back-pressures when the pipeline is busy.
//
// The loop exits when ctx is cancelled.
func Run(ctx context.Context, cfg *config.Config, proc Processor, log *slog.Logger) {
	r := kafka.NewReader(kafka.ReaderConfig{
		Brokers:     cfg.RedpandaBrokers,
		Topic:       cfg.SubmissionsTopic,
		GroupID:     "sandbox-runner",
		StartOffset: kafka.FirstOffset,
		// Keep the partition assignment alive during long builds.
		HeartbeatInterval: 3 * time.Second,
		SessionTimeout:    30 * time.Second,
		// Offset commits are explicit (FetchMessage + CommitMessages) so that
		// a crash mid-build causes the message to be redelivered on restart.
		CommitInterval: 0,
	})
	defer r.Close()

	log.Info("consumer started", "topic", cfg.SubmissionsTopic, "group", "sandbox-runner")

	for {
		msg, err := r.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return // normal shutdown
			}
			log.Error("fetch error — retrying in 1s", "err", err)
			time.Sleep(time.Second)
			continue
		}

		var event broker.Event
		if err = json.Unmarshal(msg.Value, &event); err != nil {
			log.Error("unmarshal error — skipping message", "err", err, "offset", msg.Offset)
			_ = r.CommitMessages(ctx, msg)
			continue
		}

		if !event.IsSubmission() {
			// Status-update event — published by us or another consumer; skip.
			_ = r.CommitMessages(ctx, msg)
			continue
		}

		log.Info("processing submission",
			"submission_id", event.SubmissionID,
			"language", event.Language,
			"contestant_id", event.ContestantID,
		)

		proc.Process(ctx, event)

		// Commit only after the pipeline fully handles the event. If the
		// service crashes during processing, the message will be redelivered.
		if err = r.CommitMessages(ctx, msg); err != nil && ctx.Err() == nil {
			log.Warn("commit error", "err", err)
		}
	}
}
