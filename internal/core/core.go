// Package core wires the indexing/search engine to its optional external
// adapters. CLI and API clients should construct an Engine instead of calling
// index/search with concrete dsearch dependencies.
package core

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/corpus"
	"github.com/sparsh/alkali/internal/dsearch"
	"github.com/sparsh/alkali/internal/embed"
	"github.com/sparsh/alkali/internal/index"
	"github.com/sparsh/alkali/internal/search"
	"github.com/sparsh/alkali/internal/store"
)

// Engine is the application-facing core. The CLI, HTTP API, and future TUI all
// use this instead of constructing adapters themselves.
type Engine struct {
	cfg       *config.Config
	candidate corpus.PathLister
	lexical   search.LexicalSearcher
}

// New builds an Engine with the optional dsearch adapters. Missing dsearch is
// not fatal: discovery falls back to the filesystem walk and lexical search is
// skipped.
func New(cfg *config.Config) *Engine {
	var candidate corpus.PathLister
	if cfg.Candidate.DsearchMetastore != "" {
		candidate = dsearch.Metastore{Path: cfg.Candidate.DsearchMetastore}
	}
	lexical := dsearch.Searcher{
		Binary:        cfg.Dsearch.Binary,
		Timeout:       time.Duration(cfg.Dsearch.TimeoutMS) * time.Millisecond,
		MinFuzzyScore: 0.02,
	}
	return &Engine{cfg: cfg, candidate: candidate, lexical: lexical}
}

// Config returns the engine configuration.
func (e *Engine) Config() *config.Config { return e.cfg }

// Status is a UI/API-friendly snapshot of config, index, models, and server.
type Status struct {
	Config  string                  `json:"config"`
	DataDir string                  `json:"data_dir"`
	Roots   []string                `json:"roots"`
	Index   *store.Stats            `json:"index,omitempty"`
	Models  []embed.ModelFileStatus `json:"models"`
	Server  embed.Status            `json:"server"`
	Dsearch string                  `json:"dsearch_metastore"`
}

// Status reads the current index and server state without starting anything.
func (e *Engine) Status(ctx context.Context) Status {
	st := Status{
		Config: e.cfg.Path, DataDir: e.cfg.Index.DataDir, Roots: e.cfg.Index.Roots,
		Models:  embed.CheckModels(e.cfg),
		Server:  embed.NewServer(e.cfg).Status(ctx),
		Dsearch: e.cfg.Candidate.DsearchMetastore,
	}
	if _, err := os.Stat(e.cfg.DBPath()); err == nil {
		if db, err := store.Open(e.cfg.DBPath()); err == nil {
			st.Index, _ = db.Stats(e.cfg.VectorPath())
			db.Close()
		}
	}
	return st
}

// Index runs an indexing pass with the configured candidate source.
func (e *Engine) Index(ctx context.Context, opts index.Options, out io.Writer) (*index.Stats, error) {
	if opts.Candidates == nil {
		opts.Candidates = e.candidate
	}
	cfg := e.cfg
	if len(opts.Roots) > 0 {
		// index.Run applies Roots to the config; keep per-request overrides
		// from leaking into the long-lived engine/API.
		clone := *e.cfg
		clone.Index = e.cfg.Index
		clone.Index.Roots = append([]string(nil), opts.Roots...)
		cfg = &clone
	}
	return index.Run(ctx, cfg, opts, out)
}

// OpenSearch opens a searcher that reuses metadata and vectors across queries.
// Callers must close it.
func (e *Engine) OpenSearch() (*search.Searcher, error) {
	return search.OpenWith(e.cfg, e.lexical)
}

// Search runs one query and closes the searcher.
func (e *Engine) Search(ctx context.Context, raw string, opts search.Options) (*search.Response, error) {
	s, err := e.OpenSearch()
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.Search(ctx, raw, opts)
}
