package sparse

import (
	"reflect"
	"testing"
)

func TestEncodeDeterministicAndSorted(t *testing.T) {
	v1 := Encode("the quick brown fox jumps over the lazy dog", DefaultStopwords())
	v2 := Encode("the quick brown fox jumps over the lazy dog", DefaultStopwords())
	if !reflect.DeepEqual(v1, v2) {
		t.Fatalf("encode not deterministic: %+v vs %+v", v1, v2)
	}
	if len(v1.Indices) != len(v1.Values) {
		t.Fatalf("indices/values length mismatch")
	}
	for i := 1; i < len(v1.Indices); i++ {
		if v1.Indices[i] <= v1.Indices[i-1] {
			t.Fatalf("indices not strictly ascending: %v", v1.Indices)
		}
	}
	for _, idx := range v1.Indices {
		if idx >= 1<<32 {
			t.Fatalf("index %d exceeds 32 bits", idx)
		}
	}
}

func TestEncodeTermFrequency(t *testing.T) {
	v := Encode("alpha beta alpha", map[string]struct{}{})
	// "alpha" appears twice -> its value must be double "beta"'s value
	var alpha, beta float32
	for i, idx := range v.Indices {
		switch stringFromHash(idx) {
		case "alpha":
			alpha = v.Values[i]
		case "beta":
			beta = v.Values[i]
		}
	}
	if alpha == 0 || beta == 0 || alpha != 2*beta {
		t.Fatalf("tf weights wrong: alpha=%v beta=%v", alpha, beta)
	}
}

func TestStopwordsRemoved(t *testing.T) {
	v := Encode("the and or quick", map[string]struct{}{"the": {}, "and": {}, "or": {}})
	if len(v.Indices) != 1 {
		t.Fatalf("expected only 'quick', got %+v", v)
	}
}

func TestEmptyText(t *testing.T) {
	v := Encode("   ", map[string]struct{}{})
	if len(v.Indices) != 0 {
		t.Fatalf("expected empty vector, got %+v", v)
	}
}

// stringFromHash is test-only inverse of the hash used by Encode.
func stringFromHash(idx uint64) string {
	for _, s := range []string{"alpha", "beta", "quick", "brown", "fox", "jumps", "over", "lazy", "dog", "the", "and", "or"} {
		if hash(s) == idx {
			return s
		}
	}
	return ""
}
