package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/store"
	"github.com/sparsh/alkali/internal/util"
)

// MaxPartChars caps a single text part. The model's context is 8K tokens;
// 1200 characters is a good retrieval unit and keeps prompts small.
const MaxPartChars = 4000

// ErrStop lets the indexing sink end extraction once a file has hit its chunk
// budget. Callers must treat it as success, not failure.
var ErrStop = errors.New("stop extraction")

// ErrSkip means the file is intentionally excluded at extraction time, e.g.
// an encrypted PDF. Indexing records it as skipped rather than failed.
var ErrSkip = errors.New("skip file")

// Extract reads src and emits parts. Media extraction requires ffmpeg; PDF
// text requires poppler; both failures degrade to filename-only embeddings.
func Extract(ctx context.Context, src Source, cfg *config.Config, sink Sink) error {
	return ExtractWithPlan(ctx, src, PlanFor(src, cfg), cfg, sink)
}

// ExtractWithPlan uses an already-computed representation plan. Indexing
// computes it up front so it can record the decision and enforce the budget.
func ExtractWithPlan(ctx context.Context, src Source, plan Plan, cfg *config.Config, sink Sink) error {
	if src.Size > cfg.Index.MaxFileBytes && src.Kind != store.KindAudio && src.Kind != store.KindVideo {
		return fmt.Errorf("file too large: %d bytes", src.Size)
	}
	if (src.Kind == store.KindAudio || src.Kind == store.KindVideo) &&
		cfg.Index.MaxMediaBytes > 0 && src.Size > cfg.Index.MaxMediaBytes {
		return emitNameOnly(src, sink)
	}
	switch src.Kind {
	case store.KindPDF:
		if ok, err := tryPDFInspector(ctx, src, plan, cfg, sink); ok || err != nil {
			return err
		}
	case store.KindDoc, store.KindSheet, store.KindSlide:
		if ok, err := tryAnyDoc(ctx, src, plan, cfg, sink); ok || err != nil {
			return err
		}
	}
	switch src.Kind {
	case store.KindText, store.KindCode:
		return extractPlain(ctx, src, plan, cfg, sink)
	case store.KindPDF:
		return extractPDF(ctx, src, plan, cfg, sink)
	case store.KindDoc:
		return extractDocument(ctx, src, cfg, sink)
	case store.KindSlide:
		return extractSlides(ctx, src, cfg, sink)
	case store.KindSheet:
		return extractSheet(ctx, src, plan, cfg, sink)
	case store.KindImage:
		return extractImage(ctx, src, plan, cfg, sink)
	case store.KindAudio:
		return extractAudio(ctx, src, cfg, sink)
	case store.KindVideo:
		return extractVideo(ctx, src, cfg, sink)
	default:
		return emitNameOnly(src, sink)
	}
}

func emitNameOnly(src Source, sink Sink) error {
	text := src.Rel
	if text == "" {
		text = filepath.Base(src.Path)
	}
	return sink(Part{Modality: ModalityText, Text: text})
}

func extractPlain(ctx context.Context, src Source, plan Plan, cfg *config.Config, sink Sink) error {
	_ = ctx
	f, err := os.Open(src.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	maxRead := cfg.Index.MaxTextBytes
	if maxRead <= 0 {
		maxRead = 8 << 20
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRead+1))
	if err != nil {
		return err
	}
	truncated := int64(len(b)) > maxRead
	if truncated {
		b = b[:maxRead]
	}
	// Binary sniff: text files occasionally have a few NULs, but a high ratio
	// means this is really a binary with a misleading extension.
	if bytes.IndexByte(b[:min(len(b), 4096)], 0) >= 0 {
		nul := bytes.Count(b, []byte{0})
		if float64(nul)/float64(max(len(b), 1)) > 0.001 {
			return emitNameOnly(src, sink)
		}
	}
	s := string(b)
	switch src.Ext {
	case ".html", ".htm":
		s = stripHTML(s)
	case ".ipynb":
		s = notebookText(b)
	}

	// Machine-shaped files get a structurally sampled representation. A JSON
	// export with 40,000 rows should contribute schema, a spread of records,
	// and not 40,000 vectors of unique integers.
	if plan.Mode == PlanStructured || (isStructuredExt(src.Ext) && (truncated || src.Size > 64<<10)) {
		s = structuredSample(b, src.Ext, 32)
	}
	if truncated && len(s) > 64<<10 {
		s = sampleLines(s, 400)
	}

	budget := effectiveBudget(plan, cfg)
	if plan.Card && plan.Mode == PlanFullText {
		card := Summarize(src.Title, s, 600)
		if strings.TrimSpace(card) != "" {
			if err := sink(Part{Modality: ModalityText, Text: card}); err != nil {
				return err
			}
			budget--
		}
	}
	if budget < 1 {
		return nil
	}
	var chunks []string
	if src.Kind == store.KindCode {
		chunks = ChunkCode(s, cfg.Chunk.CodeLines, cfg.Chunk.CodeOverlap)
	} else {
		chunks = ChunkText(s, cfg.Chunk.TextChars, cfg.Chunk.TextOverlap)
	}
	if len(chunks) > budget {
		if plan.Mode == PlanStructured {
			chunks = chunks[:budget]
		} else {
			chunks = sampleChunks(chunks, budget)
		}
	}
	if len(chunks) == 0 {
		return emitNameOnly(src, sink)
	}
	emitted := false
	for _, c := range chunks {
		if strings.TrimSpace(c) == "" {
			continue
		}
		if err := sink(Part{Modality: ModalityText, Text: c}); err != nil {
			return err
		}
		emitted = true
	}
	if !emitted {
		return emitNameOnly(src, sink)
	}
	return nil
}

// isDataLike detects machine-shaped text where embedding every row is a waste.
func isDataLike(ext, s string) bool {
	switch ext {
	case ".json", ".jsonl", ".csv", ".tsv", ".dat", ".log":
		if len(s) > 64<<10 {
			return true
		}
	}
	if len(s) < 2048 {
		return false
	}
	sample := s
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	var letters, digits, structural int
	for _, r := range sample {
		switch {
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
			letters++
		case r >= '0' && r <= '9':
			digits++
		case r == '{' || r == '}' || r == '[' || r == ']' || r == ',' || r == ':' || r == '"':
			structural++
		}
	}
	total := max(letters+digits+structural, 1)
	return float64(digits)/float64(total) > 0.35 || float64(structural)/float64(total) > 0.45
}

// stripHTML does a dependency-free text extraction. It is not a browser: it
// drops script/style blocks and tags, which is enough for search indexing.
func stripHTML(s string) string {
	lower := strings.ToLower(s)
	var b strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(lower[i:], "<script") || strings.HasPrefix(lower[i:], "<style") {
			closing := "</script>"
			if strings.HasPrefix(lower[i:], "<style") {
				closing = "</style>"
			}
			j := strings.Index(lower[i:], closing)
			if j < 0 {
				break
			}
			i += j + len(closing)
			continue
		}
		if s[i] == '<' {
			j := strings.IndexByte(s[i:], '>')
			if j < 0 {
				break
			}
			tag := lower[i : i+j+1]
			if strings.HasPrefix(tag, "<title") {
				// keep going; title text follows
			}
			// Block-level tags become newlines so paragraphs survive.
			for _, t := range []string{"<p", "</p", "<br", "<div", "<h1", "<h2", "<h3", "<li", "<tr", "</tr"} {
				if strings.HasPrefix(tag, t) {
					b.WriteByte('\n')
					break
				}
			}
			i += j + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	out := htmlUnescape(b.String())
	return strings.Join(strings.Fields(strings.ReplaceAll(out, "\n", " \n ")), " ")
}

func htmlUnescape(s string) string {
	repl := strings.NewReplacer(
		"&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'",
		"&nbsp;", " ", "&mdash;", "—", "&ndash;", "–", "&hellip;", "…",
	)
	return repl.Replace(s)
}

func notebookText(b []byte) string {
	var nb struct {
		Cells []struct {
			CellType string   `json:"cell_type"`
			Source   []string `json:"source"`
		} `json:"cells"`
	}
	if err := json.Unmarshal(b, &nb); err != nil {
		return string(b)
	}
	var out strings.Builder
	for _, c := range nb.Cells {
		out.WriteString("# ")
		out.WriteString(c.CellType)
		out.WriteByte('\n')
		for _, line := range c.Source {
			out.WriteString(line)
		}
		out.WriteString("\n\n")
	}
	return out.String()
}

// ExtractToTemp writes an image part to a temp file when a downstream tool
// needs a path. Callers own cleanup.
func ExtractToTemp(parts []Part) (string, error) {
	dir, err := os.MkdirTemp("", "alkali-")
	if err != nil {
		return "", err
	}
	_ = dir
	return dir, nil
}

func requireBinary(name string) error {
	if !util.HasBinary(name) {
		return fmt.Errorf("%s not found in PATH", name)
	}
	return nil
}
