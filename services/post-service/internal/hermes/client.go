package hermes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"
)

const (
	pollInterval   = 5 * time.Second
	maxPolls       = 12 // 12 × 5s = 60s max wait
	defaultAddr    = "http://hermes-agent.platform.svc.cluster.local:8642"
	defaultAPIKey  = "test123"
)

// ConversationTurn holds a single user or assistant message.
type ConversationTurn struct {
	Role    string `json:"role"`    // "user" or "assistant"
	Content string `json:"content"`
}

// Client is the interface for communicating with the Hermes agent REST API.
type Client interface {
	// StartRun submits a new run to Hermes and returns the run ID.
	StartRun(ctx context.Context, input string, history []ConversationTurn) (string, error)
	// PollRun polls until the run completes, fails, or the 60s timeout expires.
	PollRun(ctx context.Context, runID string) (string, error)
}

type hermesClient struct {
	baseURL string
	apiKey  string
	httpCl  *http.Client
}

// New creates a Hermes REST client.
// HERMES_ADDR env var overrides the default cluster DNS.
// HERMES_API_KEY env var overrides the default dev key "test123".
func New() Client {
	addr := os.Getenv("HERMES_ADDR")
	if addr == "" {
		addr = defaultAddr
	}
	key := os.Getenv("HERMES_API_KEY")
	if key == "" {
		key = defaultAPIKey
	}
	return &hermesClient{
		baseURL: addr,
		apiKey:  key,
		httpCl:  &http.Client{Timeout: 10 * time.Second},
	}
}

// StartRun sends POST /v1/runs and returns the run_id.
func (c *hermesClient) StartRun(ctx context.Context, input string, history []ConversationTurn) (string, error) {
	type runRequest struct {
		Input               string             `json:"input"`
		ConversationHistory []ConversationTurn `json:"conversation_history"`
	}
	body, err := json.Marshal(runRequest{Input: input, ConversationHistory: history})
	if err != nil {
		return "", fmt.Errorf("hermes: marshal run request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/runs", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("hermes: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	log.Printf("[hermes] starting run (input_len=%d, history_turns=%d)", len(input), len(history))
	resp, err := c.httpCl.Do(req)
	if err != nil {
		return "", fmt.Errorf("hermes: start run request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("hermes: start run returned %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("hermes: decode run response: %w", err)
	}
	if result.RunID == "" {
		return "", fmt.Errorf("hermes: empty run_id in response")
	}
	log.Printf("[hermes] run started: %s", result.RunID)
	return result.RunID, nil
}

// PollRun polls GET /v1/runs/{runID} every 5s until completed, failed, or 60s elapsed.
func (c *hermesClient) PollRun(ctx context.Context, runID string) (string, error) {
	url := c.baseURL + "/v1/runs/" + runID

	for i := 0; i < maxPolls; i++ {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(pollInterval):
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			log.Printf("[hermes] poll %d/%d build request failed: %v", i+1, maxPolls, err)
			continue
		}
		req.Header.Set("Authorization", "Bearer "+c.apiKey)

		resp, err := c.httpCl.Do(req)
		if err != nil {
			log.Printf("[hermes] poll %d/%d request failed: %v — retrying", i+1, maxPolls, err)
			continue
		}

		var status struct {
			Status string `json:"status"`
			Output string `json:"output"`
			Error  string `json:"error"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			resp.Body.Close()
			log.Printf("[hermes] poll %d/%d decode failed: %v", i+1, maxPolls, err)
			continue
		}
		resp.Body.Close()

		log.Printf("[hermes] poll %d/%d run=%s status=%s", i+1, maxPolls, runID, status.Status)

		switch status.Status {
		case "completed":
			return status.Output, nil
		case "failed":
			return "", fmt.Errorf("hermes run %s failed: %s", runID, status.Error)
		}
		// "started" or "running" — continue polling
	}
	return "", fmt.Errorf("hermes run %s timed out after %v", runID, time.Duration(maxPolls)*pollInterval)
}
