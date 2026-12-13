package extract

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzChunkText(f *testing.F) {
	f.Add("hello world", 100, 10)
	f.Add(strings.Repeat("नमस्ते 😀 ", 50), 20, 5)
	f.Fuzz(func(t *testing.T, s string, max, overlap int) {
		max = 64 + absInt(max)%4096
		overlap = overlap % max
		if overlap < 0 {
			overlap = -overlap
		}
		chunks := ChunkText(s, max, overlap)
		for _, c := range chunks {
			if !utf8.ValidString(c) {
				t.Fatalf("invalid utf8")
			}
			if n := utf8.RuneCountInString(c); n > max {
				t.Fatalf("chunk has %d runes > %d", n, max)
			}
		}
	})
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func FuzzStructuredSample(f *testing.F) {
	f.Add([]byte(`[{"a":1},{"b":2}]`), ".json")
	f.Add([]byte("a,b\n1,2\n3,4\n"), ".csv")
	f.Add([]byte("2026-01-01 INFO hello 123\n2026-01-01 INFO hello 456\n"), ".log")
	f.Fuzz(func(t *testing.T, b []byte, ext string) {
		if len(b) > 1<<20 {
			return
		}
		switch ext {
		case ".json", ".jsonl", ".csv", ".tsv", ".log":
		default:
			ext = ".json"
		}
		_ = structuredSample(b, ext, 8)
	})
}
