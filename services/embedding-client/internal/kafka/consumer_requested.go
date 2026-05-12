package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/twmb/franz-go/pkg/kgo"

	"embedding-client/internal/embed"
)

// RequestedConsumer consumes embed.requested events (on-demand embed for search).
type RequestedConsumer struct {
	client    *kgo.Client
	processor *RequestedProcessor
}

// NewRequestedConsumer creates a Kafka consumer for the embed.requested topic.
func NewRequestedConsumer(brokers string, e embed.Client) (*RequestedConsumer, error) {
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(strings.Split(brokers, ",")...),
		kgo.ConsumerGroup("embed-requested-workers"),
		kgo.ConsumeTopics("embed.requested"),
		kgo.FetchMaxWait(500),
	)
	if err != nil {
		return nil, fmt.Errorf("requested consumer: %w", err)
	}
	return &RequestedConsumer{
		client:    cl,
		processor: NewRequestedProcessor(e),
	}, nil
}

// Run starts the event loop. Blocks until ctx is cancelled.
func (c *RequestedConsumer) Run(ctx context.Context) {
	defer c.client.Close()
	log.Println("[consumer-requested] started, listening on embed.requested")

	for {
		fetches := c.client.PollFetches(ctx)
		if ctx.Err() != nil {
			log.Println("[consumer-requested] context cancelled — shutting down")
			return
		}
		if errs := fetches.Errors(); len(errs) > 0 {
			for _, e := range errs {
				log.Printf("[consumer-requested] fetch error topic=%s partition=%d: %v",
					e.Topic, e.Partition, e.Err)
			}
		}

		fetches.EachRecord(func(rec *kgo.Record) {
			var req EmbedRequest
			if err := json.Unmarshal(rec.Value, &req); err != nil {
				log.Printf("[consumer-requested] bad record offset=%d: %v", rec.Offset, err)
				return
			}
			if err := c.processor.ProcessRequested(ctx, req); err != nil {
				log.Printf("[consumer-requested] embed failed request=%s: %v", req.RequestID, err)
			}
		})
		c.client.AllowRebalance()
	}
}
