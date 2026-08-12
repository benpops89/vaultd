package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vaultd/internal/config"
)

func setup(t *testing.T) (*Watcher, *config.VaultConfig) {
	t.Helper()
	vault := filepath.Join(t.TempDir(), "vault")
	os.MkdirAll(filepath.Join(vault, "Areas", "Vitality"), 0o755)
	os.MkdirAll(filepath.Join(vault, "Projects"), 0o755)
	vc := config.VaultConfig{Path: vault, IncludeFolders: []string{"Areas", "Projects"}, Extensions: []string{".md"}}
	w, err := New(vc, WithDebounce(50*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return w, &vc
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(abs), 0o755)
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func waitEvent(t *testing.T, evs <-chan Event, want Kind) Event {
	t.Helper()
	select {
	case e := <-evs:
		if e.Kind != want {
			t.Fatalf("event kind = %v, want %v (path %s)", e.Kind, want, e.Path)
		}
		return e
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for event")
		return Event{}
	}
}

func TestCreateEmitsDebouncedWrite(t *testing.T) {
	w, vc := setup(t)
	write(t, vc.Path, "Areas/Vitality/Running.md", "# hi")
	e := waitEvent(t, w.Events(), Write)
	if e.Path != "Areas/Vitality/Running.md" {
		t.Fatalf("path = %q", e.Path)
	}
}

func TestRapidWritesDebouncedToOne(t *testing.T) {
	w, vc := setup(t)
	for i := 0; i < 3; i++ {
		write(t, vc.Path, "Projects/App.md", "# v")
		time.Sleep(10 * time.Millisecond)
	}
	e := waitEvent(t, w.Events(), Write)
	if e.Path != "Projects/App.md" {
		t.Fatalf("path = %q", e.Path)
	}
	select {
	case e2 := <-w.Events():
		t.Fatalf("unexpected second event: %+v", e2)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestRemoveEmitsImmediately(t *testing.T) {
	w, vc := setup(t)
	write(t, vc.Path, "Areas/Vitality/Running.md", "# hi")
	waitEvent(t, w.Events(), Write)
	os.Remove(filepath.Join(vc.Path, "Areas", "Vitality", "Running.md"))
	e := waitEvent(t, w.Events(), Remove)
	if e.Path != "Areas/Vitality/Running.md" {
		t.Fatalf("path = %q", e.Path)
	}
}

func TestExcludedFilesAndFoldersIgnored(t *testing.T) {
	w, vc := setup(t)
	write(t, vc.Path, "Notes/ignored.md", "x")       // folder not in include list
	write(t, vc.Path, "Areas/Vitality/img.png", "x") // extension not allowed
	os.MkdirAll(filepath.Join(vc.Path, "Areas", "Vitality", "sub"), 0o755)
	time.Sleep(100 * time.Millisecond) // let the recursive watch on sub be added
	write(t, vc.Path, "Areas/Vitality/sub/deep.md", "x") // included: deep file
	e := waitEvent(t, w.Events(), Write)
	if e.Path != "Areas/Vitality/sub/deep.md" {
		t.Fatalf("path = %q, want deep.md", e.Path)
	}
	select {
	case e2 := <-w.Events():
		t.Fatalf("unexpected event for excluded path: %+v", e2)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestRenameNewDirWatched(t *testing.T) {
	w, vc := setup(t)
	// create a brand-new included directory and a file inside it
	os.MkdirAll(filepath.Join(vc.Path, "Projects", "Clients"), 0o755)
	time.Sleep(100 * time.Millisecond) // let the watch be added
	write(t, vc.Path, "Projects/Clients/acme.md", "# Acme")
	e := waitEvent(t, w.Events(), Write)
	if e.Path != "Projects/Clients/acme.md" {
		t.Fatalf("path = %q", e.Path)
	}
}
