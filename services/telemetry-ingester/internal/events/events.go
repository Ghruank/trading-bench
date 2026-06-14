// Package events consumes submission-events and fires the scoring pipeline on
// "scoring-ready" events.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/segmentio/kafka-go"

	"github.com/trading-bench/telemetry-ingester/internal/config"
	"github.com/trading-bench/telemetry-ingester/internal/trigger"
	"github.com/trading-bench/telemetry-ingester/internal/types"
)

// Consumer watches submission-events for scoring-ready signals.
type Consumer struct {
	reader   *kafka.Reader
	pipeline *trigger.Pipeline
}

// New builds the submission-events consumer.
func New(cfg *config.Config, pipeline *trigger.Pipeline) *Consumer {
	return &Consumer{
		reader: kafka.NewReader(kafka.ReaderConfig{
			Brokers:  cfg.RedpandaBrokers,
			Topic:    cfg.EventsTopic,
			GroupID:  cfg.EventsGroup,
			MinBytes: 1,
			MaxBytes: 10e6,
		}),
		pipeline: pipeline,
	}
}

// Run consumes until ctx is cancelled.
func (c *Consumer) Run(ctx context.Context) error {
	slog.Info("events consumer started", "topic", c.reader.Config().Topic, "group", c.reader.Config().GroupID)
	for {
		msg, err := c.reader.ReadMessage(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			slog.Error("read submission event", "err", err)
			continue
		}

		var evt types.SubmissionEvent
		if err := json.Unmarshal(msg.Value, &evt); err != nil {
			// The topic also carries submission/status payloads we don't model.
			continue
		}
		if !evt.IsScoringReady() {
			continue
		}
		c.pipeline.OnScoringReady(ctx, evt.SubmissionID, evt.RunID)
	}
}

// Close shuts down the Kafka reader.
func (c *Consumer) Close() error { return c.reader.Close() }
