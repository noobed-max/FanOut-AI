package kafka

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

// PostEvent is the Kafka message payload emitted on post lifecycle changes.
// Every downstream consumer (feed, analytics, embedding) reads this schema.
type PostEvent struct {
	EventType   string     `json:"event_type"` // published | edited | deleted | viewed
	PostID      string     `json:"post_id"`
	AuthorID    string     `json:"author_id"`
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Excerpt     string     `json:"excerpt"`
	Hashtags    []string   `json:"hashtags"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	Timestamp   time.Time  `json:"timestamp"`
}

// Producer is the interface for emitting Kafka events.
// Kept minimal — callers only need Publish and Close.
type Producer interface {
	Publish(ctx context.Context, topic string, event PostEvent) error
	Close()
}

// franzProducer wraps a franz-go client.
type franzProducer struct {
	client *kgo.Client
}

// New creates a Kafka producer connected to the given comma-separated brokers.
func New(brokers string) (Producer, error) {
	addrs := strings.Split(brokers, ",")
	client, err := kgo.NewClient(
		kgo.SeedBrokers(addrs...),
		// RequiredAcks: wait for leader + in-sync replicas before ack.
		// Ensures events are durable even if a broker restarts.
		kgo.RequiredAcks(kgo.AllISRAcks()),
		// Allow automatic retries on transient errors.
		kgo.ProduceRequestTimeout(10*time.Second),
	)
	if err != nil {
		return nil, err
	}
	return &franzProducer{client: client}, nil
}

// Publish synchronously produces one record and waits for broker acknowledgment.
// The post ID is used as the partition key so all events for one post land
// on the same partition (preserving order for downstream consumers).
func (p *franzProducer) Publish(ctx context.Context, topic string, event PostEvent) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	record := &kgo.Record{
		Topic: topic,
		Key:   []byte(event.PostID),
		Value: payload,
	}
	return p.client.ProduceSync(ctx, record).FirstErr()
}

// Close flushes pending records and shuts down the client cleanly.
func (p *franzProducer) Close() {
	p.client.Close()
}
