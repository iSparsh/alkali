// Package api exposes the Alkali core over a small loopback HTTP/JSON API.
// It intentionally contains transport concerns only: search, preview, status,
// folder browsing, and indexing jobs.
package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/core"
	"github.com/sparsh/alkali/internal/index"
	"github.com/sparsh/alkali/internal/search"
	"github.com/sparsh/alkali/internal/store"
)

// Schema is the stable API contract identifier.
const Schema = "alkali.api.v1"

// Options configures the HTTP server.
type Options struct {
	Token   string
	Version string
}

// Server serves the Alkali API.
type Server struct {
	eng     *core.Engine
	token   string
	version string
	ctx     context.Context
	cancel  context.CancelFunc

	searchMu sync.Mutex
	searcher *search.Searcher

	jobMu sync.Mutex
	job   *job

	closeOnce sync.Once
}

// New creates an API server. A non-empty token requires
// Authorization: Bearer <token> on every endpoint except /v1/health.
func New(eng *core.Engine, opts Options) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	version := opts.Version
	if version == "" {
		version = "0.1.0-dev"
	}
	return &Server{eng: eng, token: opts.Token, version: version, ctx: ctx, cancel: cancel}
}

// Close cancels running jobs and releases the warm searcher/server.
func (s *Server) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.cancel()
		s.searchMu.Lock()
		if s.searcher != nil {
			err = s.searcher.Close()
			s.searcher = nil
		}
		s.searchMu.Unlock()
	})
	return err
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.handleHealth)
	mux.HandleFunc("GET /v1/status", s.auth(s.handleStatus))
	mux.HandleFunc("POST /v1/search", s.auth(s.handleSearch))
	mux.HandleFunc("GET /v1/preview", s.auth(s.handlePreview))
	mux.HandleFunc("GET /v1/folders", s.auth(s.handleFolders))
	mux.HandleFunc("GET /v1/types", s.auth(s.handleTypes))
	mux.HandleFunc("POST /v1/index", s.auth(s.handleIndex))
	mux.HandleFunc("GET /v1/jobs/{id}", s.auth(s.handleJob))
	mux.HandleFunc("GET /v1/jobs/{id}/events", s.auth(s.handleJobEvents))
	mux.HandleFunc("POST /v1/jobs/{id}/cancel", s.auth(s.handleJobCancel))
	return s.cors(mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"schema":  Schema,
		"version": s.version,
		"capabilities": []string{
			"search", "preview", "status", "folders", "types", "index_jobs",
		},
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.Status(r.Context()))
}

type searchRequest struct {
	Query         string   `json:"query"`
	Limit         int      `json:"limit"`
	Kinds         []string `json:"kinds"`
	Exts          []string `json:"exts"`
	After         string   `json:"after"`
	Before        string   `json:"before"`
	NoLexical     bool     `json:"no_lexical"`
	Debug         bool     `json:"debug"`
	MinConfidence float64  `json:"min_confidence"`
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	var req searchRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "query is required")
		return
	}
	opts := search.Options{Limit: req.Limit, NoLexical: req.NoLexical, Debug: req.Debug, MinConfidence: req.MinConfidence}
	if req.After != "" {
		t, err := parseDate(req.After)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "after: "+err.Error())
			return
		}
		opts.After = &t
	}
	if req.Before != "" {
		t, err := parseDate(req.Before)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "before: "+err.Error())
			return
		}
		opts.Before = &t
	}
	for _, k := range req.Kinds {
		kind, err := parseKind(k)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		opts.Kinds = append(opts.Kinds, kind)
	}
	for _, e := range req.Exts {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		opts.Exts = append(opts.Exts, strings.ToLower(e))
	}

	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	if s.searcher == nil {
		searcher, err := s.eng.OpenSearch()
		if err != nil {
			writeError(w, http.StatusConflict, "not_indexed", err.Error())
			return
		}
		s.searcher = searcher
	}
	resp, err := s.searcher.Search(r.Context(), req.Query, opts)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "search_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "path is required")
		return
	}
	path = filepath.Clean(config.ExpandPath(path))
	limit, _ := strconv.Atoi(r.URL.Query().Get("chunks"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	db, err := store.Open(s.eng.Config().DBPath())
	if err != nil {
		writeError(w, http.StatusConflict, "not_indexed", err.Error())
		return
	}
	defer db.Close()
	f, err := db.FileByPath(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "preview_failed", err.Error())
		return
	}
	if f == nil {
		writeError(w, http.StatusNotFound, "not_found", "file is not in the index")
		return
	}
	chunks, err := db.ChunksForFile(f.ID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "preview_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, previewResponse{
		File:   fileViewFromStore(f),
		Chunks: chunkViews(chunks),
	})
}

type folderEntry struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	IsDir  bool   `json:"is_dir"`
	Hidden bool   `json:"hidden"`
}

func (s *Server) handleFolders(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		path = "~"
	}
	path = filepath.Clean(config.ExpandPath(path))
	st, err := os.Stat(path)
	if err != nil || !st.IsDir() {
		writeError(w, http.StatusBadRequest, "invalid_path", "not a directory: "+path)
		return
	}
	includeHidden := r.URL.Query().Get("hidden") == "1"
	entries, err := os.ReadDir(path)
	if err != nil {
		writeError(w, http.StatusForbidden, "unreadable_path", err.Error())
		return
	}
	out := make([]folderEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		hidden := strings.HasPrefix(name, ".")
		if hidden && !includeHidden {
			continue
		}
		if !e.IsDir() {
			continue
		}
		out = append(out, folderEntry{
			Name: name, Path: filepath.Join(path, name), IsDir: true, Hidden: hidden,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if len(out) > 2000 {
		out = out[:2000]
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "entries": out})
}

func (s *Server) handleTypes(w http.ResponseWriter, r *http.Request) {
	db, err := store.Open(s.eng.Config().DBPath())
	if err != nil {
		writeError(w, http.StatusConflict, "not_indexed", err.Error())
		return
	}
	defer db.Close()
	stats, err := db.Stats(s.eng.Config().VectorPath())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "types_failed", err.Error())
		return
	}
	exts, err := db.ExtCounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "types_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"kinds": stats.Kinds, "extensions": exts})
}

type indexRequest struct {
	Full   bool     `json:"full"`
	Force  bool     `json:"force"`
	Source string   `json:"source"`
	Roots  []string `json:"roots"`
	Exts   []string `json:"exts"`
	Paths  []string `json:"paths"`
	Limit  int      `json:"limit"`
	DryRun bool     `json:"dry_run"`
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	var req indexRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if req.Source != "" {
		switch req.Source {
		case "auto", "dsearch", "walk":
		default:
			writeError(w, http.StatusBadRequest, "invalid_request", "source must be auto, dsearch or walk")
			return
		}
	}

	s.jobMu.Lock()
	if s.job != nil && s.job.running() {
		s.jobMu.Unlock()
		writeError(w, http.StatusConflict, "busy", "an index job is already running")
		return
	}
	j := newJob()
	s.job = j
	s.jobMu.Unlock()

	ctx, cancel := context.WithCancel(s.ctx)
	j.setCancel(cancel)
	opts := index.Options{
		Full: req.Full, Force: req.Force, Source: req.Source, Roots: req.Roots,
		Exts: req.Exts, Paths: req.Paths, Limit: req.Limit, DryRun: req.DryRun,
		Progress: j.update,
	}
	go s.runJob(ctx, j, opts)
	w.Header().Set("Location", "/v1/jobs/"+j.id)
	writeJSON(w, http.StatusAccepted, j.view())
}

func (s *Server) runJob(ctx context.Context, j *job, opts index.Options) {
	stats, err := s.eng.Index(ctx, opts, io.Discard)
	j.finish(stats, err)
	if !opts.DryRun {
		s.invalidateSearcher()
	}
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	j, ok := s.lookupJob(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, j.view())
}

func (s *Server) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	j, ok := s.lookupJob(w, r)
	if !ok {
		return
	}
	j.cancelJob()
	writeJSON(w, http.StatusOK, j.view())
}

func (s *Server) handleJobEvents(w http.ResponseWriter, r *http.Request) {
	j, ok := s.lookupJob(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "stream_unsupported", "streaming is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	var last []byte
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	send := func() bool {
		v := j.view()
		b, _ := json.Marshal(v)
		active := v.Status == "running" || v.Status == "canceling"
		if string(b) == string(last) {
			return active
		}
		last = b
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
		return active
	}
	if !send() {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			if !send() {
				return
			}
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) lookupJob(w http.ResponseWriter, r *http.Request) (*job, bool) {
	id := r.PathValue("id")
	s.jobMu.Lock()
	j := s.job
	s.jobMu.Unlock()
	if j == nil || j.id != id {
		writeError(w, http.StatusNotFound, "not_found", "job not found")
		return nil, false
	}
	return j, true
}

func (s *Server) invalidateSearcher() {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	if s.searcher != nil {
		_ = s.searcher.Close()
		s.searcher = nil
	}
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.token == "" || r.Method == http.MethodOptions {
			next(w, r)
			return
		}
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid API token")
			return
		}
		next(w, r)
	}
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func parseDate(s string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, fmt.Errorf("expected YYYY-MM-DD")
	}
	return t, nil
}

func parseKind(s string) (store.Kind, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pdf":
		return store.KindPDF, nil
	case "image", "photo", "picture":
		return store.KindImage, nil
	case "audio":
		return store.KindAudio, nil
	case "video":
		return store.KindVideo, nil
	case "doc", "document":
		return store.KindDoc, nil
	case "sheet", "spreadsheet":
		return store.KindSheet, nil
	case "slide", "presentation":
		return store.KindSlide, nil
	case "code":
		return store.KindCode, nil
	case "text":
		return store.KindText, nil
	default:
		return "", fmt.Errorf("unknown kind %q", s)
	}
}

// TokenPath is the default loopback API token file.
func TokenPath(cfg *config.Config) string { return filepath.Join(cfg.RunDir(), "api-token") }

// LoadOrCreateToken reads the API token, creating a random one if missing.
func LoadOrCreateToken(cfg *config.Config) (string, error) {
	path := TokenPath(cfg)
	if b, err := os.ReadFile(path); err == nil {
		s := strings.TrimSpace(string(b))
		if s != "" {
			return s, nil
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw[:])
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", err
	}
	return token, nil
}
