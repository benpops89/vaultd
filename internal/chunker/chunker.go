// Package chunker splits note text into embeddable chunks.
package chunker

import "strings"

type Config struct {
	ChunkChars   int
	OverlapChars int
	WholeNoteMax int
}

type Chunk struct {
	Text  string
	Index int
}

// ChunkNote returns a single whole-note chunk below WholeNoteMax; otherwise
// splits into chunks of up to ChunkChars. Hard cuts overlap by OverlapChars
// to preserve context; cuts at paragraph/heading boundaries resume exactly at
// the boundary (natural semantic breaks need no overlap).
func ChunkNote(text string, cfg Config) []Chunk {
	text = strings.TrimSpace(text)
	if text == "" {
		return []Chunk{}
	}
	if len(text) <= cfg.WholeNoteMax {
		return []Chunk{{Text: text, Index: 0}}
	}
	var out []Chunk
	pos := 0
	lastEnd := 0
	for idx := 0; pos < len(text); idx++ {
		end := min(pos+cfg.ChunkChars, len(text))
		if end <= lastEnd {
			break // tail already covered by the previous chunk's overlap
		}
		boundary := false
		if end < len(text) {
			// prefer a paragraph or heading break inside the window
			window := text[max(pos, end-cfg.ChunkChars/2):end]
			if cut := findBoundary(window); cut >= 0 {
				end = max(pos, end-cfg.ChunkChars/2) + cut
				boundary = true
			}
		}
		chunk := strings.TrimSpace(text[pos:end])
		if chunk != "" {
			out = append(out, Chunk{Text: chunk, Index: idx})
		}
		lastEnd = end
		if boundary {
			pos = end
		} else {
			next := end - cfg.OverlapChars
			if next <= pos {
				next = end
			}
			pos = next
		}
	}
	return out
}

// findBoundary returns the last index of "\n\n" or "\n#" within s, else -1.
func findBoundary(s string) int {
	last := -1
	for _, marker := range []string{"\n\n", "\n# "} {
		if i := strings.LastIndex(s, marker); i > last {
			last = i
		}
	}
	return last
}
