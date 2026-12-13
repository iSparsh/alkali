package corpus

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/sparsh/alkali/internal/config"
)

func testCfg(root string) *config.Config {
	cfg := config.Default()
	cfg.Index.Roots = []string{root}
	cfg.Index.DataDir = filepath.Join(root, ".alkali")
	cfg.Index.SkipHidden = true
	cfg.Index.MaxDepth = 0
	return cfg
}

func TestDiscoverWalk(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"a.txt":             "hi",
		"sub/b.pdf":         "%PDF",
		".hidden.txt":       "no",
		"node_modules/x.js": "no",
		"sub/deep/c.go":     "package main",
		"empty/.keep":       "no",
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := testCfg(root)
	got, err := Discover(cfg, "walk")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d files: %+v", len(got), got)
	}
	names := map[string]bool{}
	for _, f := range got {
		names[filepath.Base(f.Path)] = true
	}
	for _, want := range []string{"a.txt", "b.pdf"} {
		if !names[want] {
			t.Errorf("missing %s", want)
		}
	}
	for _, no := range []string{"c.go", ".hidden.txt", "x.js"} {
		if names[no] {
			t.Errorf("unexpected %s", no)
		}
	}

	// Code is opt-in.
	cfg.Index.IndexCode = true
	got, err = Discover(cfg, "walk")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("with code: got %d files", len(got))
	}
}

func TestDiscoverDsearch(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a.txt")
	b := filepath.Join(root, "b.txt")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	for _, p := range []string{a, b, outside} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	meta := filepath.Join(root, "meta.db")
	db, err := bolt.Open(meta, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		bk, err := tx.CreateBucketIfNotExists([]byte("files"))
		if err != nil {
			return err
		}
		for _, p := range []string{a, b, outside} {
			if err := bk.Put([]byte(p), make([]byte, 16)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	cfg := testCfg(root)
	cfg.Candidate.DsearchMetastore = meta
	got, err := Discover(cfg, "dsearch")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d files: %+v", len(got), got)
	}
}
