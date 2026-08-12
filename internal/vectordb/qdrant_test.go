package vectordb

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"vaultd/internal/config"
	"vaultd/internal/sparse"
)

func testStore(t *testing.T) VectorStore {
	t.Helper()
	url := os.Getenv("QDRANT_URL")
	if url == "" {
		t.Skip("QDRANT_URL not set; skipping Qdrant integration test")
	}
	store, err := NewQdrant(config.QdrantConfig{URL: url, Collection: "test_" + fmt.Sprint(time.Now().UnixNano())}, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestEnsureUpsertSearchDelete(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	if err := store.EnsureCollection(ctx, 4); err != nil {
		t.Fatal(err)
	}
	points := []Point{
		{ID: 1, Path: "Areas/Vitality/Running.md", Folder: []string{"Areas", "Vitality"},
			ChunkIndex: 0, ChunkCount: 1, Title: "Running", GeneratedBy: "claude",
			Updated: time.Now(), Dense: []float32{1, 0, 0, 0},
			Sparse: sparse.Vector{Indices: []uint64{1}, Values: []float32{1}}},
		{ID: 2, Path: "Areas/Vitality/Food.md", Folder: []string{"Areas", "Vitality"},
			ChunkIndex: 0, ChunkCount: 1, Title: "Food",
			Dense: []float32{0, 1, 0, 0},
			Sparse: sparse.Vector{Indices: []uint64{2}, Values: []float32{1}}},
		{ID: 3, Path: "Projects/App.md", Folder: []string{"Projects"},
			ChunkIndex: 0, ChunkCount: 1, Title: "App",
			Dense: []float32{0, 0, 1, 0},
			Sparse: sparse.Vector{Indices: []uint64{3}, Values: []float32{1}}},
	}
	if err := store.Upsert(ctx, points); err != nil {
		t.Fatal(err)
	}
	res, err := store.Search(ctx, []float32{0.9, 0.1, 0, 0}, sparse.Vector{}, SearchFilter{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) == 0 || res[0].Path != "Areas/Vitality/Running.md" {
		t.Fatalf("top hit = %+v, want Running.md", res)
	}
	// subtree filter: Areas/Vitality must exclude Projects/App.md
	res, err = store.Search(ctx, []float32{0, 1, 0, 0}, sparse.Vector{}, SearchFilter{Folder: "Areas/Vitality"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("filtered results = %d, want 2 (Vitality subtree)", len(res))
	}
	// generated_by filter
	res, err = store.Search(ctx, []float32{1, 0, 0, 0}, sparse.Vector{}, SearchFilter{GeneratedBy: "claude"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].GeneratedBy != "claude" {
		t.Fatalf("generated_by filter failed: %+v", res)
	}
	if err := store.DeleteByPath(ctx, "Areas/Vitality/Running.md"); err != nil {
		t.Fatal(err)
	}
	res, _ = store.Search(ctx, []float32{1, 0, 0, 0}, sparse.Vector{}, SearchFilter{}, 3)
	for _, r := range res {
		if r.Path == "Areas/Vitality/Running.md" {
			t.Fatalf("deleted note still searchable: %+v", res)
		}
	}
}
