package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vaultd/internal/config"
	"vaultd/internal/indexer"
	"vaultd/internal/registry"
	"vaultd/internal/sparse"
	"vaultd/internal/vectordb"
)

type fakeProvider struct{}

func (fakeProvider) Name() string { return "fake" }
func (fakeProvider) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{1, 1, 1, 1}
	}
	return out, nil
}

type fakeStore struct {
	points map[uint64]vectordb.Point
}

func newFakeStore() *fakeStore { return &fakeStore{points: map[uint64]vectordb.Point{}} }
func (f *fakeStore) EnsureCollection(context.Context, uint64) error { return nil }
func (f *fakeStore) Upsert(_ context.Context, ps []vectordb.Point) error {
	for _, p := range ps {
		f.points[p.ID] = p
	}
	return nil
}
func (f *fakeStore) DeleteByPath(_ context.Context, path string) error {
	for id, p := range f.points {
		if p.Path == path {
			delete(f.points, id)
		}
	}
	return nil
}
func (f *fakeStore) Search(_ context.Context, _ []float32, _ sparse.Vector, fl vectordb.SearchFilter, topK int) ([]vectordb.SearchResult, error) {
	var out []vectordb.SearchResult
	for _, p := range f.points {
		if fl.Folder != "" && !strings.HasPrefix(strings.Join(p.Folder, "/"), fl.Folder) {
			continue
		}
		out = append(out, vectordb.SearchResult{Path: p.Path, Score: 0.8, Snippet: "s", GeneratedBy: p.GeneratedBy})
	}
	if len(out) > topK {
		out = out[:topK]
	}
	return out, nil
}
func (f *fakeStore) Close() error { return nil }

func newServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	vault := filepath.Join(t.TempDir(), "vault")
	os.MkdirAll(filepath.Join(vault, "Areas", "Vitality"), 0o755)
	os.MkdirAll(filepath.Join(vault, "Projects"), 0o755)
	reg, err := registry.Open(filepath.Join(t.TempDir(), "reg.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reg.Close() })
	vc := config.VaultConfig{Path: vault, IncludeFolders: []string{"Areas", "Projects"}, Extensions: []string{".md"}}
	ic := config.IndexConfig{ChunkChars: 100, OverlapChars: 20, WholeNoteMax: 200}
	ix := indexer.New(vc, ic, fakeProvider{}, newFakeStore(), reg)
	cfg := &config.Config{Vault: vc}
	return NewServer(cfg, ix, map[string]string{"claude": "tok-claude", "pi": "tok-pi"}), vault
}

func do(t *testing.T, h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body == "" {
		rdr = bytes.NewReader(nil)
	} else {
		rdr = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, rdr)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAuthRequired(t *testing.T) {
	h, _ := newServer(t)
	if rec := do(t, h, "GET", "/v1/health", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", rec.Code)
	}
	if rec := do(t, h, "GET", "/v1/health", "bad-token", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("bad token: %d, want 401", rec.Code)
	}
}

func TestWriteAndGetNote(t *testing.T) {
	h, _ := newServer(t)
	body := `{"path":"Areas/Vitality/Running.md","content":"# Tempo Run\n\nBody","metadata":{"tags":["running"],"area":"Vitality"}}`
	if rec := do(t, h, "POST", "/v1/notes", "tok-claude", body); rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	rec := do(t, h, "GET", "/v1/notes/Areas/Vitality/Running.md", "tok-claude", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d", rec.Code)
	}
	var got struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Content, "# Tempo Run") {
		t.Errorf("content = %q", got.Content)
	}
}

func TestOwnershipViolation(t *testing.T) {
	h, vault := newServer(t)
	// create a user-owned note directly in the vault
	os.WriteFile(filepath.Join(vault, "Projects", "App.md"), []byte("# Mine"), 0o644)
	rec := do(t, h, "POST", "/v1/notes", "tok-claude",
		`{"path":"Projects/App.md","content":"clobbered","metadata":{}}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("overwrite user note: %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
}

func TestSearchWithFilter(t *testing.T) {
	h, _ := newServer(t)
	do(t, h, "POST", "/v1/notes", "tok-claude", `{"path":"Areas/Vitality/Running.md","content":"tempo run","metadata":{}}`)
	do(t, h, "POST", "/v1/notes", "tok-claude", `{"path":"Projects/App.md","content":"app notes","metadata":{}}`)
	rec := do(t, h, "POST", "/v1/search", "tok-claude", `{"query":"run","top_k":5,"filters":{"folder":"Areas"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Results []struct {
			Path string `json:"path"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Results) != 1 || got.Results[0].Path != "Areas/Vitality/Running.md" {
		t.Fatalf("results = %+v", got.Results)
	}
}

func TestDeleteOwnership(t *testing.T) {
	h, _ := newServer(t)
	do(t, h, "POST", "/v1/notes", "tok-claude", `{"path":"Areas/Vitality/Running.md","content":"x","metadata":{}}`)
	if rec := do(t, h, "DELETE", "/v1/notes/Areas/Vitality/Running.md", "tok-pi", ""); rec.Code != http.StatusOK {
		t.Errorf("delete AI note: %d, want 200", rec.Code)
	}
	if rec := do(t, h, "DELETE", "/v1/notes/Areas/Vitality/Running.md", "tok-pi", ""); rec.Code != http.StatusNotFound {
		t.Errorf("delete missing: %d, want 404", rec.Code)
	}
}

func TestDeleteUserNoteForbidden(t *testing.T) {
	h, vault := newServer(t)
	os.WriteFile(filepath.Join(vault, "Projects", "App.md"), []byte("# Mine"), 0o644)
	rec := do(t, h, "DELETE", "/v1/notes/Projects/App.md", "tok-claude", "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("delete user note: %d, want 403", rec.Code)
	}
}

func TestPathTraversalRejected(t *testing.T) {
	h, _ := newServer(t)
	rec := do(t, h, "GET", "/v1/notes/..%2F..%2Fetc%2Fpasswd", "tok-claude", "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("traversal: %d, want 400", rec.Code)
	}
}

func TestErrorShape(t *testing.T) {
	h, _ := newServer(t)
	rec := do(t, h, "POST", "/v1/notes", "tok-claude", `{"path":"Areas/x.txt","content":"x","metadata":{}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad ext: %d, want 400", rec.Code)
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code == "" || body.Error.Message == "" {
		t.Errorf("error body incomplete: %+v", body)
	}
}
