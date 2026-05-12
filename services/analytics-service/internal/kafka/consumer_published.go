package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/twmb/franz-go/pkg/kgo"

	"analytics-service/internal/db"
)

// PublishedEvent is the schema for records published to the `post.published` topic.
// Only fields relevant to analytics are included.
type PublishedEvent struct {
	PostID   string   `json:"post_id"`
	AuthorID string   `json:"author_id"`
	Hashtags []string `json:"hashtags"`
}

// PublishedConsumer consumes post.published events and updates hashtag counters.
type PublishedConsumer struct {
	client    *kgo.Client
	processor *PublishedProcessor
}

// NewPublishedConsumer creates a Kafka consumer for the post.published topic.
func NewPublishedConsumer(brokers string, d db.Store) (*PublishedConsumer, error) {
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(strings.Split(brokers, ",")...),
		kgo.ConsumerGroup("analytics-published-workers"),
		kgo.ConsumeTopics("post.published"),
		kgo.FetchMaxWait(500),
	)
	if err != nil {
		return nil, fmt.Errorf("published consumer: %w", err)
	}
	return &PublishedConsumer{
		client:    cl,
		processor: NewPublishedProcessor(d),
	}, nil
}

// Run starts the event loop. Blocks until ctx is cancelled.
func (c *PublishedConsumer) Run(ctx context.Context) {
	defer c.client.Close()

	for {
		fetches := c.client.PollFetches(ctx)
		if ctx.Err() != nil {
			return
		}
		if errs := fetches.Errors(); len(errs) > 0 {
			for _, e := range errs {
				log.Printf("published consumer fetch error: %v", e.Err)
			}
		}

		fetches.EachRecord(func(rec *kgo.Record) {
			var evt PublishedEvent
			if err := json.Unmarshal(rec.Value, &evt); err != nil {
				log.Printf("published: bad record: %v", err)
				return
			}
			c.processor.ProcessPublished(ctx, evt) //nolint:errcheck
		})
		c.client.AllowRebalance()
	}
}
