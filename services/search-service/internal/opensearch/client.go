package opensearch

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/opensearch-project/opensearch-go/v2"
	"github.com/opensearch-project/opensearch-go/v2/opensearchapi"
)

// Hit represents a single BM25 search result.
type Hit struct {
	PostID string
	Score  float64
}

// Client is the interface for OpenSearch BM25 search operations.
type Client interface {
	BM25Search(ctx context.Context, query, hashtag, author string, topK int) ([]Hit, error)
	Ping(ctx context.Context) error
}

// osClient wraps the official opensearch-go/v2 client.
type osClient struct {
	cl *opensearch.Client
}

// New creates an OpenSearch client.
// InsecureSkipVerify is required for the self-hosted in-cluster TLS certificate.
func New(addr, username, password string) (Client, error) {
	cl, err := opensearch.NewClient(opensearch.Config{
		Addresses: []string{addr},
		Username:  username,
		Password:  password,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		},
		MaxRetries: 3,
	})
	if err != nil {
		return nil, fmt.Errorf("opensearch client: %w", err)
	}
	return &osClient{cl: cl}, nil
}

// Ping checks OpenSearch connectivity.
func (c *osClient) Ping(ctx context.Context) error {
	res, err := c.cl.Ping()
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.IsError() {
		return fmt.Errorf("opensearch ping: %s", res.Status())
	}
	return nil
}

// BM25Search executes a multi-field keyword search with recency decay.
// Optional hashtag and author filters are applied as term filters.
// Uses function_score with a Gaussian decay so posts older than 30d score lower.
func (c *osClient) BM25Search(ctx context.Context, query, hashtag, author string, topK int) ([]Hit, error) {
	must := []map[string]interface{}{
		{"multi_match": map[string]interface{}{
			"query":  query,
			"fields": []string{"title^2", "content_text", "excerpt", "hashtags"},
			"type":   "best_fields",
		}},
	}

	filter := []map[string]interface{}{
		{"term": map[string]interface{}{"status": "published"}},
	}
	if hashtag != "" {
		filter = append(filter, map[string]interface{}{
			"term": map[string]interface{}{"hashtags.keyword": hashtag},
		})
	}
	if author != "" {
		filter = append(filter, map[string]interface{}{
			"term": map[string]interface{}{"author_username": author},
		})
	}

	// Recency decay: posts older than 30 days score lower (score *= decay factor)
	dsl := map[string]interface{}{
		"size": topK,
		"query": map[string]interface{}{
			"function_score": map[string]interface{}{
				"query": map[string]interface{}{
					"bool": map[string]interface{}{
						"must":   must,
						"filter": filter,
					},
				},
				"functions": []map[string]interface{}{{
					"gauss": map[string]interface{}{
						"published_at": map[string]interface{}{
							"origin": "now",
							"scale":  "30d",
							"decay":  0.5,
						},
					},
				}},
				"boost_mode": "multiply",
			},
		},
	}

	body, err := json.Marshal(dsl)
	if err != nil {
		return nil, err
	}

	req := opensearchapi.SearchRequest{
		Index: []string{"posts"},
		Body:  bytes.NewReader(body),
	}
	res, err := req.Do(ctx, c.cl)
	if err != nil {
		return nil, fmt.Errorf("opensearch search: %w", err)
	}
	defer res.Body.Close()

	if res.IsError() {
		return nil, fmt.Errorf("opensearch error: %s", res.Status())
	}

	var result struct {
		Hits struct {
			Hits []struct {
				ID    string  `json:"_id"`
				Score float64 `json:"_score"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return nil, err
	}

	hits := make([]Hit, 0, len(result.Hits.Hits))
	for _, h := range result.Hits.Hits {
		hits = append(hits, Hit{PostID: h.ID, Score: h.Score})
	}
	return hits, nil
}
