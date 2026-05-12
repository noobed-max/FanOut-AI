package milvus

import (
	"context"
	"fmt"

	"github.com/milvus-io/milvus/client/v2/entity"
	"github.com/milvus-io/milvus/client/v2/index"
	"github.com/milvus-io/milvus/client/v2/milvusclient"
)

const (
	Collection   = "posts"
	EmbeddingDim = 384
	HNSWEf       = 64 // search ef param: higher = more accurate, slower
	HNSWEfConstr = 64 // index build param
	DefaultHNSWM = 8  // max neighbours per HNSW node
)

// Hit represents a single ANN search result.
type Hit struct {
	PostID string
	Score  float32
}

// Client is the interface for Milvus vector search operations.
type Client interface {
	ANNSearch(ctx context.Context, vec []float32, topK int) ([]Hit, error)
	Ping(ctx context.Context) error
}

// milvusClient wraps the new milvus/client/v2 SDK.
// NOTE: milvus-sdk-go/v2 was deprecated March 2025. Use this package instead.
type milvusClient struct {
	cli *milvusclient.Client
}

// New creates a Milvus client connected to addr (e.g. "milvus.milvus.svc.cluster.local:19530").
func New(ctx context.Context, addr string) (Client, error) {
	cli, err := milvusclient.New(ctx, &milvusclient.ClientConfig{
		Address: addr,
	})
	if err != nil {
		return nil, fmt.Errorf("milvus connect %s: %w", addr, err)
	}
	return &milvusClient{cli: cli}, nil
}

// Ping checks connectivity by listing collections.
func (c *milvusClient) Ping(ctx context.Context) error {
	_, err := c.cli.ListCollections(ctx, milvusclient.NewListCollectionOption())
	return err
}

// ANNSearch executes an HNSW ANN search against the "posts" collection.
// Returns topK results by L2 distance (lower = more similar).
func (c *milvusClient) ANNSearch(ctx context.Context, vec []float32, topK int) ([]Hit, error) {
	ap := index.NewHNSWAnnParam(HNSWEf)

	opt := milvusclient.NewSearchOption(
		Collection,
		topK,
		[]entity.Vector{entity.FloatVector(vec)},
	).WithANNSField("embedding").
		WithOutputFields("post_id").
		WithAnnParam(ap)

	results, err := c.cli.Search(ctx, opt)
	if err != nil {
		return nil, fmt.Errorf("milvus ANN search: %w", err)
	}

	var hits []Hit
	for _, rs := range results {
		postIDCol := rs.GetColumn("post_id")
		if postIDCol == nil {
			continue
		}
		for i := 0; i < rs.ResultCount; i++ {
			id, err := postIDCol.GetAsString(i)
			if err != nil {
				continue
			}
			hits = append(hits, Hit{PostID: id, Score: rs.Scores[i]})
		}
	}
	return hits, nil
}

// CreateCollection bootstraps the Milvus collection and HNSW index.
// Run this once at platform setup as a Kubernetes Job.
func CreateCollection(ctx context.Context, cli *milvusclient.Client) error {
	schema := entity.NewSchema().WithName(Collection).
		WithField(entity.NewField().WithName("post_id").WithDataType(entity.FieldTypeVarChar).
			WithIsPrimaryKey(true).WithIsAutoID(false).WithMaxLength(36)).
		WithField(entity.NewField().WithName("author_id").WithDataType(entity.FieldTypeVarChar).
			WithMaxLength(36)).
		WithField(entity.NewField().WithName("published_at").WithDataType(entity.FieldTypeInt64)).
		WithField(entity.NewField().WithName("embedding").WithDataType(entity.FieldTypeFloatVector).
			WithDim(EmbeddingDim))

	if err := cli.CreateCollection(ctx, milvusclient.NewCreateCollectionOption(Collection, schema)); err != nil {
		return fmt.Errorf("create collection: %w", err)
	}

	// Create HNSW index on embedding field and wait for it to complete
	idx := index.NewHNSWIndex(entity.L2, DefaultHNSWM, HNSWEfConstr)
	task, err := cli.CreateIndex(ctx, milvusclient.NewCreateIndexOption(Collection, "embedding", idx))
	if err != nil {
		return fmt.Errorf("create index: %w", err)
	}
	if err := task.Await(ctx); err != nil {
		return fmt.Errorf("wait for index: %w", err)
	}
	return nil
}
