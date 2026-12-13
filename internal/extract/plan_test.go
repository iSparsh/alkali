package extract

import (
	"strings"
	"testing"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/store"
)

func TestPlanFor(t *testing.T) {
	cfg := config.Default()
	cases := []struct {
		src  Source
		mode PlanMode
	}{
		{Source{Path: "/x/a.go", Kind: store.KindCode, Size: 100}, PlanCode},
		{Source{Path: "/x/a.pdf", Kind: store.KindPDF, Size: 100}, PlanPDF},
		{Source{Path: "/x/a.png", Kind: store.KindImage, Size: 100}, PlanImage},
		{Source{Path: "/x/a.xlsx", Kind: store.KindSheet, Size: 100}, PlanStructured},
		{Source{Path: "/x/a.json", Kind: store.KindText, Size: 1 << 20}, PlanStructured},
		{Source{Path: "/x/a.txt", Kind: store.KindText, Size: 100}, PlanFullText},
		{Source{Path: "/x/a.bin", Kind: store.KindOther, Size: 100}, PlanMetadata},
		{Source{Path: "/x/a.mp4", Kind: store.KindVideo, Size: 100}, PlanMedia},
	}
	for _, c := range cases {
		got := PlanFor(c.src, cfg)
		if got.Mode != c.mode {
			t.Errorf("%s: mode %s, want %s", c.src.Path, got.Mode, c.mode)
		}
		if got.MaxChunks <= 0 || got.Reason == "" {
			t.Errorf("%s: incomplete plan %+v", c.src.Path, got)
		}
	}
}

func TestStructuredJSONSamplesSpread(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < 10000; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"id":`)
		b.WriteString(strings.Repeat("1", 1))
		b.WriteString(`,"name":"record"}`)
	}
	b.WriteString("]")
	out := structuredSample([]byte(b.String()), ".json", 10)
	if strings.Count(out, "record") > 12 {
		t.Fatalf("sampled too many records: %d", strings.Count(out, "record"))
	}
	if !strings.Contains(out, "10000 records") {
		t.Fatalf("missing record count: %s", out[:min(len(out), 100)])
	}
}

func TestSampleChunksKeepsEnds(t *testing.T) {
	chunks := make([]string, 100)
	for i := range chunks {
		chunks[i] = "chunk"
	}
	chunks[0] = "FIRST"
	chunks[99] = "LAST"
	out := sampleChunks(chunks, 10)
	if len(out) != 10 {
		t.Fatalf("len = %d", len(out))
	}
	if out[0] != "FIRST" || out[len(out)-1] != "LAST" {
		t.Fatalf("ends: %q ... %q", out[0], out[len(out)-1])
	}
}

func TestContiguousRuns(t *testing.T) {
	got := contiguousRuns([]int{1, 2, 3, 7, 9, 10})
	want := [][2]int{{1, 3}, {7, 7}, {9, 10}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
