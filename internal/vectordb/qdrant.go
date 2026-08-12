package vectordb

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/qdrant/go-client/qdrant"
	"vaultd/internal/config"
	"vaultd/internal/sparse"
)

const denseVectorName = "text"
const sparseVectorName = "text-sparse"

type qdrantStore struct {
	client        *qdrant.Client
	collection    string
	vectorSize    uint64
	sparseEnabled bool
}

func NewQdrant(qc config.QdrantConfig, vectorSize uint64, sparseEnabled bool) (VectorStore, error) {
	u, err := url.Parse(qc.URL)
	if err != nil {
		return nil, fmt.Errorf("qdrant url: %w", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		port = 6333
	}
	client, err := qdrant.NewClient(&qdrant.Config{Host: u.Hostname(), Port: port})
	if err != nil {
		return nil, fmt.Errorf("qdrant client: %w", err)
	}
	return &qdrantStore{
		client:        client,
		collection:    qc.Collection,
		vectorSize:    vectorSize,
		sparseEnabled: sparseEnabled,
	}, nil
}

func (s *qdrantStore) Close() error { return s.client.Close() }

func (s *qdrantStore) EnsureCollection(ctx context.Context, vectorSize uint64) error {
	exists, err := s.client.CollectionExists(ctx, s.collection)
	if err != nil {
		return fmt.Errorf("qdrant exists: %w", err)
	}
	if exists {
		return nil
	}
	params := &qdrant.CreateCollection{
		CollectionName: s.collection,
		VectorsConfig: qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{
			denseVectorName: {Size: vectorSize, Distance: qdrant.Distance_Cosine},
		}),
	}
	if s.sparseEnabled {
		params.SparseVectorsConfig = qdrant.NewSparseVectorsConfig(map[string]*qdrant.SparseVectorParams{
			sparseVectorName: {},
		})
	}
	if err := s.client.CreateCollection(ctx, params); err != nil {
		return fmt.Errorf("qdrant create: %w", err)
	}
	return nil
}

func (s *qdrantStore) Upsert(ctx context.Context, points []Point) error {
	pts := make([]*qdrant.PointStruct, 0, len(points))
	for _, p := range points {
		vecs := map[string]*qdrant.Vector{denseVectorName: {Data: p.Dense}}
		if s.sparseEnabled {
			vecs[sparseVectorName] = qdrant.NewVectorSparse(toUint32(p.Sparse.Indices), p.Sparse.Values)
		}
		pts = append(pts, &qdrant.PointStruct{
			Id:      qdrant.NewIDNum(p.ID),
			Vectors: qdrant.NewVectorsMap(vecs),
			Payload: qdrant.NewValueMap(map[string]any{
				"path":         p.Path,
				"folder":       toAny(p.Folder),
				"chunk_index":  p.ChunkIndex,
				"chunk_count":  p.ChunkCount,
				"title":        p.Title,
				"tags":         toAny(p.Tags),
				"area":         p.Area,
				"topic":        p.Topic,
				"generated_by": p.GeneratedBy,
				"updated":      p.Updated.UTC().Format(time.RFC3339),
				"snippet_text": p.Snippet,
			}),
		})
	}
	_, err := s.client.Upsert(ctx, &qdrant.UpsertPoints{CollectionName: s.collection, Points: pts})
	return err
}

func (s *qdrantStore) DeleteByPath(ctx context.Context, path string) error {
	filter := &qdrant.Filter{Must: []*qdrant.Condition{
		qdrant.NewMatch("path", path),
	}}
	_, err := s.client.Delete(ctx, &qdrant.DeletePoints{
		CollectionName: s.collection,
		Points:         qdrant.NewPointsSelectorFilter(filter),
	})
	return err
}

func (s *qdrantStore) Search(ctx context.Context, dense []float32, sparse sparse.Vector, filter SearchFilter, topK int) ([]SearchResult, error) {
	prefetch := []*qdrant.PrefetchQuery{
		{Using: ptr(denseVectorName), Query: qdrant.NewQueryDense(dense)},
	}
	if s.sparseEnabled {
		prefetch = append(prefetch, &qdrant.PrefetchQuery{
			Using: ptr(sparseVectorName),
			Query: qdrant.NewQuerySparse(toUint32(sparse.Indices), sparse.Values),
		})
	}
	resp, err := s.client.Query(ctx, &qdrant.QueryPoints{
		CollectionName: s.collection,
		Prefetch:       prefetch,
		Query:          &qdrant.Query{Variant: &qdrant.Query_Fusion{Fusion: qdrant.Fusion_RRF}},
		Limit:          ptr(uint64(topK)),
		Filter:         buildFilter(filter),
		WithPayload:    &qdrant.WithPayloadSelector{SelectorOptions: &qdrant.WithPayloadSelector_Enable{Enable: true}},
	})
	if err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(resp))
	for _, r := range resp {
		pl := r.GetPayload()
		updated, _ := time.Parse(time.RFC3339, pl["updated"].GetStringValue())
		out = append(out, SearchResult{
			Path:        pl["path"].GetStringValue(),
			Score:       r.GetScore(),
			Snippet:     pl["snippet_text"].GetStringValue(),
			GeneratedBy: pl["generated_by"].GetStringValue(),
			Updated:     updated,
		})
	}
	return out, nil
}

// buildFilter maps SearchFilter to a Qdrant filter. Folder subtree matching
// requires every path segment to appear in the "folder" payload array.
func buildFilter(f SearchFilter) *qdrant.Filter {
	var must []*qdrant.Condition
	if f.Folder != "" {
		for _, seg := range strings.Split(f.Folder, "/") {
			must = append(must, qdrant.NewMatch("folder", seg))
		}
	}
	if len(f.Tags) > 0 {
		must = append(must, qdrant.NewMatchKeywords("tags", f.Tags...))
	}
	if f.Area != "" {
		must = append(must, qdrant.NewMatch("area", f.Area))
	}
	if f.Topic != "" {
		must = append(must, qdrant.NewMatch("topic", f.Topic))
	}
	if f.GeneratedBy != "" {
		must = append(must, qdrant.NewMatch("generated_by", f.GeneratedBy))
	}
	return &qdrant.Filter{Must: must}
}

func toUint32(in []uint64) []uint32 {
	out := make([]uint32, len(in))
	for i, v := range in {
		out[i] = uint32(v)
	}
	return out
}

func toAny(in []string) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

func ptr[T any](v T) *T { return &v }
