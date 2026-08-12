package chunker

import (
	"strings"
	"testing"
)

func cfg() Config {
	return Config{ChunkChars: 100, OverlapChars: 20, WholeNoteMax: 150}
}

func TestShortNoteIsSingleChunk(t *testing.T) {
	chunks := ChunkNote("short note", cfg())
	if len(chunks) != 1 || chunks[0].Text != "short note" || chunks[0].Index != 0 {
		t.Fatalf("unexpected chunks: %+v", chunks)
	}
}

func TestEmptyNoteNoChunks(t *testing.T) {
	if got := ChunkNote("", cfg()); len(got) != 0 {
		t.Fatalf("expected no chunks, got %+v", got)
	}
}

func TestLongNoteChunksWithOverlap(t *testing.T) {
	text := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 30) // ~1170 chars
	chunks := ChunkNote(text, cfg())
	if len(chunks) < 5 {
		t.Fatalf("expected many chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if c.Index != i {
			t.Errorf("chunk %d has index %d", i, c.Index)
		}
		if len(c.Text) > 100 {
			t.Errorf("chunk %d too long: %d", i, len(c.Text))
		}
	}
	// overlap: chunk i+1 must share a tail of chunk i
	if !strings.Contains(chunks[1].Text, strings.Fields(chunks[0].Text)[len(strings.Fields(chunks[0].Text))-3]) {
		t.Errorf("chunks do not overlap: %q ... %q", chunks[0].Text, chunks[1].Text)
	}
}

func TestBoundaryPrefersParagraphBreak(t *testing.T) {
	para := strings.Repeat("a", 60) + "\n\n" + strings.Repeat("b", 60)
	chunks := ChunkNote(para, Config{ChunkChars: 70, OverlapChars: 10, WholeNoteMax: 50})
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
	if !strings.Contains(chunks[0].Text, "a") || strings.Contains(chunks[0].Text, "b") {
		t.Errorf("chunk 0 should end at paragraph break: %q", chunks[0].Text)
	}
}

func TestWholeNoteMaxRespected(t *testing.T) {
	text := strings.Repeat("x", 140)
	if got := ChunkNote(text, cfg()); len(got) != 1 {
		t.Fatalf("note under WholeNoteMax should be single chunk, got %d", len(got))
	}
}
