package core

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/index"
)

func TestIndexRootsOverrideDoesNotMutateEngine(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()
	if err := os.WriteFile(filepath.Join(second, "note.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Index.Roots = []string{first}
	cfg.Index.DataDir = t.TempDir()
	eng := New(cfg)
	stats, err := eng.Index(context.Background(), index.Options{
		DryRun: true, Source: "walk", Roots: []string{second},
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Seen != 1 {
		t.Fatalf("seen = %d, want 1", stats.Seen)
	}
	if len(cfg.Index.Roots) != 1 || cfg.Index.Roots[0] != first {
		t.Fatalf("engine roots mutated: %v", cfg.Index.Roots)
	}
}
