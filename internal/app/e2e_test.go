package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vaultd/internal/api"
	"vaultd/internal/config"
	"vaultd/internal/embed"
	"vaultd/internal/indexer"
	"vaultd/internal/registry"
	"vaultd/internal/vectordb"
)

// E2E against real providers:
// VAULTD_E2E=1 QDRANT_URL=http://127.0.0.1:6334 \
//   VAULTD_OLLAMA_URL=http://10.0.1.200:11434 go test ./internal/app/ -run E2E -v
func TestE2EWriteSearchOwnershipTransfer(t *testing.T) {
	if os.Getenv("VAULTD_E2E") == "" {
		t.Skip("VAULTD_E2E not set; skipping real-provider E2E")
	}
	url := os.Getenv("QDRANT_URL")
	if url == "" {
		t.Skip("QDRANT_URL not set")
	}
	ollamaURL := os.Getenv("VAULTD_OLLAMA_URL")
	if ollamaURL == "" {
		ollamaURL = "http://127.0.0.1:11434"
	}
	model := os.Getenv("VAULTD_EMBED_MODEL")
	if model == "" {
		model = "nomic-embed-text"
	}
	ctx := context.Background()

	vault := filepath.Join(t.TempDir(), "vault")
	os.MkdirAll(filepath.Join(vault, "Areas", "Vitality"), 0o755)
	reg, err := registry.Open(filepath.Join(t.TempDir(), "reg.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	prov, err := embed.New(config.EmbeddingConfig{
		Provider: "ollama", Model: model,
		BaseURL: ollamaURL, VectorSize: 768,
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := vectordb.NewQdrant(config.QdrantConfig{
		URL: url, Collection: "e2e_" + time.Now().Format("150405"),
	}, 768, true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.EnsureCollection(ctx, 768); err != nil {
		t.Fatal(err)
	}
	vc := config.VaultConfig{Path: vault, IncludeFolders: []string{"Areas"}, Extensions: []string{".md"}}
	ic := config.IndexConfig{ChunkChars: 4000, OverlapChars: 200, WholeNoteMax: 8000}
	ix := indexer.New(vc, ic, prov, store, reg)

	cfg := &config.Config{Vault: vc}
	h := api.NewServer(cfg, ix, map[string]string{"claude": "tok"})

	// write via API
	body := strings.NewReader(`{"path":"Areas/Vitality/Running.md","content":"Tempo runs improve lactate threshold.","metadata":{"tags":["running"]}}`)
	req := httptest.NewRequest("POST", "/v1/notes", body)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("write: %d %s", rec.Code, rec.Body.String())
	}

	// search finds it
	req = httptest.NewRequest("POST", "/v1/search", strings.NewReader(`{"query":"lactate threshold","top_k":5}`))
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Running.md") {
		t.Fatalf("search did not find note: %s", rec.Body.String())
	}

	// human edit transfers ownership: index directly (simulates fsnotify)
	os.WriteFile(filepath.Join(vault, "Areas", "Vitality", "Running.md"),
		[]byte("---\ngenerated-by: claude\n---\n# Human rewrite\n\nCompletely different."), 0o644)
	if err := ix.IndexPath(ctx, "Areas/Vitality/Running.md"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(vault, "Areas", "Vitality", "Running.md"))
	if strings.Contains(string(data), "generated-by") {
		t.Fatalf("marker not stripped after human edit: %s", data)
	}
}
