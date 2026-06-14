package broker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/segmentio/kafka-go"
	"github.com/trading-bench/upload-api/internal/config"
)

// SubmissionEvent is the payload written to the "submission-events" topic.
type SubmissionEvent struct {
	SubmissionID string    `json:"submission_id"`
	ContestantID string    `json:"contestant_id"`
	Language     string    `json:"language"`
	ArchivePath  string    `json:"archive_path"`
	SubmittedAt  time.Time `json:"submitted_at"`
}

// Publisher wraps a kafka-go Writer with a typed Publish method.
type Publisher struct {
	w *kafka.Writer
}

// NewPublisher creates a Publisher connected to the brokers in cfg.
// The underlying Writer dials lazily on first write, so no error is returned here.
func NewPublisher(cfg *config.Config) *Publisher {
	return &Publisher{
		w: &kafka.Writer{
			Addr:                   kafka.TCP(cfg.RedpandaBrokers...),
			Topic:                  cfg.SubmissionsTopic,
			Balancer:               &kafka.LeastBytes{},
			WriteTimeout:           10 * time.Second,
			RequiredAcks:           kafka.RequireOne,
			AllowAutoTopicCreation: false,
		},
	}
}

// Publish serialises event to JSON and writes it to Redpanda.
// The submission_id is used as the Kafka message key to ensure ordering
// within a partition for the same submission.
func (p *Publisher) Publish(ctx context.Context, event SubmissionEvent) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}
	return p.w.WriteMessages(ctx, kafka.Message{
		Key:   []byte(event.SubmissionID),
		Value: payload,
	})
}

// Close shuts down the underlying writer, flushing pending messages.
func (p *Publisher) Close() error {
	return p.w.Close()
}
