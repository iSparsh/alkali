package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultValid(t *testing.T) {
	cfg := Default()
	cfg.Index.Roots = []string{t.TempDir()}
	cfg.Index.DataDir = t.TempDir()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Model.Dim != DefaultDim {
		t.Fatalf("dim = %d", cfg.Model.Dim)
	}
	if cfg.Model.Parallel != 0 {
		t.Fatalf("parallel = %d, want auto (0)", cfg.Model.Parallel)
	}
	if !cfg.Model.AutoStop {
		t.Fatal("auto_stop should default to true")
	}
	if cfg.Search.MinConfidence != 0.5 {
		t.Fatalf("min_confidence = %v", cfg.Search.MinConfidence)
	}
	if cfg.Index.OCRImages || cfg.Index.OCRScreenshots {
		t.Fatal("image OCR should be opt-in")
	}
	if cfg.Search.ChunkTopK == 0 || cfg.Chunk.TextChars == 0 {
		t.Fatal("defaults not applied")
	}
}

func TestWriteLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfg := Default()
	cfg.Index.Roots = []string{dir}
	cfg.Index.DataDir = filepath.Join(dir, "data")
	path := filepath.Join(dir, "config.toml")
	if err := WriteDefault(cfg, path, false); err != nil {
		t.Fatal(err)
	}
	if err := WriteDefault(cfg, path, false); err == nil {
		t.Fatal("expected overwrite refusal")
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Index.Roots[0] != dir {
		t.Fatalf("roots = %v", got.Index.Roots)
	}
	if got.Model.Port != cfg.Model.Port {
		t.Fatalf("port = %d", got.Model.Port)
	}
	if got.Path != path {
		t.Fatalf("path = %s", got.Path)
	}
}

func TestExpandPath(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got := ExpandPath("~/x"); got != filepath.Join(home, "x") {
		t.Fatalf("got %s", got)
	}
	t.Setenv("ALKALI_TEST_X", "/tmp/x")
	if got := ExpandPath("$ALKALI_TEST_X/y"); got != "/tmp/x/y" {
		t.Fatalf("got %s", got)
	}
}

func TestValidateDim(t *testing.T) {
	cfg := Default()
	cfg.Index.Roots = []string{t.TempDir()}
	cfg.Index.DataDir = t.TempDir()
	cfg.Model.Dim = 300
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected dim validation error")
	}
}
