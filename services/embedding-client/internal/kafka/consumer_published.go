package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/twmb/franz-go/pkg/kgo"

	"embedding-client/internal/embed"
	"embedding-client/internal/milvus"
)

// PublishedConsumer consumes post.published events and embeds+indexes each post.
type PublishedConsumer struct {
	client    *kgo.Client
	processor *PublishedProcessor
}

// NewPublishedConsumer creates a Kafka consumer for the post.published topic.
func NewPublishedConsumer(brokers string, e embed.Client, m milvus.Writer) (*PublishedConsumer, error) {
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(strings.Split(brokers, ",")...),
		kgo.ConsumerGroup("embedding-published-workers"),
		kgo.ConsumeTopics("post.published"),
		kgo.FetchMaxWait(500),
	)
	if err != nil {
		return nil, fmt.Errorf("published consumer: %w", err)
	}
	return &PublishedConsumer{
		client:    cl,
		processor: NewPublishedProcessor(e, m),
	}, nil
}

// Run starts the event loop. Blocks until ctx is cancelled.
func (c *PublishedConsumer) Run(ctx context.Context) {
	defer c.client.Close()
	log.Println("[consumer-published] started, listening on post.published")

	for {
		fetches := c.client.PollFetches(ctx)
		if ctx.Err() != nil {
			log.Println("[consumer-published] context cancelled — shutting down")
			return
		}
		if errs := fetches.Errors(); len(errs) > 0 {
			for _, e := range errs {
				log.Printf("[consumer-published] fetch error topic=%s partition=%d: %v",
					e.Topic, e.Partition, e.Err)
			}
		}

		fetches.EachRecord(func(rec *kgo.Record) {
			var evt PostEvent
			if err := json.Unmarshal(rec.Value, &evt); err != nil {
				log.Printf("[consumer-published] bad record offset=%d: %v", rec.Offset, err)
				return
			}
			if err := c.processor.ProcessPublished(ctx, evt); err != nil {
				log.Printf("[consumer-published] processing failed post=%s: %v", evt.PostID, err)
				// Do NOT return error to Kafka — message is consumed (at-least-once delivery)
				// Retry would re-embed on next post.edited event from post-service
			}
		})
		c.client.AllowRebalance()
	}
}
