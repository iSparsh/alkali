package extract

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/util"
)

// tryAnyDoc uses firecrawl/anydoc when configured/available. It returns false
// (without an error) so the native reader can run as a fallback.
func tryAnyDoc(ctx context.Context, src Source, plan Plan, cfg *config.Config, sink Sink) (bool, error) {
	if cfg.Extract.OfficeEngine == "native" || !toolExists(cfg.Extract.AnyDocBinary) {
		return false, nil
	}
	if cfg.Extract.OfficeEngine != "auto" && cfg.Extract.OfficeEngine != "anydoc" {
		return false, nil
	}
	out, err := util.RunLimited(ctx, 120*time.Second, cfg.Extract.AnyDocBinary, src.Path)
	if err != nil || len(strings.TrimSpace(string(out))) < 20 {
		return false, nil
	}
	budget := effectiveBudget(plan, cfg)
	if err := emitChunksBudgetText(src, cfg, string(out), 0, budget, sink); err != nil {
		return true, err
	}
	return true, nil
}

// tryPDFInspector uses firecrawl/pdf-inspector's pdf2md for clean Markdown
// when the document does not need OCR. Scanned/mixed pages stay on the
// Poppler+raster+Tesseract path, which preserves page provenance and OCR.
func tryPDFInspector(ctx context.Context, src Source, plan Plan, cfg *config.Config, sink Sink) (bool, error) {
	if cfg.Extract.PDFEngine == "poppler" {
		return false, nil
	}
	if cfg.Extract.PDFEngine != "auto" && cfg.Extract.PDFEngine != "pdf-inspector" {
		return false, nil
	}
	if !toolExists(cfg.Extract.PDFInspectorBinary) || !toolExists(cfg.Extract.PDFDetectBinary) {
		return false, nil
	}
	det, err := util.RunLimited(ctx, 30*time.Second, cfg.Extract.PDFDetectBinary, "--json", src.Path)
	if err != nil {
		return false, nil
	}
	var info struct {
		PDFType         string `json:"pdf_type"`
		OCRRecommended  bool   `json:"ocr_recommended"`
		PagesNeedingOCR []int  `json:"pages_needing_ocr"`
	}
	if json.Unmarshal(det, &info) != nil {
		return false, nil
	}
	if info.OCRRecommended || len(info.PagesNeedingOCR) > 0 {
		return false, nil
	}
	md, err := util.RunLimited(ctx, 120*time.Second, cfg.Extract.PDFInspectorBinary, "--raw", "--pages", src.Path)
	if err != nil || len(strings.Fields(string(md))) < 20 {
		return false, nil
	}
	budget := effectiveBudget(plan, cfg)
	remaining := budget
	parts := splitPages(string(md))
	if len(parts) == 0 {
		return false, nil
	}
	if plan.Card {
		var sample strings.Builder
		for i := 0; i < len(parts) && i < 2; i++ {
			sample.WriteString(parts[i])
			sample.WriteByte('\n')
		}
		card := Summarize(src.Title, sample.String(), 600)
		if strings.TrimSpace(card) != "" {
			if err := sink(Part{Modality: ModalityText, Text: card}); err != nil {
				return true, err
			}
			remaining--
		}
	}
	for i, text := range parts {
		if remaining <= 0 {
			break
		}
		n, err := emitChunksBudget(src, cfg, text, i+1, remaining, sink)
		if err != nil {
			return true, err
		}
		remaining -= n
	}
	return true, nil
}

var pageMarker = regexp.MustCompile(`(?m)^<!--\s*Page\s+(\d+)\s*-->\s*$`)

func splitPages(markdown string) []string {
	locs := pageMarker.FindAllStringSubmatchIndex(markdown, -1)
	if len(locs) == 0 {
		return []string{markdown}
	}
	var out []string
	for i, loc := range locs {
		start := loc[1]
		end := len(markdown)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		out = append(out, strings.TrimSpace(markdown[start:end]))
	}
	return out
}

func toolExists(path string) bool {
	if path == "" {
		return false
	}
	if filepath.IsAbs(path) {
		st, err := os.Stat(path)
		return err == nil && !st.IsDir()
	}
	_, err := exec.LookPath(path)
	return err == nil
}
