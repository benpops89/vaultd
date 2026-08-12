// Package registry stores per-note index metadata in a bbolt database.
package registry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

var bucket = []byte("notes")

type NoteRecord struct {
	Hash        string
	Indexed     bool
	ChunkIDs    []uint64
	GeneratedBy string
	LastUpdated time.Time
}

type Registry struct {
	db *bolt.DB
}

func Open(path string) (*Registry, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("registry dir: %w", err)
		}
	}
	db, err := bolt.Open(path, 0o600, nil)
	if err != nil {
		return nil, fmt.Errorf("open registry: %w", err)
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(bucket)
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	return &Registry{db: db}, nil
}

func (r *Registry) Get(path string) (NoteRecord, bool, error) {
	var rec NoteRecord
	err := r.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		v := b.Get([]byte(path))
		if v == nil {
			return nil
		}
		return json.Unmarshal(v, &rec)
	})
	if err != nil {
		return rec, false, err
	}
	if rec.Hash == "" && rec.LastUpdated.IsZero() && rec.GeneratedBy == "" && len(rec.ChunkIDs) == 0 {
		return rec, false, nil
	}
	return rec, true, nil
}

func (r *Registry) Put(path string, rec NoteRecord) error {
	return r.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		v, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		return b.Put([]byte(path), v)
	})
}

func (r *Registry) Delete(path string) error {
	return r.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucket).Delete([]byte(path))
	})
}

func (r *Registry) All() (map[string]NoteRecord, error) {
	out := map[string]NoteRecord{}
	err := r.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucket).ForEach(func(k, v []byte) error {
			var rec NoteRecord
			if err := json.Unmarshal(v, &rec); err != nil {
				return err
			}
			out[string(k)] = rec
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *Registry) Close() error { return r.db.Close() }
