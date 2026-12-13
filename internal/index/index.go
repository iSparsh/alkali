// Package index runs the ingestion pipeline: discover, extract, embed, store.
package index

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cespare/xxhash/v2"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/corpus"
	"github.com/sparsh/alkali/internal/embed"
	"github.com/sparsh/alkali/internal/extract"
	"github.com/sparsh/alkali/internal/sensitive"
	"github.com/sparsh/alkali/internal/store"
	"github.com/sparsh/alkali/internal/vecstore"
)

// ProgressInfo is a throttled snapshot of an indexing run.
type ProgressInfo struct {
	Done, Total              int
	Indexed, Skipped, Failed int
	Chunks                   int64
	VectorBytes              int64
	Rate                     float64
	ETA                      time.Duration
	Path                     string
}

// Options controls one indexing run.
type Options struct {
	Source string
	Full   bool // wipe the index and start over
	Force  bool // re-embed unchanged files
	Limit  int
	Roots  []string
	Exts   []string // hard extension filter, e.g. .pdf
	Paths  []string // only these absolute paths (substring match)
	DryRun bool
	// KeepServer leaves a server started for this run running. Watch uses it
	// so a long-running watcher does not reload the model every tick.
	KeepServer bool
	// Candidates is an optional external candidate source, such as dsearch's
	// metastore. Nil means filesystem walk only.
	Candidates corpus.PathLister
	// Progress receives throttled ingestion snapshots. It may be nil.
	Progress func(ProgressInfo)
}

// Stats summarizes an indexing run.
type Stats struct {
	Seen         int            `json:"seen"`
	Indexed      int            `json:"indexed"`
	Skipped      int            `json:"skipped"`
	Deleted      int            `json:"deleted"`
	Pruned       int            `json:"pruned"`
	Failed       int            `json:"failed"`
	Chunks       int64          `json:"chunks"`
	SkippedParts int64          `json:"skipped_parts"`
	Reused       int64          `json:"reused_chunks"`
	VectorBytes  int64          `json:"vector_bytes"`
	Duration     time.Duration  `json:"duration"`
	Kinds        map[string]int `json:"kinds"`
}

type indexer struct {
	cfg        *config.Config
	db         *store.DB
	client     *embed.Client
	writer     *vecstore.Writer
	out        io.Writer
	stats      *Stats
	statsMu    sync.Mutex
	dbMu       sync.Mutex
	outMu      sync.Mutex
	start      time.Time
	lastLine   time.Time
	onProgress func(ProgressInfo)
}

// Run indexes the configured corpus. It is resumable: files whose mtime and
// size are unchanged are skipped unless Force/Full is set.
func Run(ctx context.Context, cfg *config.Config, opts Options, out io.Writer) (*Stats, error) {
	start := time.Now()
	if len(opts.Roots) > 0 {
		cfg.Index.Roots = opts.Roots
	}
	files, err := corpus.Discover(ctx, cfg, opts.Source, opts.Candidates)
	if err != nil {
		return nil, err
	}
	if len(opts.Exts) > 0 {
		want := map[string]bool{}
		for _, e := range opts.Exts {
			if e != "" && e[0] != '.' {
				e = "." + e
			}
			want[strings.ToLower(e)] = true
		}
		filtered := files[:0]
		for _, f := range files {
			if want[strings.ToLower(f.Ext)] {
				filtered = append(filtered, f)
			}
		}
		files = filtered
	}
	if len(opts.Paths) > 0 {
		filtered := files[:0]
		for _, f := range files {
			for _, want := range opts.Paths {
				if f.Path == want || strings.Contains(f.Path, want) {
					filtered = append(filtered, f)
					break
				}
			}
		}
		files = filtered
	}
	stats := &Stats{Seen: len(files), Kinds: map[string]int{}}
	for _, f := range files {
		stats.Kinds[string(f.Kind)]++
	}
	if opts.DryRun {
		stats.Duration = time.Since(start)
		return stats, nil
	}
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	db, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, err
	}
	defer db.Close()

	if opts.Full {
		if err := db.Reset(); err != nil {
			return nil, err
		}
		if err := os.Remove(cfg.VectorPath()); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		_ = db.SetMeta("dim", fmt.Sprintf("%d", cfg.Model.Dim))
		_ = db.SetMeta("model", modelID(cfg))
	} else if err := checkModelMeta(db, cfg); err != nil {
		return nil, err
	}

	states, err := db.FileStates()
	if err != nil {
		return nil, err
	}
	if !cfg.Index.IndexCode {
		if n, err := db.DeleteKind(store.KindCode); err != nil {
			return nil, err
		} else if n > 0 {
			stats.Pruned += int(n)
			states, err = db.FileStates()
			if err != nil {
				return nil, err
			}
		}
	}
	if !cfg.Index.IndexCode {
		if n, err := db.DeleteKind(store.KindCode); err != nil {
			return nil, err
		} else if n > 0 {
			stats.Pruned += int(n)
			// Refresh the state map so pruned paths are not reconsidered.
			states, err = db.FileStates()
			if err != nil {
				return nil, err
			}
		}
	}
	discovered := make(map[string]struct{}, len(files))
	for _, f := range files {
		discovered[f.Path] = struct{}{}
	}

	// Remove rows whose file no longer exists. Paths that exist but were not
	// discovered (e.g. a stale dsearch list) are left alone.
	for path, st := range states {
		if cfg.Index.SkipSensitive && sensitive.IsPath(path) {
			if err := db.DeleteFile(path); err != nil {
				return nil, err
			}
			stats.Pruned++
			continue
		}
		if cfg.Index.SkipLocked && sensitive.IsLocked(path) {
			if err := db.DeleteFile(path); err != nil {
				return nil, err
			}
			stats.Pruned++
			continue
		}
		if cfg.Index.SkipSensitive && (st.Kind == store.KindText || st.Kind == store.KindCode || st.Kind == store.KindOther) &&
			sensitive.FileContentSensitive(path) {
			if err := db.DeleteFile(path); err != nil {
				return nil, err
			}
			stats.Pruned++
			continue
		}
		if st.Kind == store.KindCode && cfg.Index.MaxCodeBytes > 0 && st.Size > cfg.Index.MaxCodeBytes {
			if err := db.DeleteFile(path); err != nil {
				return nil, err
			}
			stats.Pruned++
			continue
		}
		if _, ok := discovered[path]; ok {
			continue
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if err := db.DeleteFile(path); err != nil {
				return nil, err
			}
			stats.Deleted++
		}
	}

	work := make([]extract.Source, 0, len(files))
	for _, f := range files {
		st, ok := states[f.Path]
		if !ok || opts.Full || opts.Force || (st.Status != "ok" && st.Status != "skipped") || st.MtimeNS != f.MtimeNS || st.Size != f.Size {
			work = append(work, f)
		} else {
			stats.Skipped++
		}
	}
	if opts.Limit > 0 && len(work) > opts.Limit {
		work = work[:opts.Limit]
	}

	if len(work) == 0 {
		stats.Duration = time.Since(start)
		if out != nil {
			fmt.Fprintf(out, "Nothing to do: %d files unchanged, %d deleted.\n", stats.Skipped, stats.Deleted)
		}
		return stats, nil
	}

	server := embed.NewServer(cfg)
	if out != nil {
		fmt.Fprintf(out, "Embedding server: %s\n", cfg.EmbeddingURL())
	}
	startedServer, err := server.EnsureTracked(ctx)
	if err != nil {
		return nil, err
	}
	if startedServer && cfg.Model.AutoStop && !opts.KeepServer {
		defer func() {
			if err := server.Stop(); err != nil && out != nil {
				fmt.Fprintf(out, "warning: could not stop embedding server: %v\n", err)
			}
		}()
	}
	client := embed.NewClientWithConcurrency(cfg.EmbeddingURL(), cfg.Model.Dim, embed.ResolveParallel(cfg))
	writer, err := vecstore.OpenWriter(cfg.VectorPath(), cfg.Model.Dim)
	if err != nil {
		return nil, fmt.Errorf("%w (try --full to rebuild the vector file)", err)
	}
	defer writer.Close()

	ix := &indexer{cfg: cfg, db: db, client: client, writer: writer, out: out, stats: stats, start: time.Now(), onProgress: opts.Progress}
	if out != nil {
		fmt.Fprintf(out, "Indexing %d of %d files (%d unchanged, %d deleted, %d kinds).\n",
			len(work), len(files), stats.Skipped, stats.Deleted, len(stats.Kinds))
	}
	workers := cfg.Index.Workers
	if workers <= 0 {
		workers = 4
	}
	if workers > len(work) {
		workers = len(work)
	}
	if workers < 1 {
		workers = 1
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	var doneMu sync.Mutex
	done := 0
	for _, f := range work {
		if err := ctx.Err(); err != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(f extract.Source) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := ix.process(ctx, f); err != nil {
				ix.statsMu.Lock()
				stats.Failed++
				ix.statsMu.Unlock()
				if out != nil {
					ix.outMu.Lock()
					fmt.Fprintf(out, "\n  ! %s: %v\n", f.Path, err)
					ix.outMu.Unlock()
				}
			}
			doneMu.Lock()
			done++
			n := done
			doneMu.Unlock()
			ix.progress(n, len(work), f)
		}(f)
	}
	wg.Wait()
	if err := writer.Sync(); err != nil {
		return stats, err
	}
	if fi, err := os.Stat(cfg.VectorPath()); err == nil {
		stats.VectorBytes = fi.Size()
	}
	if st, err := db.Stats(cfg.VectorPath()); err == nil && stats.VectorBytes > 0 && st.Chunks > 0 {
		aligned := int64(((cfg.Model.Dim*4 + 63) / 64) * 64)
		live := st.Chunks*aligned + 64
		if live > 0 && stats.VectorBytes > live*3/2 {
			pct := 100 * (1 - float64(live)/float64(stats.VectorBytes))
			if out != nil {
				fmt.Fprintf(out, "Note: vectors.bin is %.0f%% orphaned (%.1f MiB live of %.1f MiB); run 'alkali index --full' to compact.\n",
					pct, float64(live)/(1<<20), float64(stats.VectorBytes)/(1<<20))
			}
		}
	}
	_ = db.SetMeta("last_index", time.Now().Format(time.RFC3339))
	_ = db.SetMeta("model", modelID(cfg))
	_ = db.SetMeta("dim", fmt.Sprintf("%d", cfg.Model.Dim))
	_ = db.SetMeta("schema", fmt.Sprintf("%d", config.SchemaVersion))
	stats.Duration = time.Since(start)
	if out != nil {
		fmt.Fprintf(out, "\nDone: %d indexed, %d skipped, %d failed, %d deleted, %d pruned, %d chunks (%d reused), %s vectors in %s (%.1f files/s).\n",
			stats.Indexed, stats.Skipped, stats.Failed, stats.Deleted, stats.Pruned, stats.Chunks, stats.Reused,
			humanBytes(stats.VectorBytes), stats.Duration.Round(time.Millisecond),
			float64(stats.Indexed)/max(stats.Duration.Seconds(), 0.001))
	}
	return stats, nil
}

type preparedChunk struct {
	part extract.Part
	vec  []float32
	key  string
}

func (ix *indexer) process(ctx context.Context, src extract.Source) error {
	plan := extract.PlanFor(src, ix.cfg)
	budget := plan.MaxChunks
	if b := ix.cfg.Index.MaxChunksPerFile; b > 0 && (budget <= 0 || b < budget) {
		budget = b
	}
	if budget <= 0 {
		budget = 1
	}
	started := time.Now()
	file := &store.File{
		Path: src.Path, Size: src.Size, MtimeNS: src.MtimeNS, Ext: src.Ext,
		Kind: src.Kind, Title: src.Title, IndexedAt: time.Now().Unix(),
		ChunkCount: 0, Status: "indexing", Plan: string(plan.Mode), Reason: plan.Reason,
	}

	var prepared []preparedChunk
	type pendingPart struct {
		part extract.Part
		key  string
	}
	var pending []pendingPart
	partFailures := 0
	var embedNanos int64

	flushText := func() error {
		if len(pending) == 0 {
			return nil
		}
		inputs := make([]string, len(pending))
		for i, p := range pending {
			inputs[i] = embed.DocumentText(src.Title, p.part.Text)
		}
		t0 := time.Now()
		vecs, err := ix.client.EmbedTexts(ctx, inputs)
		embedNanos += time.Since(t0).Nanoseconds()
		if err != nil {
			for _, p := range pending {
				t0 = time.Now()
				v, e := ix.client.EmbedText(ctx, embed.DocumentText(src.Title, p.part.Text))
				embedNanos += time.Since(t0).Nanoseconds()
				if e != nil {
					partFailures++
					continue
				}
				prepared = append(prepared, preparedChunk{part: p.part, vec: v, key: p.key})
			}
			pending = nil
			return nil
		}
		for i, p := range pending {
			prepared = append(prepared, preparedChunk{part: p.part, vec: vecs[i], key: p.key})
		}
		pending = nil
		return nil
	}

	sink := func(part extract.Part) error {
		if len(prepared)+len(pending) >= budget {
			return extract.ErrStop
		}
		switch part.Modality {
		case extract.ModalityText:
			if strings.TrimSpace(part.Text) == "" {
				return nil
			}
			pending = append(pending, pendingPart{part: part, key: partHash(part)})
			if len(pending) >= 16 {
				return flushText()
			}
			return nil
		case extract.ModalityImage, extract.ModalityFrame:
			if err := flushText(); err != nil {
				return err
			}
			t0 := time.Now()
			vec, err := ix.client.EmbedImage(ctx, part.Image, part.ImageMIME)
			embedNanos += time.Since(t0).Nanoseconds()
			if err != nil {
				partFailures++
				return nil
			}
			prepared = append(prepared, preparedChunk{part: part, vec: vec, key: partHash(part)})
			return nil
		case extract.ModalityAudio:
			if err := flushText(); err != nil {
				return err
			}
			t0 := time.Now()
			vec, err := ix.client.EmbedAudio(ctx, part.Audio)
			embedNanos += time.Since(t0).Nanoseconds()
			if err != nil {
				partFailures++
				return nil
			}
			prepared = append(prepared, preparedChunk{part: part, vec: vec, key: partHash(part)})
			return nil
		}
		return nil
	}

	extractErr := extract.ExtractWithPlan(ctx, src, plan, ix.cfg, sink)
	if err := flushText(); err != nil {
		ix.fail(src, err)
		return err
	}
	if errors.Is(extractErr, extract.ErrSkip) {
		return ix.commitSkipped(src, plan, file)
	}
	if extractErr != nil && !errors.Is(extractErr, extract.ErrStop) && len(prepared) == 0 {
		fallback := extract.Part{Modality: extract.ModalityText, Text: src.Rel}
		if v, e := ix.client.EmbedText(ctx, embed.DocumentText(src.Title, src.Rel)); e == nil {
			prepared = append(prepared, preparedChunk{part: fallback, vec: v, key: partHash(fallback)})
			file.Reason = plan.Reason + "; name-only fallback"
			extractErr = nil
		}
	}
	if extractErr != nil && !errors.Is(extractErr, extract.ErrStop) && len(prepared) == 0 {
		ix.fail(src, extractErr)
		return extractErr
	}
	if len(prepared) == 0 {
		err := fmt.Errorf("no content could be embedded")
		ix.fail(src, err)
		return err
	}

	file.ChunkCount = len(prepared)
	file.Status = "ok"
	file.IndexedAt = time.Now().Unix()
	file.Error = ""
	file.EmbedMS = embedNanos / int64(time.Millisecond)
	file.ExtractMS = time.Since(started).Milliseconds() - file.EmbedMS
	if file.ExtractMS < 0 {
		file.ExtractMS = 0
	}
	if errors.Is(extractErr, extract.ErrStop) {
		file.Reason = plan.Reason + " (chunk budget reached)"
	}
	if err := ix.commit(file, prepared); err != nil {
		ix.fail(src, err)
		return err
	}
	ix.addStats(1, len(prepared), 0, partFailures, file.Reused)
	return nil
}

// commit is the only database/vector writer. SQLite WAL still has one writer;
// extraction and embedding run concurrently in workers, commits are serialized.
func (ix *indexer) commit(file *store.File, prepared []preparedChunk) error {
	ix.dbMu.Lock()
	defer ix.dbMu.Unlock()
	db := ix.db
	if err := db.Begin(); err != nil {
		return err
	}
	rollback := func() { _ = db.Rollback() }
	id, err := db.UpsertFile(file)
	if err != nil {
		rollback()
		return err
	}
	if err := db.DeleteFileChunks(id); err != nil {
		rollback()
		return err
	}
	ordinal, inserted, cached := 0, 0, 0
	for _, p := range prepared {
		if p.part.ExifTimeNS > 0 {
			file.ExifTimeNS = p.part.ExifTimeNS
		}
		text := ""
		if p.part.Modality == extract.ModalityText {
			text = p.part.Text
		}
		if p.key != "" {
			if off, _, ok, err := db.LookupChunkHash(p.key); err == nil && ok {
				if _, err := db.InsertChunk(&store.Chunk{
					FileID: id, Modality: string(p.part.Modality), Ordinal: ordinal,
					Page: p.part.Page, StartMS: p.part.StartMS, EndMS: p.part.EndMS,
					Text: text, VecOff: off,
				}); err != nil {
					rollback()
					return err
				}
				ordinal++
				inserted++
				cached++
				continue
			}
		}
		off, err := ix.writer.Append(p.vec)
		if err != nil {
			rollback()
			return err
		}
		chunkID, err := db.InsertChunk(&store.Chunk{
			FileID: id, Modality: string(p.part.Modality), Ordinal: ordinal,
			Page: p.part.Page, StartMS: p.part.StartMS, EndMS: p.part.EndMS,
			Text: text, VecOff: off,
		})
		if err != nil {
			rollback()
			return err
		}
		if p.key != "" {
			_ = db.PutChunkHash(p.key, off, chunkID)
		}
		ordinal++
		inserted++
	}
	file.ChunkCount = inserted
	file.Reused = cached
	if _, err := db.UpsertFile(file); err != nil {
		rollback()
		return err
	}
	if err := db.Commit(); err != nil {
		return err
	}
	return nil
}

func (ix *indexer) commitSkipped(src extract.Source, plan extract.Plan, file *store.File) error {
	ix.dbMu.Lock()
	defer ix.dbMu.Unlock()
	db := ix.db
	if err := db.Begin(); err != nil {
		return err
	}
	id, err := db.UpsertFile(file)
	if err != nil {
		_ = db.Rollback()
		return err
	}
	if err := db.DeleteFileChunks(id); err != nil {
		_ = db.Rollback()
		return err
	}
	file.Status = "skipped"
	file.Reason = "skipped by policy (encrypted/locked/sensitive)"
	file.ChunkCount = 0
	file.IndexedAt = time.Now().Unix()
	if _, err := db.UpsertFile(file); err != nil {
		_ = db.Rollback()
		return err
	}
	if err := db.Commit(); err != nil {
		return err
	}
	ix.addStats(0, 0, 1, 0, 0)
	return nil
}

func (ix *indexer) fail(src extract.Source, err error) {
	ix.dbMu.Lock()
	defer ix.dbMu.Unlock()
	_ = ix.db.MarkError(src.Path, src.Size, src.MtimeNS, src.Ext, src.Kind, src.Title, err.Error())
}

func (ix *indexer) addStats(indexed, chunks, skipped, failures, reused int) {
	ix.statsMu.Lock()
	defer ix.statsMu.Unlock()
	ix.stats.Indexed += indexed
	ix.stats.Chunks += int64(chunks)
	ix.stats.Skipped += skipped
	ix.stats.SkippedParts += int64(failures)
	ix.stats.Reused += int64(reused)
}

func partHash(p extract.Part) string {
	switch p.Modality {
	case extract.ModalityText:
		norm := strings.ToLower(strings.Join(strings.Fields(p.Text), " "))
		return fmt.Sprintf("t:%016x", xxhash.Sum64String(norm))
	case extract.ModalityImage, extract.ModalityFrame:
		return fmt.Sprintf("i:%016x", xxhash.Sum64(p.Image))
	case extract.ModalityAudio:
		return fmt.Sprintf("a:%016x", xxhash.Sum64(p.Audio))
	}
	return ""
}

func (ix *indexer) progress(done, total int, src extract.Source) {
	if ix.onProgress == nil && ix.out == nil {
		return
	}
	now := time.Now()
	ix.statsMu.Lock()
	throttle := 2 * time.Second
	if ix.onProgress != nil {
		throttle = 200 * time.Millisecond
	}
	if now.Sub(ix.lastLine) < throttle && done != total {
		ix.statsMu.Unlock()
		return
	}
	ix.lastLine = now
	elapsed := now.Sub(ix.start).Seconds()
	rate := float64(done) / max(elapsed, 0.001)
	ix.stats.VectorBytes = ix.writer.Offset()
	chunks := ix.stats.Chunks
	vectorBytes := ix.stats.VectorBytes
	indexed, skipped, failed := ix.stats.Indexed, ix.stats.Skipped, ix.stats.Failed
	ix.statsMu.Unlock()
	eta := time.Duration(0)
	if done > 0 && done < total {
		eta = time.Duration(float64(total-done)/rate) * time.Second
	}
	if ix.onProgress != nil {
		// Workers report concurrently, so serialize the callback.
		ix.outMu.Lock()
		ix.onProgress(ProgressInfo{
			Done: done, Total: total, Indexed: indexed, Skipped: skipped, Failed: failed,
			Chunks: chunks, VectorBytes: vectorBytes, Rate: rate, ETA: eta, Path: src.Rel,
		})
		ix.outMu.Unlock()
		return
	}
	prefix := "\r"
	if f, ok := ix.out.(*os.File); ok {
		if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice == 0 {
			prefix = "\n"
		}
	}
	ix.outMu.Lock()
	fmt.Fprintf(ix.out, "%s  [%5d/%d]  %5.1f files/s  %d chunks  %s  %s",
		prefix, done, total, rate, chunks, humanBytes(vectorBytes),
		extract.Truncate(src.Rel, 64))
	if done == total {
		fmt.Fprintln(ix.out)
	}
	ix.outMu.Unlock()
}

func (ix *indexer) started() time.Time { return ix.start }

func checkModelMeta(db *store.DB, cfg *config.Config) error {
	model, err := db.GetMeta("model")
	if err != nil || model == "" {
		return err
	}
	if model != modelID(cfg) {
		return fmt.Errorf("index was built with %s, config uses %s; run --full to rebuild", model, modelID(cfg))
	}
	dim, _ := db.GetMeta("dim")
	if dim != "" && dim != fmt.Sprintf("%d", cfg.Model.Dim) {
		return fmt.Errorf("index vectors are %s-dimensional, config uses %d; run --full to rebuild", dim, cfg.Model.Dim)
	}
	return nil
}

func modelID(cfg *config.Config) string {
	return "embeddinggemma-2:" + filepath.Base(cfg.Model.TextModel)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
