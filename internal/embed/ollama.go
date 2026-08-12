package embed

import (
	"context"

	"vaultd/internal/config"
)

type ollamaProvider struct{ cfg config.EmbeddingConfig }

func (p *ollamaProvider) Name() string { return "ollama" }

func (p *ollamaProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	var resp struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	err := postJSON(ctx, p.cfg.BaseURL+"/api/embed", nil, map[string]any{
		"model": p.cfg.Model,
		"input": texts,
	}, &resp)
	if err != nil {
		return nil, err
	}
	if err := checkShape(p.cfg, texts, resp.Embeddings); err != nil {
		return nil, err
	}
	return resp.Embeddings, nil
}
