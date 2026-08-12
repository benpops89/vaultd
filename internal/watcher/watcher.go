// Package watcher watches the vault recursively and emits debounced,
// vault-relative events for included files only.
package watcher

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"vaultd/internal/config"
)

type Kind int

const (
	Write Kind = iota
	Remove
)

type Event struct {
	Path string // vault-relative
	Kind Kind
}

type Watcher struct {
	vc       config.VaultConfig
	debounce time.Duration
	fw       *fsnotify.Watcher
	events   chan Event
	mu       sync.Mutex
	timers   map[string]*time.Timer
	ctx      context.Context
	cancel   context.CancelFunc
}

type Option func(*Watcher)

func WithDebounce(d time.Duration) Option { return func(w *Watcher) { w.debounce = d } }

func New(vc config.VaultConfig, opts ...Option) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &Watcher{
		vc: vc, debounce: time.Second, fw: fw,
		events: make(chan Event, 256), timers: map[string]*time.Timer{},
		ctx: ctx, cancel: cancel,
	}
	for _, o := range opts {
		o(w)
	}
	return w, nil
}

func (w *Watcher) Events() <-chan Event { return w.events }

// Start adds recursive watches and begins the event loop.
func (w *Watcher) Start(ctx context.Context) error {
	if err := w.addRecursive(w.vc.Path); err != nil {
		return err
	}
	go w.loop()
	return nil
}

func (w *Watcher) Close() error {
	w.cancel()
	return w.fw.Close()
}

func (w *Watcher) addRecursive(root string) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path == root || w.dirIncluded(path) {
			return w.fw.Add(path)
		}
		return filepath.SkipDir
	})
}

// dirIncluded checks the top-level folder allowlist relative to the vault root.
func (w *Watcher) dirIncluded(dir string) bool {
	rel, err := filepath.Rel(w.vc.Path, dir)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	if strings.HasPrefix(rel, ".") {
		return false // .obsidian, .trash, etc.
	}
	if len(w.vc.IncludeFolders) == 0 {
		return true
	}
	top := strings.SplitN(rel, "/", 2)[0]
	for _, f := range w.vc.IncludeFolders {
		if top == f {
			return true
		}
	}
	return false
}

func (w *Watcher) loop() {
	for {
		select {
		case <-w.ctx.Done():
			return
		case _, ok := <-w.fw.Errors:
			if !ok {
				return
			}
			// errors are logged by the caller; keep watching
		case ev, ok := <-w.fw.Events:
			if !ok {
				return
			}
			w.handle(ev)
		}
	}
}

func (w *Watcher) handle(ev fsnotify.Event) {
	if ev.Op&fsnotify.Chmod != 0 {
		return
	}
	// New directories need recursive watches added before we filter files.
	if ev.Op&fsnotify.Create != 0 {
		if info, err := os.Stat(ev.Name); err == nil && info.IsDir() && w.dirIncluded(ev.Name) {
			w.addRecursive(ev.Name)
			return
		}
	}
	rel, ok := w.relPath(ev.Name)
	if !ok {
		return
	}
	if ev.Op&fsnotify.Remove != 0 {
		w.emit(rel, Remove)
		return
	}
	if ev.Op&fsnotify.Rename != 0 {
		if _, err := os.Stat(ev.Name); err == nil {
			w.emit(rel, Write)
		} else {
			w.emit(rel, Remove)
		}
		return
	}
	w.debounceEmit(rel, Write)
}

// relPath returns the vault-relative path if the file is within scope.
func (w *Watcher) relPath(abs string) (string, bool) {
	rel, err := filepath.Rel(w.vc.Path, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if config.ValidateRelPath(w.vc, rel) != nil {
		return "", false
	}
	return rel, true
}

func (w *Watcher) emit(rel string, k Kind) {
	select {
	case w.events <- Event{Path: rel, Kind: k}:
	case <-w.ctx.Done():
	}
}

func (w *Watcher) debounceEmit(rel string, k Kind) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t, ok := w.timers[rel]; ok {
		t.Stop()
	}
	w.timers[rel] = time.AfterFunc(w.debounce, func() {
		w.mu.Lock()
		delete(w.timers, rel)
		w.mu.Unlock()
		w.emit(rel, k)
	})
}
