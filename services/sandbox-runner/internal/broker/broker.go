package broker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/segmentio/kafka-go"
	"github.com/trading-bench/sandbox-runner/internal/config"
)

// Event is the shared schema for both initial submission events (published by
// upload-api) and status-update events (published by this service).
// A non-empty ArchivePath identifies a submission event.
type Event struct {
	SubmissionID string    `json:"submission_id"`
	ContestantID string    `json:"contestant_id,omitempty"`
	Language     string    `json:"language,omitempty"`
	ArchivePath  string    `json:"archive_path,omitempty"`
	SubmittedAt  time.Time `json:"submitted_at,omitempty"`
	Status       string    `json:"status,omitempty"`
	Message      string    `json:"message,omitempty"`
	HostPort     int       `json:"host_port,omitempty"`
	ContainerID  string    `json:"container_id,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

// IsSubmission reports whether this event is an initial code submission
// rather than a status-update published by sandbox-runner itself.
func (e Event) IsSubmission() bool { return e.ArchivePath != "" }

// Publisher writes status-update events back to the submissions topic.
type Publisher struct {
	w *kafka.Writer
}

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

// PublishStatus emits a status-update event keyed on the submission ID.
func (p *Publisher) PublishStatus(ctx context.Context, e Event) error {
	e.UpdatedAt = time.Now().UTC()
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}
	return p.w.WriteMessages(ctx, kafka.Message{
		Key:   []byte(e.SubmissionID),
		Value: data,
	})
}

func (p *Publisher) Close() error { return p.w.Close() }
