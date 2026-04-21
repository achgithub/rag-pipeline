// Package embedder calls a local Ollama instance to generate text embeddings.
// NewClient(host, model) *Client
// Client.Embed(ctx, text) ([]float32, error)
// Client.EmbedBatch(ctx, texts) ([][]float32, error)
// Line count: 62

package embedder

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// Client wraps the Ollama /api/embed endpoint.
type Client struct {
	host  string
	model string
	http  *http.Client
}

// NewClient returns a Client. host e.g. "http://ollama:11434".
func NewClient(host, model string) *Client {
	return &Client{host: host, model: model, http: &http.Client{}}
}

type embedReq struct {
	Model string `json:"model"`
	Input any    `json:"input"`
}

type embedResp struct {
	Embeddings [][]float32 `json:"embeddings"`
}

// Embed returns a single embedding vector.
func (c *Client) Embed(ctx context.Context, text string) ([]float32, error) {
	vecs, err := c.EmbedBatch(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return vecs[0], nil
}

// EmbedBatch returns embeddings for multiple texts in one request.
func (c *Client) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	body, _ := json.Marshal(embedReq{Model: c.model, Input: texts})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.host+"/api/embed", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("embedder: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embedder: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embedder: ollama %d", resp.StatusCode)
	}
	var out embedResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("embedder: decode: %w", err)
	}
	if len(out.Embeddings) == 0 {
		return nil, fmt.Errorf("embedder: empty response")
	}
	return out.Embeddings, nil
}
