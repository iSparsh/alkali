package extract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/store"
)

func TestSummarize(t *testing.T) {
	text := "# Filing your return\n\nThis guide explains how to file a state tax return for 2025. " +
		"You can pay online or by mail. Keep a copy of the confirmation.\n\n## Refunds\n\n" +
		"Refunds are issued after the return is processed. " + strings.Repeat("tax refund processing ", 100)
	s := Summarize("Wisconsin tax guide", text, 500)
	for _, want := range []string{"Wisconsin tax guide", "Filing your return", "tax"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary missing %q: %s", want, s)
		}
	}
	if len([]rune(s)) > 500 {
		t.Errorf("summary too long: %d", len([]rune(s)))
	}
}

func TestLargeTextGetsCardAndSample(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "long.md")
	var b strings.Builder
	b.WriteString("# Alpha\n\n")
	for i := 0; i < 400; i++ {
		b.WriteString("Alpha beta gamma delta epsilon zeta eta theta. ")
		if i%10 == 0 {
			b.WriteString("\n\n# Section\n\n")
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Index.DataDir = filepath.Join(dir, "data")
	cfg.Chunk.TextChars = 400
	cfg.Chunk.TextOverlap = 50
	cfg.Index.MaxChunksPerFile = 64
	plan := Plan{Mode: PlanFullText, MaxChunks: 5, Reason: "test", Card: true}
	src := Source{Path: path, Rel: "long.md", Title: "long", Kind: store.KindText, Ext: ".md", Size: int64(len(b.String()))}
	var parts []Part
	err := ExtractWithPlan(context.Background(), src, plan, cfg, func(p Part) error {
		parts = append(parts, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) == 0 || len(parts) > 5 {
		t.Fatalf("parts = %d", len(parts))
	}
	if !strings.HasPrefix(parts[0].Text, "Summary —") {
		t.Fatalf("first part is not a card: %q", parts[0].Text)
	}
}
