// Package embed provides pluggable embedding providers (Ollama, OpenAI).
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"vaultd/internal/config"
)

type Provider interface {
	Name() string
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

func New(ec config.EmbeddingConfig) (Provider, error) {
	switch ec.Provider {
	case "ollama":
		return &ollamaProvider{cfg: ec}, nil
	case "openai":
		return &openaiProvider{cfg: ec}, nil
	default:
		return nil, fmt.Errorf("embed: unknown provider %q", ec.Provider)
	}
}

var client = &http.Client{Timeout: 60 * time.Second}

func postJSON(ctx context.Context, url string, headers map[string]string, body any, out any) error {
	buf, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("embed request: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("embed: status %d: %s", resp.StatusCode, raw)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("embed: decode: %w", err)
	}
	return nil
}

func checkShape(ec config.EmbeddingConfig, texts []string, got [][]float32) error {
	if len(got) != len(texts) {
		return fmt.Errorf("embed: got %d embeddings for %d texts", len(got), len(texts))
	}
	for i, v := range got {
		if len(v) != ec.VectorSize {
			return fmt.Errorf("embed: vector %d dim = %d, want %d", i, len(v), ec.VectorSize)
		}
	}
	return nil
}
