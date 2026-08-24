package indexer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vaultd/internal/config"
	"vaultd/internal/registry"
	"vaultd/internal/sparse"
	"vaultd/internal/vectordb"
)

// ---- fakes ----

type fakeProvider struct{}

func (fakeProvider) Name() string { return "fake" }
func (fakeProvider) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{float32(len(texts[i]) % 10), 1, 1, 1}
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
func (f *fakeStore) Search(_ context.Context, dense []float32, _ sparse.Vector, filter vectordb.SearchFilter, topK int) ([]vectordb.SearchResult, error) {
	var out []vectordb.SearchResult
	for _, p := range f.points {
		if filter.GeneratedBy != "" && p.GeneratedBy != filter.GeneratedBy {
			continue
		}
		if filter.Folder != "" {
			fold := strings.Join(p.Folder, "/")
			if !strings.HasPrefix(fold, filter.Folder) {
				continue
			}
		}
		out = append(out, vectordb.SearchResult{Path: p.Path, Score: 0.9, Snippet: "snip", GeneratedBy: p.GeneratedBy, Updated: p.Updated})
	}
	if len(out) > topK {
		out = out[:topK]
	}
	return out, nil
}
func (f *fakeStore) Close() error { return nil }

// ---- harness ----

type harness struct {
	ix    *Indexer
	store *fakeStore
	reg   *registry.Registry
	vault string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	vault := filepath.Join(t.TempDir(), "vault")
	os.MkdirAll(filepath.Join(vault, "Areas", "Vitality"), 0o755)
	os.MkdirAll(filepath.Join(vault, "Projects"), 0o755)
	reg, err := registry.Open(filepath.Join(t.TempDir(), "reg.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reg.Close() })
	store := newFakeStore()
	vc := config.VaultConfig{Path: vault, IncludeFolders: []string{"Areas", "Projects"}, Extensions: []string{".md"}}
	ic := config.IndexConfig{ChunkChars: 100, OverlapChars: 20, WholeNoteMax: 200}
	ix := New(vc, ic, fakeProvider{}, store, reg)
	return &harness{ix: ix, store: store, reg: reg, vault: vault}
}

func (h *harness) writeFile(t *testing.T, rel, content string) {
	t.Helper()
	abs := filepath.Join(h.vault, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(abs), 0o755)
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) readFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.vault, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ---- tests ----

func TestWriteNoteCreatesMarkedAndIndexed(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	indexed, err := h.ix.WriteNote(ctx, "Areas/Vitality/Running.md", "# Tempo Run\n\nBody", NoteMetadata{Tags: []string{"running"}}, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if !indexed {
		t.Error("expected indexed=true")
	}
	content := h.readFile(t, "Areas/Vitality/Running.md")
	if !strings.Contains(content, "generated-by: claude") {
		t.Errorf("marker missing:\n%s", content)
	}
	if len(h.store.points) != 1 {
		t.Fatalf("store points = %d, want 1", len(h.store.points))
	}
	p := h.store.points[ChunkID("Areas/Vitality/Running.md", 0)]
	if p.Path != "Areas/Vitality/Running.md" || p.GeneratedBy != "claude" || len(p.Folder) != 2 {
		t.Errorf("point wrong: %+v", p)
	}
}

func TestWriteNoteRejectsUserOwned(t *testing.T) {
	h := newHarness(t)
	h.writeFile(t, "Projects/App.md", "# App\n\nMine")
	if _, err := h.ix.WriteNote(context.Background(), "Projects/App.md", "x", NoteMetadata{}, "claude"); !errors.Is(err, ErrOwnership) {
		t.Fatalf("err = %v, want ErrOwnership", err)
	}
}

func TestWriteNoteOverwritesAIOwned(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.ix.WriteNote(ctx, "Areas/Vitality/Running.md", "v1", NoteMetadata{}, "claude")
	if _, err := h.ix.WriteNote(ctx, "Areas/Vitality/Running.md", "v2", NoteMetadata{}, "pi"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.readFile(t, "Areas/Vitality/Running.md"), "generated-by: pi") {
		t.Error("marker not rewritten to pi")
	}
}

func TestWriteNoteCreatesMissingParentDirs(t *testing.T) {
	h := newHarness(t)
	// Areas/Vitality/Deep exists, but Deep2 does not
	_, err := h.ix.WriteNote(context.Background(), "Projects/New/Deep/note.md", "content", NoteMetadata{}, "claude")
	if err != nil {
		t.Fatal(err) // parent dirs created automatically
	}
	if _, err := os.Stat(filepath.Join(h.vault, "Projects", "New", "Deep", "note.md")); err != nil {
		t.Fatalf("file not written: %v", err)
	}
}

func TestIndexPathNoOpWhenHashMatches(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.ix.WriteNote(ctx, "Areas/Vitality/Running.md", "content", NoteMetadata{}, "claude")
	before := len(h.store.points)
	if err := h.ix.IndexPath(ctx, "Areas/Vitality/Running.md"); err != nil {
		t.Fatal(err)
	}
	if len(h.store.points) != before {
		t.Errorf("re-indexed unchanged note: %d -> %d", before, len(h.store.points))
	}
}

func TestIndexPathReindexesExternalEdit(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.ix.WriteNote(ctx, "Areas/Vitality/Running.md", "original", NoteMetadata{}, "claude")
	h.writeFile(t, "Areas/Vitality/Running.md", "---\ngenerated-by: claude\n---\n# Edited by human\n\nNew body")
	if err := h.ix.IndexPath(ctx, "Areas/Vitality/Running.md"); err != nil {
		t.Fatal(err)
	}
	content := h.readFile(t, "Areas/Vitality/Running.md")
	if strings.Contains(content, "generated-by") {
		t.Errorf("ownership marker not stripped after human edit:\n%s", content)
	}
	var p vectordb.Point
	for _, pt := range h.store.points {
		p = pt
	}
	if p.GeneratedBy != "" {
		t.Errorf("payload generated_by = %q, want empty after transfer", p.GeneratedBy)
	}
}

func TestRemovePath(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.ix.WriteNote(ctx, "Areas/Vitality/Running.md", "content", NoteMetadata{}, "claude")
	if err := h.ix.RemovePath(ctx, "Areas/Vitality/Running.md"); err != nil {
		t.Fatal(err)
	}
	if len(h.store.points) != 0 {
		t.Errorf("store still has %d points", len(h.store.points))
	}
	if _, ok, _ := h.reg.Get("Areas/Vitality/Running.md"); ok {
		t.Error("registry entry still present")
	}
}

func TestBootstrapIndexesAndPrunes(t *testing.T) {
	h := newHarness(t)
	h.writeFile(t, "Areas/Vitality/Running.md", "note one")
	h.writeFile(t, "Projects/App.md", "note two")
	stats, err := h.ix.Bootstrap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Indexed != 2 {
		t.Fatalf("indexed = %d, want 2", stats.Indexed)
	}
	// now delete one and re-bootstrap
	os.Remove(filepath.Join(h.vault, "Projects", "App.md"))
	stats, err = h.ix.Bootstrap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Removed != 1 {
		t.Errorf("removed = %d, want 1", stats.Removed)
	}
	if len(h.store.points) != 1 {
		t.Errorf("store points = %d, want 1", len(h.store.points))
	}
}

func TestSearchDedupesByPath(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.ix.WriteNote(ctx, "Areas/Vitality/Running.md", strings.Repeat("long body ", 100), NoteMetadata{}, "claude")
	res, err := h.ix.Search(ctx, "running", vectordb.SearchFilter{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 {
		t.Errorf("search returned %d results for one note, want 1 (deduped)", len(res))
	}
}

func TestWriteNotePendingIndexWhenStoreFails(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	broken := &failStore{inner: h.store, fail: true}
	ix := New(h.ix.vc, h.ix.ic, fakeProvider{}, broken, h.reg)
	indexed, err := ix.WriteNote(ctx, "Areas/Vitality/Running.md", "content", NoteMetadata{}, "claude")
	if err != nil {
		t.Fatal(err) // note written even though indexing failed
	}
	if indexed {
		t.Error("expected indexed=false on store failure")
	}
	rec, ok, _ := h.reg.Get("Areas/Vitality/Running.md")
	if !ok || rec.Indexed || rec.Hash == "" {
		t.Errorf("expected pending record, got %+v ok=%v", rec, ok)
	}
	// recovery: store healthy again, IndexPath must re-index (not treat as
	// human edit; marker stays)
	broken.fail = false
	if err := ix.IndexPath(ctx, "Areas/Vitality/Running.md"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.readFile(t, "Areas/Vitality/Running.md"), "generated-by: claude") {
		t.Error("marker stripped during pending recovery")
	}
	rec, ok, _ = h.reg.Get("Areas/Vitality/Running.md")
	if !ok || !rec.Indexed {
		t.Errorf("expected indexed record after recovery, got %+v", rec)
	}
}

type failStore struct {
	inner vectordb.VectorStore
	fail  bool
}

func (f *failStore) EnsureCollection(ctx context.Context, v uint64) error { return f.inner.EnsureCollection(ctx, v) }
func (f *failStore) Upsert(ctx context.Context, ps []vectordb.Point) error {
	if f.fail {
		return errors.New("store down")
	}
	return f.inner.Upsert(ctx, ps)
}
func (f *failStore) DeleteByPath(ctx context.Context, p string) error { return f.inner.DeleteByPath(ctx, p) }
func (f *failStore) Search(ctx context.Context, d []float32, s sparse.Vector, fl vectordb.SearchFilter, k int) ([]vectordb.SearchResult, error) {
	return f.inner.Search(ctx, d, s, fl, k)
}
func (f *failStore) Close() error { return nil }
