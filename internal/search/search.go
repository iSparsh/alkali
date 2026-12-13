// Package search fuses semantic vectors, dsearch's keyword index, filename
// overlap and metadata into a ranked list of files with a location.
package search

import (
	"container/heap"
	"context"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/embed"
	"github.com/sparsh/alkali/internal/query"
	"github.com/sparsh/alkali/internal/store"
	"github.com/sparsh/alkali/internal/vecstore"
)

// LexicalSearcher is an optional exact-word channel, usually dsearch. The core
// search path works without it.
type LexicalSearcher interface {
	Search(ctx context.Context, query string, limit int, fuzzy bool) ([]string, error)
}

// Options are explicit filters from the CLI/API. Unlike hints parsed from the
// query, these are hard filters.
type Options struct {
	Limit         int
	After         *time.Time
	Before        *time.Time
	Kinds         []store.Kind
	Exts          []string
	NoLexical     bool
	Debug         bool
	MinConfidence float64
}

// Result is one ranked file with the best matching location.
type Result struct {
	Path       string     `json:"path"`
	Title      string     `json:"title"`
	Kind       store.Kind `json:"kind"`
	Ext        string     `json:"ext"`
	Size       int64      `json:"size"`
	Mtime      time.Time  `json:"mtime"`
	Score      float64    `json:"score"`
	Vector     float64    `json:"vector_score"`
	Lexical    int        `json:"lexical_rank,omitempty"`
	Filename   int        `json:"filename_rank,omitempty"`
	Confidence float64    `json:"confidence"`
	Snippet    string     `json:"snippet,omitempty"`
	Page       int        `json:"page,omitempty"`
	StartMS    int64      `json:"start_ms,omitempty"`
	EndMS      int64      `json:"end_ms,omitempty"`
	Modality   string     `json:"modality,omitempty"`
	ChunkID    int64      `json:"chunk_id,omitempty"`
	Reasons    []string   `json:"reasons,omitempty"`
}

// Response is the complete search result.
type Response struct {
	Query    query.Parsed       `json:"query"`
	Results  []Result           `json:"results"`
	TookMS   float64            `json:"took_ms"`
	Timings  map[string]float64 `json:"timings_ms,omitempty"`
	Warnings []string           `json:"warnings,omitempty"`
}

// Searcher holds the in-memory view of the index. Metadata is loaded once;
// text is fetched only for the final results.
type Searcher struct {
	cfg    *config.Config
	db     *store.DB
	reader *vecstore.Reader
	chunks []store.ChunkMeta
	files  map[int64]*store.File
	byPath map[string]int64
	client *embed.Client

	lexical LexicalSearcher

	serverMu      sync.Mutex
	server        *embed.Server
	serverStarted bool
}

// Open loads metadata and maps the vector file with no lexical channel.
func Open(cfg *config.Config) (*Searcher, error) { return OpenWith(cfg, nil) }

// OpenWith loads metadata and maps the vector file, injecting an optional
// lexical channel (dsearch or another adapter).
func OpenWith(cfg *config.Config, lexical LexicalSearcher) (*Searcher, error) {
	db, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, err
	}
	chunks, err := db.LoadChunks()
	if err != nil {
		db.Close()
		return nil, err
	}
	files, err := db.LoadFiles()
	if err != nil {
		db.Close()
		return nil, err
	}
	if len(chunks) == 0 {
		db.Close()
		return nil, fmt.Errorf("index is empty; run 'alkali index' first")
	}
	reader, err := vecstore.OpenReader(cfg.VectorPath(), cfg.Model.Dim)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open vectors: %w (run 'alkali index --full' if the model changed)", err)
	}
	byPath := make(map[string]int64, len(files))
	for id, f := range files {
		byPath[f.Path] = id
	}
	return &Searcher{
		cfg: cfg, db: db, reader: reader, chunks: chunks, files: files, byPath: byPath,
		client:  embed.NewClient(cfg.EmbeddingURL(), cfg.Model.Dim),
		lexical: lexical,
	}, nil
}

// Close releases the database and mapping. It also stops a server that this
// Searcher started, unless model.auto_stop is off.
func (s *Searcher) Close() error {
	err := s.reader.Close()
	if cerr := s.db.Close(); err == nil {
		err = cerr
	}
	s.serverMu.Lock()
	srv := s.server
	stop := srv != nil && s.serverStarted && s.cfg.Model.AutoStop
	s.serverMu.Unlock()
	if stop {
		if serr := srv.Stop(); err == nil {
			err = serr
		}
	}
	return err
}

func (s *Searcher) ensureServer(ctx context.Context) error {
	s.serverMu.Lock()
	defer s.serverMu.Unlock()
	if s.server == nil {
		s.server = embed.NewServer(s.cfg)
	}
	started, err := s.server.EnsureTracked(ctx)
	if err != nil {
		return err
	}
	if started {
		s.serverStarted = true
	}
	return nil
}

// Count returns the number of files and chunks.
func (s *Searcher) Count() (files, chunks int) { return len(s.files), len(s.chunks) }

// Search runs the full hybrid pipeline.
func (s *Searcher) Search(ctx context.Context, raw string, opts Options) (*Response, error) {
	start := time.Now()
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("empty query")
	}
	if opts.Limit <= 0 {
		opts.Limit = s.cfg.Search.FileTopK
	}
	resp := &Response{
		Query:   query.Parse(raw, time.Now()),
		Timings: map[string]float64{},
	}
	p := resp.Query

	// Semantic channel.
	var qvec []float32
	t0 := time.Now()
	if err := s.ensureServer(ctx); err != nil {
		resp.Warnings = append(resp.Warnings, "embedding server unavailable: "+err.Error())
	} else {
		text := embed.QueryText(p.EmbedText())
		if p.Code {
			text = embed.CodeQuery(p.EmbedText())
		}
		v, err := s.client.EmbedText(ctx, text)
		if err != nil {
			resp.Warnings = append(resp.Warnings, "query embedding failed: "+err.Error())
		} else {
			qvec = v
		}
	}
	resp.Timings["embed"] = ms(t0)

	var vectorFiles []fileCand
	if qvec != nil {
		t0 = time.Now()
		chunks := s.vectorChunks(qvec, p, opts)
		vectorFiles = s.aggregate(chunks)
		resp.Timings["vector"] = ms(t0)
	}

	// Keyword channel from dsearch.
	var lexical []string
	if s.cfg.Search.LexicalEnabled && !opts.NoLexical {
		t0 = time.Now()
		var warn string
		lexical, warn = s.lexicalCandidates(ctx, p, opts)
		if warn != "" {
			resp.Warnings = append(resp.Warnings, warn)
		}
		resp.Timings["lexical"] = ms(t0)
	}

	// Filename/title channel.
	t0 = time.Now()
	filename := s.filenameCandidates(p, opts)
	resp.Timings["filename"] = ms(t0)

	t0 = time.Now()
	resp.Results = s.fuse(p, opts, vectorFiles, lexical, filename)
	resp.Timings["fuse"] = ms(t0)
	resp.TookMS = ms(start)
	return resp, nil
}

type chunkHit struct {
	chunk store.ChunkMeta
	score float32
}

type fileCand struct {
	id        int64
	score     float64
	bestScore float64
	best      *chunkHit
	chunks    int
	vecRank   int
	lexRank   int
	nameRank  int
}

type minHeap []chunkHit

func (h minHeap) Len() int           { return len(h) }
func (h minHeap) Less(i, j int) bool { return h[i].score < h[j].score }
func (h minHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *minHeap) Push(x any)        { *h = append(*h, x.(chunkHit)) }
func (h *minHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

func (s *Searcher) vectorChunks(qvec []float32, p query.Parsed, opts Options) []chunkHit {
	k := s.cfg.Search.ChunkTopK
	if k <= 0 {
		k = 200
	}
	if k > len(s.chunks) {
		k = len(s.chunks)
	}
	allowed := func(f *store.File) bool { return s.allowed(f, p, opts) }
	workers := runtime.GOMAXPROCS(0)
	if len(s.chunks) < 5000 {
		workers = 1
	}
	if workers > len(s.chunks) {
		workers = len(s.chunks)
	}
	if workers < 1 {
		return nil
	}
	part := (len(s.chunks) + workers - 1) / workers
	locals := make([]minHeap, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		from := w * part
		to := min(from+part, len(s.chunks))
		if from >= to {
			continue
		}
		wg.Add(1)
		go func(w, from, to int) {
			defer wg.Done()
			h := make(minHeap, 0, k)
			for i := from; i < to; i++ {
				c := &s.chunks[i]
				f := s.files[c.FileID]
				if f == nil || !allowed(f) {
					continue
				}
				if !s.reader.Valid(c.VecOff) {
					continue
				}
				v := s.reader.AtNoErr(c.VecOff)
				score := vecstore.Dot(qvec, v)
				if len(h) < k {
					heap.Push(&h, chunkHit{chunk: *c, score: score})
				} else if score > h[0].score {
					h[0] = chunkHit{chunk: *c, score: score}
					heap.Fix(&h, 0)
				}
			}
			locals[w] = h
		}(w, from, to)
	}
	wg.Wait()
	all := make(minHeap, 0, k*workers)
	for _, h := range locals {
		all = append(all, h...)
	}
	heap.Init(&all)
	for len(all) > k {
		heap.Pop(&all)
	}
	out := append([]chunkHit(nil), all...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].score == out[j].score {
			return out[i].chunk.ID < out[j].chunk.ID
		}
		return out[i].score > out[j].score
	})
	// Cap chunks per file so one long document cannot fill the candidate pool.
	perFile := map[int64]int{}
	diverse := out[:0]
	for _, h := range out {
		if perFile[h.chunk.FileID] >= 4 {
			continue
		}
		perFile[h.chunk.FileID]++
		diverse = append(diverse, h)
	}
	return diverse
}

func (s *Searcher) aggregate(hits []chunkHit) []fileCand {
	type acc struct {
		cand fileCand
		n    int
	}
	m := map[int64]*acc{}
	for _, h := range hits {
		a := m[h.chunk.FileID]
		if a == nil {
			a = &acc{cand: fileCand{id: h.chunk.FileID}}
			m[h.chunk.FileID] = a
		}
		hc := h
		if a.cand.best == nil || h.score > a.cand.best.score {
			a.cand.best = &hc
			a.cand.bestScore = float64(h.score)
		}
		switch a.n {
		case 0:
			a.cand.score += float64(h.score)
		case 1:
			a.cand.score += float64(h.score) * 0.35
		case 2:
			a.cand.score += float64(h.score) * 0.15
		}
		a.n++
		a.cand.chunks++
	}
	out := make([]fileCand, 0, len(m))
	for _, a := range m {
		out = append(out, a.cand)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score == out[j].score {
			return out[i].id < out[j].id
		}
		return out[i].score > out[j].score
	})
	if len(out) > s.cfg.Search.MaxCandidates {
		out = out[:s.cfg.Search.MaxCandidates]
	}
	for i := range out {
		out[i].vecRank = i + 1
	}
	return out
}

func (s *Searcher) lexicalCandidates(ctx context.Context, p query.Parsed, opts Options) ([]string, string) {
	q := strings.TrimSpace(p.LexicalText())
	if q == "" || s.lexical == nil {
		return nil, ""
	}
	paths, err := s.lexical.Search(ctx, q, 150, false)
	if err != nil {
		return nil, "keyword search unavailable: " + err.Error()
	}
	if len(paths) == 0 {
		// Typos are common; one fuzzy retry is cheap and local.
		if fuzzy, ferr := s.lexical.Search(ctx, q, 150, true); ferr == nil {
			paths = fuzzy
		}
	}
	out := make([]string, 0, len(paths))
	seen := map[string]bool{}
	for _, path := range paths {
		id, ok := s.byPath[path]
		if !ok || seen[path] {
			continue
		}
		if !s.allowed(s.files[id], p, opts) {
			continue
		}
		seen[path] = true
		out = append(out, path)
	}
	return out, ""
}

func (s *Searcher) filenameCandidates(p query.Parsed, opts Options) []fileCand {
	tokens := nameTokens(p.Semantic + " " + p.Expansion + " " + strings.Join(p.Phrases, " "))
	if len(tokens) == 0 {
		return nil
	}
	phrase := strings.ToLower(strings.TrimSpace(p.Semantic + " " + p.Expansion))
	type hit struct {
		id    int64
		score float64
	}
	var hits []hit
	for id, f := range s.files {
		if !s.allowed(f, p, opts) {
			continue
		}
		hay := strings.ToLower(f.Path + " " + f.Title)
		var score float64
		for _, tok := range tokens {
			if strings.Contains(hay, tok) {
				score += 1
				if strings.Contains(strings.ToLower(f.Title), tok) {
					score += 0.4
				}
			}
		}
		if phrase != "" && strings.Contains(hay, phrase) {
			score += 4
		}
		if score > 0 {
			hits = append(hits, hit{id: id, score: score})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score == hits[j].score {
			return hits[i].id < hits[j].id
		}
		return hits[i].score > hits[j].score
	})
	if len(hits) > s.cfg.Search.MaxCandidates {
		hits = hits[:s.cfg.Search.MaxCandidates]
	}
	out := make([]fileCand, len(hits))
	for i, h := range hits {
		out[i] = fileCand{id: h.id, score: h.score, nameRank: i + 1}
	}
	return out
}

func (s *Searcher) fuse(p query.Parsed, opts Options, vector []fileCand, lexical []string, filename []fileCand) []Result {
	k := float64(s.cfg.Search.RRFK)
	if k <= 0 {
		k = 60
	}
	type fused struct {
		id                         int64
		score                      float64
		vec                        float64
		confidence                 float64
		vecRank, lexRank, nameRank int
		reasons                    []string
	}
	m := map[int64]*fused{}
	get := func(id int64) *fused {
		f := m[id]
		if f == nil {
			f = &fused{id: id}
			m[id] = f
		}
		return f
	}
	for _, c := range vector {
		f := get(c.id)
		f.vec = c.bestScore
		f.vecRank = c.vecRank
		f.score += s.cfg.Search.VectorWeight / (k + float64(c.vecRank))
		if c.best != nil {
			f.reasons = append(f.reasons, "semantic")
		}
	}
	for i, path := range lexical {
		id, ok := s.byPath[path]
		if !ok {
			continue
		}
		f := get(id)
		f.lexRank = i + 1
		f.score += s.cfg.Search.LexicalWeight / (k + float64(i+1))
		f.reasons = append(f.reasons, "keyword")
	}
	for _, c := range filename {
		f := get(c.id)
		f.nameRank = c.nameRank
		f.score += s.cfg.Search.FilenameWeight / (k + float64(c.nameRank))
		f.reasons = append(f.reasons, "filename")
	}

	// Metadata boosts.
	for id, f := range m {
		file := s.files[id]
		if file == nil {
			delete(m, id)
			continue
		}
		if p.Time != nil {
			mt := fileTime(file)
			switch {
			case p.Time.Contains(mt):
				f.score *= s.cfg.Search.TimeBoost
				f.reasons = append(f.reasons, "time: "+p.Time.Label)
			case p.Expansion != "" && strings.Contains(strings.ToLower(file.Path+" "+file.Title), strings.ToLower(p.Expansion)):
				f.score *= 1.05
				f.reasons = append(f.reasons, "time in name")
			case math.Abs(mt.Sub(p.Time.Start).Hours()) < 24*400:
				f.score *= 1.02
			}
		}
		if s.typeMatch(file, p) {
			f.score *= s.cfg.Search.TypeBoost
			f.reasons = append(f.reasons, "type: "+string(file.Kind))
		}
	}

	minConfidence := s.cfg.Search.MinConfidence
	if opts.MinConfidence > 0 {
		minConfidence = opts.MinConfidence
	}
	list := make([]*fused, 0, len(m))
	for _, f := range m {
		if f.vecRank == 0 && (f.lexRank > 0 || f.nameRank > 0) {
			// Exact-word/name matches are useful even without a semantic hit.
			f.confidence = 0.55
		} else {
			f.confidence = 0.65 * clamp01(f.vec)
			if f.lexRank > 0 {
				f.confidence += 0.25
			}
			if f.nameRank > 0 {
				f.confidence += 0.10
			}
			f.confidence = clamp01(f.confidence)
		}
		if minConfidence > 0 && f.confidence < minConfidence {
			continue
		}
		list = append(list, f)
	}
	sort.Slice(list, func(i, j int) bool {
		if math.Abs(list[i].confidence-list[j].confidence) > 1e-9 {
			return list[i].confidence > list[j].confidence
		}
		if math.Abs(list[i].score-list[j].score) > 1e-12 {
			return list[i].score > list[j].score
		}
		return list[i].id < list[j].id
	})
	if opts.Limit > 0 && len(list) > opts.Limit {
		list = list[:opts.Limit]
	}
	out := make([]Result, 0, len(list))
	for _, f := range list {
		file := s.files[f.id]
		r := Result{
			Path: file.Path, Title: file.Title, Kind: file.Kind, Ext: file.Ext,
			Size: file.Size, Mtime: time.Unix(0, file.MtimeNS), Score: f.score,
			Lexical: f.lexRank, Filename: f.nameRank, Vector: f.vec,
			Confidence: f.confidence, Reasons: dedupStrings(f.reasons),
		}
		chunk := s.bestChunk(file, vectorByID(vector, f.id))
		if chunk != nil {
			r.ChunkID = chunk.ID
			r.Page = chunk.Page
			r.StartMS = chunk.StartMS
			r.EndMS = chunk.EndMS
			r.Modality = chunk.Modality
			r.Snippet = snippet(chunk, p)
		}
		out = append(out, r)
	}
	return out
}

func vectorByID(vector []fileCand, id int64) *chunkHit {
	for i := range vector {
		if vector[i].id == id {
			return vector[i].best
		}
	}
	return nil
}

func (s *Searcher) bestChunk(f *store.File, hit *chunkHit) *store.Chunk {
	if hit != nil {
		c, err := s.db.ChunkByID(hit.chunk.ID)
		if err == nil && c != nil {
			return c
		}
	}
	c, err := s.db.FirstChunk(f.ID)
	if err == nil {
		return c
	}
	return nil
}

func fileTime(f *store.File) time.Time {
	if f.ExifTimeNS > 0 {
		return time.Unix(0, f.ExifTimeNS)
	}
	return time.Unix(0, f.MtimeNS)
}

func (s *Searcher) allowed(f *store.File, p query.Parsed, opts Options) bool {
	if f == nil || f.Status != "ok" {
		return false
	}
	if opts.After != nil && fileTime(f).Before(*opts.After) {
		return false
	}
	if opts.Before != nil && !fileTime(f).Before(*opts.Before) {
		return false
	}
	if len(opts.Kinds) > 0 && !containsKind(opts.Kinds, f.Kind) {
		return false
	}
	if len(opts.Exts) > 0 && !containsString(opts.Exts, strings.ToLower(f.Ext)) {
		return false
	}
	if len(p.Exts) > 0 && !containsString(p.Exts, strings.ToLower(f.Ext)) {
		return false
	}
	if p.Code && f.Kind != store.KindCode {
		return false
	}
	return true
}

func (s *Searcher) typeMatch(f *store.File, p query.Parsed) bool {
	if len(p.Kinds) > 0 && containsKind(p.Kinds, f.Kind) {
		return true
	}
	if len(p.Exts) > 0 && containsString(p.Exts, strings.ToLower(f.Ext)) {
		return true
	}
	return false
}

func snippet(c *store.Chunk, p query.Parsed) string {
	switch c.Modality {
	case "image":
		return "[image]"
	case "frame":
		return "[video frame at " + clock(c.StartMS) + "]"
	case "audio":
		return "[audio " + clock(c.StartMS) + "–" + clock(c.EndMS) + "]"
	}
	text := strings.Join(strings.Fields(c.Text), " ")
	if text == "" {
		return ""
	}
	low := strings.ToLower(text)
	// Center the snippet on the first query token that appears.
	best := -1
	for _, tok := range nameTokens(p.Semantic) {
		if i := strings.Index(low, tok); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	if best > 120 {
		start := best - 80
		text = "…" + text[start:]
	}
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300]) + "…"
	}
	return text
}

func clock(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	d = d.Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func nameTokens(s string) []string {
	s = strings.ToLower(s)
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_')
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) < 2 || stopwords[p] {
			continue
		}
		out = append(out, p)
	}
	return out
}

var stopwords = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true, "of": true,
	"to": true, "in": true, "on": true, "for": true, "with": true, "my": true,
	"me": true, "we": true, "our": true, "is": true, "are": true, "was": true,
	"were": true, "it": true, "this": true, "that": true, "from": true,
	"about": true, "by": true, "at": true, "as": true, "be": true, "i": true,
	"last": true, "year": true, "find": true, "file": true, "files": true,
	"where": true, "what": true, "which": true, "please": true, "show": true,
}

func containsKind(hay []store.Kind, k store.Kind) bool {
	for _, x := range hay {
		if x == k {
			return true
		}
	}
	return false
}

func containsString(hay []string, s string) bool {
	for _, x := range hay {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func dedupStrings(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func ms(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
