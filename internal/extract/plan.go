package extract

import (
	"path/filepath"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/store"
)

// PlanMode is how a file's content should be represented in the index.
type PlanMode string

const (
	// PlanFullText embeds prose/document text in structure-aware chunks.
	PlanFullText PlanMode = "full_text"
	// PlanCode embeds source in line windows.
	PlanCode PlanMode = "code"
	// PlanStructured samples records/rows/templates instead of every value.
	PlanStructured PlanMode = "structured_sample"
	// PlanPDF embeds text pages and rasterizes image-only pages.
	PlanPDF PlanMode = "pdf_pages"
	// PlanImage embeds the image plus OCR text when available.
	PlanImage PlanMode = "image_ocr"
	// PlanMedia embeds audio windows and video frames.
	PlanMedia PlanMode = "media_windows"
	// PlanMetadata embeds only the path/title. Used for binaries and formats we
	// cannot read; it keeps the file findable by name without pretending to
	// understand its content.
	PlanMetadata PlanMode = "metadata_only"
)

// Plan is an explicit, inspectable ingestion decision. Budgets are per file;
// they are safety and cost limits, not retrieval policy.
type Plan struct {
	Mode      PlanMode `json:"mode"`
	MaxChunks int      `json:"max_chunks"`
	Reason    string   `json:"reason"`
	// Card adds one extractive document summary (title, headings, keywords,
	// opening) before the content chunks. Used for long text and PDFs so the
	// file has a global representation even when only a sample fits.
	Card bool `json:"card"`
}

// PlanFor chooses a representation from extension, size and kind. It is
// deliberately deterministic: the same file always gets the same plan, and
// `alkali inspect` can explain it.
func PlanFor(src Source, cfg *config.Config) Plan {
	switch src.Kind {
	case store.KindCode:
		return Plan{Mode: PlanCode, MaxChunks: 256, Reason: "source code; line windows"}
	case store.KindPDF:
		return Plan{Mode: PlanPDF, MaxChunks: 768, Reason: "PDF; text pages plus rasterized image-only pages", Card: src.Size > 128<<10}
	case store.KindImage:
		reason := "image embedding plus EXIF metadata"
		if cfg.Index.OCR && (cfg.Index.OCRImages || (cfg.Index.OCRScreenshots && isScreenshot(src.Path))) {
			reason = "image embedding plus OCR text and EXIF metadata"
		}
		return Plan{Mode: PlanImage, MaxChunks: 16, Reason: reason}
	case store.KindAudio, store.KindVideo:
		budget := 512
		if src.Kind == store.KindVideo {
			budget = 768
		}
		return Plan{Mode: PlanMedia, MaxChunks: budget, Reason: "temporal media windows and frames"}
	case store.KindSheet:
		return Plan{Mode: PlanStructured, MaxChunks: 64, Reason: "spreadsheet; header plus sampled rows"}
	case store.KindDoc, store.KindSlide:
		return Plan{Mode: PlanFullText, MaxChunks: 512, Reason: "document text", Card: src.Size > 256<<10}
	case store.KindText:
		ext := filepath.Ext(src.Path)
		if isStructuredExt(ext) && src.Size > 64<<10 {
			return Plan{Mode: PlanStructured, MaxChunks: 48, Reason: "large structured data; sampled records"}
		}
		if cfg.Index.MaxTextBytes > 0 && src.Size > cfg.Index.MaxTextBytes {
			return Plan{Mode: PlanFullText, MaxChunks: 384, Reason: "large text; summarised and sampled", Card: true}
		}
		return Plan{Mode: PlanFullText, MaxChunks: 512, Reason: "plain text", Card: src.Size > 64<<10}
	default:
		if src.Size == 0 {
			return Plan{Mode: PlanMetadata, MaxChunks: 1, Reason: "empty file; name only"}
		}
		return Plan{Mode: PlanMetadata, MaxChunks: 1, Reason: "unreadable format; name only"}
	}
}

func isStructuredExt(ext string) bool {
	switch ext {
	case ".json", ".jsonl", ".csv", ".tsv", ".dat", ".log":
		return true
	}
	return false
}

// effectiveBudget combines the plan with the global safety ceiling.
func effectiveBudget(p Plan, cfg *config.Config) int {
	b := p.MaxChunks
	if b <= 0 {
		b = 1
	}
	if cfg.Index.MaxChunksPerFile > 0 && b > cfg.Index.MaxChunksPerFile {
		b = cfg.Index.MaxChunksPerFile
	}
	return b
}
