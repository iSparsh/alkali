package dsearch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func TestMetastorePaths(t *testing.T) {
	dir := t.TempDir()
	meta := filepath.Join(dir, "meta.db")
	db, err := bolt.Open(meta, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")}
	if err := db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("files"))
		if err != nil {
			return err
		}
		return b.Put([]byte(want[0]), []byte("meta"))
	}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	got, err := Metastore{Path: meta}.Paths(context.Background(), func(p string) bool {
		return filepath.Base(p) == "a.txt"
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("paths = %v, want %v", got, want[:1])
	}
}

func TestMetastoreMissingPath(t *testing.T) {
	_, err := Metastore{}.Paths(context.Background(), nil)
	if err == nil {
		t.Fatal("expected an error for an empty path")
	}
}

func TestSearcherParsesHits(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "dsearch")
	script := "#!/bin/sh\nprintf '%s' '{\"hits\":[{\"id\":\"/tmp/a.txt\"},{\"id\":\"/tmp/b.txt\"}]}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := Searcher{Binary: bin}.Search(context.Background(), "query", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "/tmp/a.txt" {
		t.Fatalf("hits = %v", got)
	}
}

func TestSearcherFiltersLowFuzzyScores(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "dsearch")
	script := "#!/bin/sh\nprintf '%s' '{\"hits\":[{\"id\":\"/tmp/junk\",\"score\":0.005},{\"id\":\"/tmp/hit\",\"score\":0.05}]}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := Searcher{Binary: bin, MinFuzzyScore: 0.02}.Search(context.Background(), "qzxv", 10, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "/tmp/hit" {
		t.Fatalf("hits = %v", got)
	}
}
