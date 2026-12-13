// Package dsearch contains the optional dsearch adapters: its bbolt file
// metastore for candidate discovery and its CLI for exact-word search.
//
// These are deliberately outside the core indexing/search packages so the
// core does not depend on dsearch, bbolt, or subprocesses.
package dsearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Metastore reads dsearch's file list. It never writes to the database.
type Metastore struct {
	Path string
	// Timeout bounds opening the database. Defaults to 2s.
	Timeout time.Duration
}

// Paths returns the paths in dsearch's files bucket for which keep returns
// true. The metastore is opened read-only.
func (m Metastore) Paths(ctx context.Context, keep func(string) bool) ([]string, error) {
	if m.Path == "" {
		return nil, errors.New("dsearch metastore path is empty")
	}
	timeout := m.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	db, err := bolt.Open(m.Path, 0o444, &bolt.Options{ReadOnly: true, Timeout: timeout})
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var paths []string
	err = db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("files"))
		if b == nil {
			return errors.New("dsearch metastore has no files bucket")
		}
		return b.ForEach(func(k, _ []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := string(k)
			if keep != nil && !keep(p) {
				return nil
			}
			paths = append(paths, p)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return paths, nil
}

// Searcher runs `dsearch search` for the lexical channel.
type Searcher struct {
	Binary        string
	Timeout       time.Duration
	FuzzyMax      int
	MinFuzzyScore float64
}

// Search returns matching file paths. Set fuzzy for one typo-tolerant retry.
func (s Searcher) Search(ctx context.Context, query string, limit int, fuzzy bool) ([]string, error) {
	bin := s.Binary
	if bin == "" {
		bin = "dsearch"
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := []string{"search", query, "--json", "--limit", fmt.Sprintf("%d", limit)}
	if fuzzy {
		args = append(args, "--fuzzy")
	}
	out, err := exec.CommandContext(cctx, bin, args...).Output()
	if err != nil {
		return nil, err
	}
	var r struct {
		Hits []struct {
			ID    string  `json:"id"`
			Score float64 `json:"score"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, err
	}
	minFuzzy := s.MinFuzzyScore
	if minFuzzy <= 0 {
		minFuzzy = 0.02
	}
	paths := make([]string, 0, len(r.Hits))
	for _, h := range r.Hits {
		if fuzzy && h.Score < minFuzzy {
			continue
		}
		paths = append(paths, h.ID)
	}
	return paths, nil
}
