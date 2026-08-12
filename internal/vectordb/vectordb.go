// Package vectordb defines the vector store interface and the Qdrant implementation.
package vectordb

import (
	"context"
	"time"

	"vaultd/internal/sparse"
)

type Point struct {
	ID          uint64
	Path        string
	Folder      []string
	ChunkIndex  int
	ChunkCount  int
	Title       string
	Tags        []string
	Area        string
	Topic       string
	GeneratedBy string
	Updated     time.Time
	Dense       []float32
	Sparse      sparse.Vector
	Snippet     string // first ~500 chars of the chunk, for search results
}

type SearchFilter struct {
	Folder      string // hierarchical subtree, e.g. "Areas/Vitality"; "" = any
	Tags        []string
	Area        string
	Topic       string
	GeneratedBy string
}

type SearchResult struct {
	Path        string
	Score       float32
	Snippet     string
	GeneratedBy string
	Updated     time.Time
}

type VectorStore interface {
	EnsureCollection(ctx context.Context, vectorSize uint64) error
	Upsert(ctx context.Context, points []Point) error
	DeleteByPath(ctx context.Context, path string) error
	Search(ctx context.Context, dense []float32, sparse sparse.Vector, filter SearchFilter, topK int) ([]SearchResult, error)
	Close() error
}
