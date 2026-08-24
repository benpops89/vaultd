// Package indexer implements the indexing pipeline: hash dedupe, chunking,
// embedding, vector upserts, ownership transfer, bootstrap and search.
package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vaultd/internal/chunker"
	"vaultd/internal/config"
	"vaultd/internal/embed"
	"vaultd/internal/frontmatter"
	"vaultd/internal/registry"
	"vaultd/internal/sparse"
	"vaultd/internal/vectordb"
)

var ErrOwnership = errors.New("note is user-owned")

const snippetLen = 500

type NoteMetadata struct {
	Tags   []string
	Area   string
	Topic  string
	Custom map[string]any
}

type BootstrapStats struct {
	Indexed, Skipped, Removed int
}

type Indexer struct {
	vc    config.VaultConfig
	ic    config.IndexConfig
	prov  embed.Provider
	store vectordb.VectorStore
	reg   *registry.Registry
}

func New(vc config.VaultConfig, ic config.IndexConfig, prov embed.Provider, store vectordb.VectorStore, reg *registry.Registry) *Indexer {
	return &Indexer{vc: vc, ic: ic, prov: prov, store: store, reg: reg}
}

// ChunkID returns a deterministic Qdrant point ID for a chunk.
func ChunkID(rel string, chunkIndex int) uint64 {
	h := sha256.Sum256([]byte(rel + ":" + strconv.Itoa(chunkIndex)))
	return binary.BigEndian.Uint64(h[:8])
}

// WriteNote writes an AI-created/updated note and indexes it. Ownership is
// enforced: existing user-owned notes are rejected. Returns indexed=false when
// the note was written but indexing failed (recorded as pending for retry).
func (ix *Indexer) WriteNote(ctx context.Context, rel, content string, meta NoteMetadata, agentID string) (bool, error) {
	if err := config.ValidateRelPath(ix.vc, rel); err != nil {
		return false, err
	}
	abs := filepath.Join(ix.vc.Path, filepath.FromSlash(rel))

	fm := frontmatter.Frontmatter{Fields: map[string]any{}}
	body := []byte(content)
	if existing, err := os.ReadFile(abs); err == nil {
		efm, ebody, err := frontmatter.Parse(existing)
		if err != nil {
			return false, err
		}
		if efm.GeneratedBy == "" {
			return false, fmt.Errorf("%w: %s", ErrOwnership, rel)
		}
		fm = efm
		body = ebody
	}
	fm.GeneratedBy = agentID
	now := time.Now().UTC()
	if fm.Created.IsZero() {
		fm.Created = now
	}
	fm.Updated = now
	for k, v := range meta.Custom {
		fm.Fields[k] = v
	}
	if meta.Tags != nil {
		fm.Fields["tags"] = meta.Tags
	}
	if meta.Area != "" {
		fm.Fields["area"] = meta.Area
	}
	if meta.Topic != "" {
		fm.Fields["topic"] = meta.Topic
	}
	data, err := frontmatter.Marshal(fm, body)
	if err != nil {
		return false, err
	}
	if err := writeAtomic(abs, data); err != nil {
		return false, err
	}

	hash := sha256Hex(data)
	indexed := true
	if err := ix.index(ctx, rel, data, hash, agentID); err != nil {
		indexed = false
		// record pending so a subsequent IndexPath re-indexes instead of
		// treating the file as human-edited.
		ix.reg.Put(rel, registry.NoteRecord{Hash: hash, Indexed: false, GeneratedBy: agentID, LastUpdated: now})
		return false, nil
	}
	return indexed, nil
}

// IndexPath handles a filesystem event (fsnotify). It no-ops on unchanged
// hashes, strips the ownership marker on human edits of AI notes, and re-indexes.
func (ix *Indexer) IndexPath(ctx context.Context, rel string) error {
	if err := config.ValidateRelPath(ix.vc, rel); err != nil {
		return nil // out of scope, ignore
	}
	abs := filepath.Join(ix.vc.Path, filepath.FromSlash(rel))
	data, err := os.ReadFile(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return ix.RemovePath(ctx, rel)
		}
		return err
	}
	hash := sha256Hex(data)

	rec, ok, err := ix.reg.Get(rel)
	if err != nil {
		return err
	}
	if ok && rec.Hash == hash && rec.Indexed {
		return nil // unchanged
	}

	fm, _, err := frontmatter.Parse(data)
	if err != nil {
		return err
	}
	wasAI := fm.GeneratedBy != ""
	generatedBy := fm.GeneratedBy
	if wasAI && ok && rec.Hash != hash {
		// human edit of an AI-owned note: transfer ownership
		stripped, err := frontmatter.StripGeneratedBy(data)
		if err != nil {
			return err
		}
		if err := writeAtomic(abs, stripped); err != nil {
			return err
		}
		data = stripped
		hash = sha256Hex(data)
		generatedBy = ""
	}
	return ix.index(ctx, rel, data, hash, generatedBy)
}

func (ix *Indexer) RemovePath(ctx context.Context, rel string) error {
	if err := config.ValidateRelPath(ix.vc, rel); err != nil {
		return nil
	}
	if err := ix.store.DeleteByPath(ctx, rel); err != nil {
		return err
	}
	return ix.reg.Delete(rel)
}

func (ix *Indexer) index(ctx context.Context, rel string, data []byte, hash, generatedBy string) error {
	// drop stale chunk points from a previous version
	rec, ok, err := ix.reg.Get(rel)
	if err != nil {
		return err
	}
	if ok && len(rec.ChunkIDs) > 0 {
		// delete by path covers all stale chunks; upsert replaces them
		if err := ix.store.DeleteByPath(ctx, rel); err != nil {
			return err
		}
	}

	fm, body, err := frontmatter.Parse(data)
	if err != nil {
		return err
	}
	chunks := chunker.ChunkNote(string(body), chunker.Config{
		ChunkChars: ix.ic.ChunkChars, OverlapChars: ix.ic.OverlapChars, WholeNoteMax: ix.ic.WholeNoteMax,
	})
	if len(chunks) == 0 {
		// empty note: no vectors; record hash so we don't retry forever
		return ix.reg.Put(rel, registry.NoteRecord{Hash: hash, Indexed: true, GeneratedBy: generatedBy, LastUpdated: time.Now().UTC()})
	}

	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Text
	}
	denseAll, err := ix.prov.Embed(ctx, texts)
	if err != nil {
		return err
	}
	stopwords := sparse.DefaultStopwords()
	title := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	points := make([]vectordb.Point, 0, len(chunks))
	ids := make([]uint64, 0, len(chunks))
	for i, c := range chunks {
		id := ChunkID(rel, c.Index)
		ids = append(ids, id)
		snippet := c.Text
		if len(snippet) > snippetLen {
			snippet = snippet[:snippetLen]
		}
		points = append(points, vectordb.Point{
			ID: id, Path: rel, Folder: folderSegments(rel), ChunkIndex: c.Index, ChunkCount: len(chunks),
			Title: title, Tags: fm.Tags(), Area: fm.Area(), Topic: fm.Topic(),
			GeneratedBy: generatedBy, Updated: time.Now().UTC(),
			Dense: denseAll[i], Sparse: sparse.Encode(c.Text, stopwords), Snippet: snippet,
		})
	}
	if err := ix.store.Upsert(ctx, points); err != nil {
		return err
	}
	return ix.reg.Put(rel, registry.NoteRecord{
		Hash: hash, Indexed: true, ChunkIDs: ids, GeneratedBy: generatedBy, LastUpdated: time.Now().UTC(),
	})
}

// Bootstrap walks included folders, indexing missing/stale notes and pruning
// registry entries whose files no longer exist.
func (ix *Indexer) Bootstrap(ctx context.Context) (BootstrapStats, error) {
	var stats BootstrapStats
	seen := map[string]bool{}
	err := filepath.WalkDir(ix.vc.Path, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(ix.vc.Path, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if config.ValidateRelPath(ix.vc, rel) != nil {
			return nil
		}
		seen[rel] = true
		rec, ok, err := ix.reg.Get(rel)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		hash := sha256Hex(data)
		if ok && rec.Hash == hash && rec.Indexed {
			stats.Skipped++
			return nil
		}
		if err := ix.index(ctx, rel, data, hash, rec.GeneratedBy); err != nil {
			return fmt.Errorf("bootstrap %s: %w", rel, err)
		}
		stats.Indexed++
		return nil
	})
	if err != nil {
		return stats, err
	}
	all, err := ix.reg.All()
	if err != nil {
		return stats, err
	}
	for rel := range all {
		if !seen[rel] {
			if err := ix.RemovePath(ctx, rel); err == nil {
				stats.Removed++
			}
		}
	}
	return stats, nil
}

// Search embeds the query, runs hybrid search, and dedupes by path (best score).
func (ix *Indexer) Search(ctx context.Context, query string, filter vectordb.SearchFilter, topK int) ([]vectordb.SearchResult, error) {
	vecs, err := ix.prov.Embed(ctx, []string{query})
	if err != nil {
		return nil, err
	}
	res, err := ix.store.Search(ctx, vecs[0], sparse.Encode(query, sparse.DefaultStopwords()), filter, topK)
	if err != nil {
		return nil, err
	}
	best := map[string]vectordb.SearchResult{}
	order := []string{}
	for _, r := range res {
		if prev, ok := best[r.Path]; !ok || r.Score > prev.Score {
			if !ok {
				order = append(order, r.Path)
			}
			best[r.Path] = r
		}
	}
	out := make([]vectordb.SearchResult, 0, len(order))
	for _, p := range order {
		out = append(out, best[p])
		if len(out) >= topK {
			break
		}
	}
	return out, nil
}

// Ping probes the embedding provider and the vector store. Used by /v1/health.
func (ix *Indexer) Ping(ctx context.Context) (embedOK, storeOK bool, embedErr, storeErr error) {
	if _, err := ix.prov.Embed(ctx, []string{"ping"}); err != nil {
		embedOK, embedErr = false, err
	} else {
		embedOK = true
	}
	if err := ix.store.EnsureCollection(ctx, 0); err != nil {
		storeOK, storeErr = false, err
	} else {
		storeOK = true
	}
	return
}

func folderSegments(rel string) []string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) > 1 {
		return parts[:len(parts)-1]
	}
	return nil
}

func sha256Hex(data []byte) string {
	h := sha256.Sum256(data)
	return fmt.Sprintf("%x", h)
}

// writeAtomic writes via temp file + rename so watchers see one clean event.
// Parent directories are created if missing.
func writeAtomic(abs string, data []byte) error {
	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vaultd-tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), abs)
}
