// Package app wires all components and runs the daemon.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"vaultd/internal/api"
	"vaultd/internal/config"
	"vaultd/internal/embed"
	"vaultd/internal/indexer"
	"vaultd/internal/registry"
	"vaultd/internal/vectordb"
	"vaultd/internal/watcher"
)

func Run(cfg *config.Config) error {
	reg, err := registry.Open(cfg.Storage.Registry)
	if err != nil {
		return err
	}
	defer reg.Close()

	prov, err := embed.New(cfg.Embedding)
	if err != nil {
		return err
	}
	store, err := vectordb.NewQdrant(cfg.Qdrant, uint64(cfg.Embedding.VectorSize), cfg.Embedding.Sparse)
	if err != nil {
		return err
	}
	defer store.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := store.EnsureCollection(ctx, uint64(cfg.Embedding.VectorSize)); err != nil {
		return fmt.Errorf("qdrant: %w", err)
	}

	ix := indexer.New(cfg.Vault, cfg.Index, prov, store, reg)
	stats, err := ix.Bootstrap(ctx)
	if err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	slog.Info("bootstrap complete", "indexed", stats.Indexed, "skipped", stats.Skipped, "removed", stats.Removed)

	w, err := watcher.New(cfg.Vault)
	if err != nil {
		return err
	}
	defer w.Close()
	if err := w.Start(ctx); err != nil {
		return err
	}

	rq := newRetryQueue(time.Second, 60*time.Second, 6)
	rq.start(ctx, func(ctx context.Context, job retryJob) error {
		if job.kind == watcher.Remove {
			return ix.RemovePath(ctx, job.path)
		}
		return ix.IndexPath(ctx, job.path)
	})
	defer rq.stop()

	// dispatch watcher events into the retry queue
	dispatchDone := make(chan struct{})
	go func() {
		defer close(dispatchDone)
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-w.Events():
				if !ok {
					return
				}
				rq.enqueue(retryJob{path: ev.Path, kind: ev.Kind})
			}
		}
	}()

	srv := &http.Server{
		Addr:    fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port),
		Handler: api.NewServer(cfg, ix, cfg.AgentTokens()),
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("vaultd listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		return err
	case <-sig:
		slog.Info("shutting down")
		cancel()
		<-dispatchDone
		shutdownCtx, sc := context.WithTimeout(context.Background(), 5*time.Second)
		defer sc()
		return srv.Shutdown(shutdownCtx)
	}
}

func Doctor(cfg *config.Config) error {
	reg, err := registry.Open(cfg.Storage.Registry)
	if err != nil {
		return fmt.Errorf("registry: %w", err)
	}
	defer reg.Close()
	all, err := reg.All()
	if err != nil {
		return err
	}
	prov, err := embed.New(cfg.Embedding)
	if err != nil {
		return err
	}
	if _, err := prov.Embed(context.Background(), []string{"ping"}); err != nil {
		return fmt.Errorf("embedding provider: %w", err)
	}
	store, err := vectordb.NewQdrant(cfg.Qdrant, uint64(cfg.Embedding.VectorSize), cfg.Embedding.Sparse)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.EnsureCollection(context.Background(), uint64(cfg.Embedding.VectorSize)); err != nil {
		return fmt.Errorf("qdrant: %w", err)
	}
	slog.Info("doctor ok", "registry_entries", len(all), "provider", cfg.Embedding.Provider, "qdrant", cfg.Qdrant.URL)
	return nil
}

// ---- retry queue ----

type retryJob struct {
	path string
	kind watcher.Kind // Write = index, Remove = delete
}

type retryQueue struct {
	mu          sync.Mutex
	jobs        map[string]int // path -> attempt count
	minBackoff  time.Duration
	maxBackoff  time.Duration
	maxAttempts int
	ch          chan retryJob
	done        chan struct{}
	quit        chan struct{}
}

func newRetryQueue(minB, maxB time.Duration, maxAttempts int) *retryQueue {
	return &retryQueue{
		jobs: map[string]int{}, minBackoff: minB, maxBackoff: maxB, maxAttempts: maxAttempts,
		ch: make(chan retryJob, 512), done: make(chan struct{}), quit: make(chan struct{}),
	}
}

func (q *retryQueue) start(ctx context.Context, work func(context.Context, retryJob) error) {
	go func() {
		defer close(q.done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-q.quit:
				return
			case job := <-q.ch:
				if err := work(ctx, job); err != nil {
					q.mu.Lock()
					attempts := q.jobs[job.path] + 1
					q.jobs[job.path] = attempts
					q.mu.Unlock()
					if attempts >= q.maxAttempts {
						slog.Error("index job failed permanently", "path", job.path, "attempts", attempts, "err", err)
						q.mu.Lock()
						delete(q.jobs, job.path)
						q.mu.Unlock()
						continue
					}
					backoff := q.minBackoff << (attempts - 1)
					if backoff > q.maxBackoff {
						backoff = q.maxBackoff
					}
					time.AfterFunc(backoff, func() { q.ch <- job })
				} else {
					q.mu.Lock()
					delete(q.jobs, job.path)
					q.mu.Unlock()
				}
			}
		}
	}()
}

func (q *retryQueue) enqueue(job retryJob) {
	select {
	case q.ch <- job:
	default: // full: drop; a later fsnotify event or bootstrap will reconcile
	}
}

func (q *retryQueue) stop() {
	close(q.quit)
	<-q.done
}
