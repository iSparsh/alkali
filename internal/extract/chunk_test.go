package extract

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sparsh/alkali/internal/store"
)

func TestChunkTextBoundsAndOverlap(t *testing.T) {
	text := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 80)
	chunks := ChunkText(text, 200, 40)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if !utf8.ValidString(c) {
			t.Fatalf("chunk %d is not valid utf8", i)
		}
		if n := utf8.RuneCountInString(c); n > 200 {
			t.Fatalf("chunk %d has %d runes", i, n)
		}
	}
	last := chunks[len(chunks)-1]
	if !strings.Contains(last, "lazy dog") {
		t.Fatalf("tail lost: %q", last)
	}
}

func TestChunkTextUnicode(t *testing.T) {
	text := strings.Repeat("नमस्ते दुनिया। 😀 ", 200)
	chunks := ChunkText(text, 100, 20)
	for _, c := range chunks {
		if !utf8.ValidString(c) {
			t.Fatal("invalid utf8")
		}
	}
}

func TestChunkCode(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 200; i++ {
		b.WriteString("func line")
		b.WriteString(string(rune('0' + i%10)))
		b.WriteString("() {}\n")
	}
	chunks := ChunkCode(b.String(), 40, 5)
	if len(chunks) < 5 {
		t.Fatalf("got %d chunks", len(chunks))
	}
	for _, c := range chunks {
		if n := strings.Count(c, "\n") + 1; n > 40 {
			t.Fatalf("chunk has %d lines", n)
		}
	}
}

func TestDetect(t *testing.T) {
	cases := []struct {
		path string
		kind store.Kind
	}{
		{"/x/report.pdf", store.KindPDF},
		{"/x/notes.md", store.KindText},
		{"/x/main.go", store.KindCode},
		{"/x/photo.JPG", store.KindImage},
		{"/x/song.flac", store.KindAudio},
		{"/x/clip.mkv", store.KindVideo},
		{"/x/tracker.xlsx", store.KindSheet},
		{"/x/deck.pptx", store.KindSlide},
		{"/x/random.bin", store.KindOther},
		{"/x/Makefile", store.KindText},
	}
	for _, c := range cases {
		k, _ := Detect(c.path)
		if k != c.kind {
			t.Errorf("%s: got %s, want %s", c.path, k, c.kind)
		}
	}
}

func TestDataLike(t *testing.T) {
	if !isDataLike(".json", strings.Repeat(`{"id":123,"v":456},`, 1000)) {
		t.Fatal("json should be data-like")
	}
	if isDataLike(".md", "This is a normal paragraph about tax returns and deadlines.") {
		t.Fatal("prose should not be data-like")
	}
}
