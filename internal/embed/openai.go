package embed

import (
	"context"
	"sort"

	"vaultd/internal/config"
)

type openaiProvider struct{ cfg config.EmbeddingConfig }

func (p *openaiProvider) Name() string { return "openai" }

func (p *openaiProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	base := p.cfg.BaseURL
	if base == "" {
		base = "https://api.openai.com"
	}
	var resp struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	err := postJSON(ctx, base+"/v1/embeddings",
		map[string]string{"Authorization": "Bearer " + p.cfg.APIKey},
		map[string]any{
			"model": p.cfg.Model,
			"input": texts,
		}, &resp)
	if err != nil {
		return nil, err
	}
	sort.Slice(resp.Data, func(i, j int) bool { return resp.Data[i].Index < resp.Data[j].Index })
	out := make([][]float32, len(texts))
	for i, d := range resp.Data {
		out[i] = d.Embedding
	}
	if err := checkShape(p.cfg, texts, out); err != nil {
		return nil, err
	}
	return out, nil
}
