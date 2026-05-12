package milvus

import (
	"context"
	"fmt"
	"log"

	"github.com/milvus-io/milvus/client/v2/milvusclient"
)

const collection = "posts"

// PostVector is the data shape written to Milvus for each indexed post.
type PostVector struct {
	PostID      string
	AuthorID    string
	PublishedAt int64
	Embedding   []float32
}

// Writer is the interface for Milvus vector write operations.
type Writer interface {
	UpsertVector(ctx context.Context, pv PostVector) error
	Ping(ctx context.Context) error
}

// milvusWriter wraps the milvus/client/v2 SDK.
type milvusWriter struct {
	cli *milvusclient.Client
}

// New creates a Milvus Writer connected to addr.
// Uses milvus-io/milvus/client/v2 v2.6.3 — NOT the deprecated milvus-sdk-go/v2.
func New(ctx context.Context, addr string) (Writer, error) {
	cli, err := milvusclient.New(ctx, &milvusclient.ClientConfig{
		Address: addr,
	})
	if err != nil {
		return nil, fmt.Errorf("milvus connect %s: %w", addr, err)
	}
	return &milvusWriter{cli: cli}, nil
}

// Ping checks connectivity by listing collections.
func (w *milvusWriter) Ping(ctx context.Context) error {
	_, err := w.cli.ListCollections(ctx, milvusclient.NewListCollectionOption())
	if err != nil {
		return fmt.Errorf("milvus ping: %w", err)
	}
	return nil
}

// UpsertVector inserts or updates a post embedding in the "posts" collection.
//
// Column API (v2.6.3):
//   - WithVarcharColumn  — string primary key (post_id) and scalar (author_id)
//   - WithInt64Column    — published_at unix timestamp
//   - WithFloatVectorColumn — 384-dim E5-large-v2 embedding
//
// If the post_id already exists (e.g. post edited), the vector is replaced.
func (w *milvusWriter) UpsertVector(ctx context.Context, pv PostVector) error {
	if len(pv.Embedding) == 0 {
		return fmt.Errorf("UpsertVector: empty embedding for post %s", pv.PostID)
	}

	result, err := w.cli.Upsert(ctx,
		milvusclient.NewColumnBasedInsertOption(collection).
			WithVarcharColumn("post_id", []string{pv.PostID}).
			WithVarcharColumn("author_id", []string{pv.AuthorID}).
			WithInt64Column("published_at", []int64{pv.PublishedAt}).
			WithFloatVectorColumn("embedding", 384, [][]float32{pv.Embedding}),
	)
	if err != nil {
		return fmt.Errorf("milvus upsert post %s: %w", pv.PostID, err)
	}
	log.Printf("[milvus] upserted post %s — IDs written: %d", pv.PostID, result.UpsertCount)
	return nil
}
