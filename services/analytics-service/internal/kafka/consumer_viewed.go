package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/twmb/franz-go/pkg/kgo"

	"analytics-service/internal/cache"
	"analytics-service/internal/db"
)

// ViewedEvent is the schema for records published to the `post.viewed` topic.
type ViewedEvent struct {
	PostID      string  `json:"post_id"`
	UserID      string  `json:"user_id"`
	PublishedAt float64 `json:"published_at"` // unix ms — schema compat, not used locally
}

// ViewedConsumer consumes post.viewed events and updates Valkey counters + PostgreSQL.
type ViewedConsumer struct {
	client    *kgo.Client
	processor *ViewedProcessor
}

// NewViewedConsumer creates a Kafka consumer for the post.viewed topic.
func NewViewedConsumer(brokers string, c cache.Store, d db.Store) (*ViewedConsumer, error) {
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(strings.Split(brokers, ",")...),
		kgo.ConsumerGroup("analytics-viewed-workers"),
		kgo.ConsumeTopics("post.viewed"),
		kgo.FetchMaxWait(500),
	)
	if err != nil {
		return nil, fmt.Errorf("viewed consumer: %w", err)
	}
	return &ViewedConsumer{
		client:    cl,
		processor: NewViewedProcessor(c, d),
	}, nil
}

// Run starts the event loop. Blocks until ctx is cancelled.
func (c *ViewedConsumer) Run(ctx context.Context) {
	defer c.client.Close()

	for {
		fetches := c.client.PollFetches(ctx)
		if ctx.Err() != nil {
			return
		}
		if errs := fetches.Errors(); len(errs) > 0 {
			for _, e := range errs {
				log.Printf("viewed consumer fetch error: %v", e.Err)
			}
		}

		fetches.EachRecord(func(rec *kgo.Record) {
			var evt ViewedEvent
			if err := json.Unmarshal(rec.Value, &evt); err != nil {
				log.Printf("viewed: bad record: %v", err)
				return
			}
			c.processor.ProcessViewed(ctx, evt) //nolint:errcheck
		})
		c.client.AllowRebalance()
	}
}
