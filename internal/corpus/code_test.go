package corpus

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/store"
)

func TestCodeIsSkippedByDefault(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"notes.md":   "hello",
		"main.go":    "package main",
		"app.min.js": "var x=1;",
		"big.go":     string(make([]byte, 0)),
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.Index.Roots = []string{root}
	cfg.Index.DataDir = filepath.Join(root, ".alkali")
	cfg.Index.SkipHidden = true
	got, err := Discover(context.Background(), cfg, "walk", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Kind != store.KindText {
		t.Fatalf("default discovery = %+v", got)
	}

	cfg.Index.IndexCode = true
	got, err = Discover(context.Background(), cfg, "walk", nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range got {
		names[filepath.Base(f.Path)] = true
	}
	if !names["main.go"] {
		t.Fatal("code not enabled")
	}
	if names["app.min.js"] {
		t.Fatal("minified code should still be skipped")
	}
}
