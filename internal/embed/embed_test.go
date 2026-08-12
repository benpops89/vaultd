package embed

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"vaultd/internal/config"
)

func fakeServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return s
}

func TestOllamaEmbed(t *testing.T) {
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			t.Errorf("path = %q, want /api/embed", r.URL.Path)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req["model"] != "nomic-embed-text" {
			t.Errorf("model = %v", req["model"])
		}
		if len(req["input"].([]any)) != 2 {
			t.Errorf("input = %v", req["input"])
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"embeddings": [][]float32{{0.1, 0.2}, {0.3, 0.4}},
		})
	})
	p, err := New(config.EmbeddingConfig{
		Provider: "ollama", Model: "nomic-embed-text",
		BaseURL: srv.URL, VectorSize: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Embed(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0][0] != 0.1 || got[1][1] != 0.4 {
		t.Fatalf("unexpected embeddings: %+v", got)
	}
}

func TestOpenAIEmbed(t *testing.T) {
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"index": 0, "embedding": []float32{0.1, 0.2}},
				{"index": 1, "embedding": []float32{0.3, 0.4}},
			},
		})
	})
	p, err := New(config.EmbeddingConfig{
		Provider: "openai", Model: "text-embedding-3-small",
		BaseURL: srv.URL, VectorSize: 2, APIKey: "sk-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Embed(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0][0] != 0.1 {
		t.Fatalf("unexpected embeddings: %+v", got)
	}
}

func TestDimensionMismatchRejected(t *testing.T) {
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"embeddings": [][]float32{{0.1, 0.2}},
		})
	})
	p, _ := New(config.EmbeddingConfig{
		Provider: "ollama", Model: "m", BaseURL: srv.URL, VectorSize: 5,
	})
	if _, err := p.Embed(context.Background(), []string{"a"}); err == nil {
		t.Fatal("expected dimension mismatch error")
	}
}

func TestUnknownProvider(t *testing.T) {
	if _, err := New(config.EmbeddingConfig{Provider: "watson"}); err == nil {
		t.Fatal("expected error for unknown provider")
	}
}
