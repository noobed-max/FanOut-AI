package kafka

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"feed-service/internal/fanout"
	"feed-service/internal/model"
)

// Consumer wraps a franz-go client and a fanout processor.
type Consumer struct {
	client  *kgo.Client
	fanout  *fanout.Fanout
	topic   string
	group   string
	handler func(ctx context.Context, evt model.PostEvent) error
}

// NewPublishedConsumer creates a Kafka consumer for topic post.published.
// Group: feed-published-workers
func NewPublishedConsumer(brokers string, fo *fanout.Fanout) (*Consumer, error) {
	addrs := strings.Split(brokers, ",")
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(addrs...),
		kgo.ConsumerGroup("feed-published-workers"),
		kgo.ConsumeTopics("post.published"),
		kgo.FetchMaxWait(1*time.Second),
	)
	if err != nil {
		return nil, err
	}
	c := &Consumer{client: cl, fanout: fo, topic: "post.published", group: "feed-published-workers"}
	c.handler = fo.ProcessPublished
	return c, nil
}

// NewInvalidateConsumer creates a Kafka consumer for topic feed.invalidate.
// Group: feed-invalidate-workers
func NewInvalidateConsumer(brokers string, fo *fanout.Fanout) (*Consumer, error) {
	addrs := strings.Split(brokers, ",")
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(addrs...),
		kgo.ConsumerGroup("feed-invalidate-workers"),
		kgo.ConsumeTopics("feed.invalidate"),
		kgo.FetchMaxWait(1*time.Second),
	)
	if err != nil {
		return nil, err
	}
	c := &Consumer{client: cl, fanout: fo, topic: "feed.invalidate", group: "feed-invalidate-workers"}
	c.handler = fo.ProcessInvalidate
	return c, nil
}

// Run starts the consumer poll loop. Blocks until ctx is cancelled.
func (c *Consumer) Run(ctx context.Context) {
	defer c.client.Close()
	log.Printf("[kafka] consumer group %q started on topic %q", c.group, c.topic)

	for {
		fetches := c.client.PollFetches(ctx)
		if ctx.Err() != nil {
			return
		}
		if errs := fetches.Errors(); len(errs) > 0 {
			for _, e := range errs {
				log.Printf("[kafka] fetch error on %s: %v", c.topic, e.Err)
			}
		}

		fetches.EachRecord(func(rec *kgo.Record) {
			var evt model.PostEvent
			if err := json.Unmarshal(rec.Value, &evt); err != nil {
				log.Printf("[kafka] unmarshal error: %v", err)
				return
			}
			if err := c.handler(ctx, evt); err != nil {
				log.Printf("[kafka] handler error on %s: %v", c.topic, err)
			}
		})

		// Signal Kafka that this batch has been processed — allows rebalance
		c.client.AllowRebalance()
	}
}

// Close shuts down the consumer client.
func (c *Consumer) Close() {
	c.client.Close()
}
