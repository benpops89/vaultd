package registry

import (
	"path/filepath"
	"testing"
	"time"
)

func openTemp(t *testing.T) *Registry {
	t.Helper()
	r, err := Open(filepath.Join(t.TempDir(), "reg.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestPutGetDelete(t *testing.T) {
	r := openTemp(t)
	rec := NoteRecord{
		Hash:        "abc123",
		Indexed:     true,
		ChunkIDs:    []uint64{11, 22},
		GeneratedBy: "claude",
		LastUpdated: time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC),
	}
	if err := r.Put("Areas/x.md", rec); err != nil {
		t.Fatal(err)
	}
	got, ok, err := r.Get("Areas/x.md")
	if err != nil || !ok {
		t.Fatalf("Get: ok=%v err=%v", ok, err)
	}
	if got.Hash != rec.Hash || got.GeneratedBy != "claude" || len(got.ChunkIDs) != 2 {
		t.Errorf("round trip mismatch: %+v", got)
	}
	if !got.LastUpdated.Equal(rec.LastUpdated) {
		t.Errorf("time lost: %v", got.LastUpdated)
	}
	if _, ok, _ := r.Get("missing.md"); ok {
		t.Error("missing key reported present")
	}
	if err := r.Delete("Areas/x.md"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := r.Get("Areas/x.md"); ok {
		t.Error("key still present after delete")
	}
}

func TestPersistsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reg.db")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r.Put("Notes/a.md", NoteRecord{Hash: "h1", Indexed: true})
	r.Close()

	r2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	got, ok, err := r2.Get("Notes/a.md")
	if err != nil || !ok || got.Hash != "h1" {
		t.Fatalf("reopen lost data: %+v ok=%v err=%v", got, ok, err)
	}
}

func TestAll(t *testing.T) {
	r := openTemp(t)
	r.Put("a.md", NoteRecord{Hash: "h1"})
	r.Put("b.md", NoteRecord{Hash: "h2"})
	all, err := r.All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("All() len = %d, want 2", len(all))
	}
}
