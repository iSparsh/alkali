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
}

// PlanFor chooses a representation from extension, size and kind. It is
// deliberately deterministic: the same file always gets the same plan, and
// `alkali inspect` can explain it.
func PlanFor(src Source, cfg *config.Config) Plan {
	switch src.Kind {
	case store.KindCode:
		return Plan{PlanCode, 256, "source code; line windows"}
	case store.KindPDF:
		return Plan{PlanPDF, 768, "PDF; text pages plus rasterized image-only pages"}
	case store.KindImage:
		return Plan{PlanImage, 16, "image embedding plus OCR text"}
	case store.KindAudio, store.KindVideo:
		budget := 512
		if src.Kind == store.KindVideo {
			budget = 768
		}
		return Plan{PlanMedia, budget, "temporal media windows and frames"}
	case store.KindSheet:
		return Plan{PlanStructured, 64, "spreadsheet; header plus sampled rows"}
	case store.KindDoc, store.KindSlide:
		return Plan{PlanFullText, 512, "document text"}
	case store.KindText:
		ext := filepath.Ext(src.Path)
		if isStructuredExt(ext) && src.Size > 64<<10 {
			return Plan{PlanStructured, 48, "large structured data; sampled records"}
		}
		if cfg.Index.MaxTextBytes > 0 && src.Size > cfg.Index.MaxTextBytes {
			return Plan{PlanFullText, 384, "large text; structure-aware sampling"}
		}
		return Plan{PlanFullText, 512, "plain text"}
	default:
		if src.Size == 0 {
			return Plan{PlanMetadata, 1, "empty file; name only"}
		}
		return Plan{PlanMetadata, 1, "unreadable format; name only"}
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
