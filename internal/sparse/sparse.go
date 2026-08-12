// Package sparse computes BM25-style sparse vectors in-process.
package sparse

import (
	"hash/fnv"
	"strings"
)

type Vector struct {
	Indices []uint64
	Values  []float32
}

// Encode tokenizes text (lowercase, non-alphanumeric split), drops stopwords,
// and emits TF-weighted, ascending, 32-bit-truncated hashed indices.
func Encode(text string, stopwords map[string]struct{}) Vector {
	tf := map[string]int{}
	for _, tok := range tokenize(text) {
		if _, skip := stopwords[tok]; skip {
			continue
		}
		tf[tok]++
	}
	if len(tf) == 0 {
		return Vector{}
	}
	indices := make([]uint64, 0, len(tf))
	values := make([]float32, 0, len(tf))
	for tok, count := range tf {
		indices = append(indices, hash(tok))
		values = append(values, float32(count))
	}
	// insertion sort (vocab is small); must be strictly ascending for Qdrant
	for i := 1; i < len(indices); i++ {
		for j := i; j > 0 && indices[j] < indices[j-1]; j-- {
			indices[j], indices[j-1] = indices[j-1], indices[j]
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
	return Vector{Indices: indices, Values: values}
}

func tokenize(text string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func hash(s string) uint64 {
	h := fnv.New32a()
	h.Write([]byte(s))
	return uint64(h.Sum32()) // 32-bit truncation keeps indices < 2^32
}

func DefaultStopwords() map[string]struct{} {
	words := []string{"the", "a", "an", "and", "or", "but", "if", "then", "else",
		"for", "to", "of", "in", "on", "at", "by", "with", "from", "is", "are",
		"was", "were", "be", "been", "it", "this", "that", "these", "those",
		"i", "you", "we", "they", "he", "she", "not", "as", "so", "do", "does"}
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}
