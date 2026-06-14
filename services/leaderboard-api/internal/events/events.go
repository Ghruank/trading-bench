// Package events consumes the submission-events topic to (a) keep the
// contestant cache populated — contestant_id lives only on this topic, not in
// the Redis submission record — and (b) broadcast live status_update frames to
// WebSocket clients.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/segmentio/kafka-go"

	"github.com/trading-bench/leaderboard-api/internal/cache"
	"github.com/trading-bench/leaderboard-api/internal/hub"
	"github.com/trading-bench/leaderboard-api/internal/model"
)

// event is the superset schema carried on submission-events: upload-api
// submission events (contestant_id, no status) and sandbox-runner /
// bot-coordinator status updates (status/message, no contestant_id).
type event struct {
	SubmissionID string `json:"submission_id"`
	ContestantID string `json:"contestant_id"`
	Status       string `json:"status"`
	Message      string `json:"message"`
}

// Consumer reads submission-events.
type Consumer struct {
	reader    *kafka.Reader
	cache     *cache.Contestants
	hub       *hub.Hub
	startedAt time.Time
}

// New builds a Consumer. It uses a unique consumer group per process so it
// always reads the topic from the beginning — that rebuilds the full
// contestant cache on every start. Only events newer than process start are
// broadcast as status updates (older ones merely backfill the cache), so a
// restart doesn't replay stale status frames to clients.
func New(brokers []string, topic string, c *cache.Contestants, h *hub.Hub) *Consumer {
	group := fmt.Sprintf("leaderboard-api-%d", time.Now().UnixNano())
	return &Consumer{
		reader: kafka.NewReader(kafka.ReaderConfig{
			Brokers:     brokers,
			Topic:       topic,
			GroupID:     group,
			StartOffset: kafka.FirstOffset,
			MinBytes:    1,
			MaxBytes:    10e6,
		}),
		cache:     c,
		hub:       h,
		startedAt: time.Now(),
	}
}

// Run consumes until ctx is cancelled.
func (c *Consumer) Run(ctx context.Context) error {
	slog.Info("submission-events consumer started", "topic", c.reader.Config().Topic)
	for {
		msg, err := c.reader.ReadMessage(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			slog.Error("read submission event", "err", err)
			continue
		}

		var e event
		if err := json.Unmarshal(msg.Value, &e); err != nil {
			continue // unmodelled payload shape
		}

		c.cache.Set(e.SubmissionID, e.ContestantID)

		// Broadcast only live status changes (skip the historical backfill and
		// the initial upload-api events, which carry no status).
		if e.Status != "" && msg.Time.After(c.startedAt) {
			frame, err := json.Marshal(model.StatusUpdate{
				Type:         "status_update",
				SubmissionID: e.SubmissionID,
				Status:       e.Status,
				Message:      e.Message,
			})
			if err == nil {
				c.hub.Broadcast(frame)
			}
		}
	}
}

// Close shuts down the reader.
func (c *Consumer) Close() error { return c.reader.Close() }
