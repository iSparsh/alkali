package extract

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/util"
)

// extractPDF uses poppler for text and page rasters. Text pages become text
// chunks; pages with little or no text (scans, image-only slides) become page
// images embedded in the same vector space, so visual search reaches them.
func extractPDF(ctx context.Context, src Source, plan Plan, cfg *config.Config, sink Sink) error {
	budget := effectiveBudget(plan, cfg)
	if cfg.Chunk.MaxPDFPages > 0 && budget > cfg.Chunk.MaxPDFPages {
		budget = cfg.Chunk.MaxPDFPages
	}
	pageCount, encrypted := pdfPageCount(ctx, src.Path)
	pages := pdfTextPages(ctx, src.Path)
	if pageCount <= 0 {
		pageCount = len(pages)
	}
	// A PDF with almost no extractable text is a scan: rasterize a spread of
	// pages rather than only the first N.
	totalText := 0
	for _, p := range pages {
		totalText += len(strings.TrimSpace(p))
	}
	usable := 0
	for _, p := range pages {
		if usablePDFText(p, cfg.Chunk.PDFPageImageMinChars) {
			usable++
		}
	}
	scanned := usable == 0 || (pageCount > 0 && usable*4 < pageCount)

	if plan.Card && totalText > 0 {
		var sample strings.Builder
		for _, i := range spread(len(pages), min(3, len(pages))) {
			if !usablePDFText(pages[i], cfg.Chunk.PDFPageImageMinChars) {
				continue
			}
			sample.WriteString(pages[i])
			sample.WriteByte('\n')
		}
		card := Summarize(src.Title, sample.String(), 600)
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

	if scanned {
		// Rasterizing a 1,000-page scan is expensive; cap the visual budget and
		// spread pages over the whole document.
		limit := min(pageCount, min(budget, 128))
		emitted := 0
		for _, run := range contiguousRuns(spread(pageCount, limit)) {
			count, err := renderPDFPages(ctx, src, cfg, run[0]+1, run[1]+1, cfg.Chunk.PDFDPI, sink)
			if err == nil {
				emitted += count
			}
		}
		if emitted > 0 {
			return nil
		}
		if len(pages) == 0 {
			if encrypted {
				return ErrSkip
			}
			return emitNameOnly(src, sink)
		}
	}

	// Text pages. Long PDFs get one document card plus a spread of pages, not
	// a hard cut after the first N pages. Short pages get a raster too.
	remaining := budget
	maxPages := min(len(pages), remaining)
	shortPages := []int{}
	for _, i := range spread(len(pages), maxPages) {
		text := pages[i]
		if usablePDFText(text, cfg.Chunk.PDFPageImageMinChars) {
			n, err := emitChunksBudget(src, cfg, text, i+1, remaining, sink)
			if err != nil {
				return err
			}
			remaining -= n
			if remaining <= 0 {
				break
			}
			continue
		}
		shortPages = append(shortPages, i+1)
	}
	for _, p := range shortPages {
		if remaining <= 0 {
			break
		}
		if _, err := renderPDFPages(ctx, src, cfg, p, p, cfg.Chunk.PDFDPI, sink); err != nil {
			continue
		}
		remaining--
	}
	if totalText == 0 && len(shortPages) == 0 {
		return emitNameOnly(src, sink)
	}
	return nil
}

func usablePDFText(s string, minChars int) bool {
	t := strings.TrimSpace(s)
	runes := []rune(t)
	if len(runes) < minChars {
		return false
	}
	letters, digits, other := 0, 0, 0
	for _, r := range runes {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsDigit(r):
			digits++
		case unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r):
			other++
		}
	}
	words := strings.Fields(t)
	alphaWords, alphaLetters := 0, 0
	for _, w := range words {
		n := 0
		for _, r := range w {
			if unicode.IsLetter(r) {
				n++
			}
		}
		if n >= 2 {
			alphaWords++
			alphaLetters += n
		}
	}
	// A page of private-use glyph IDs or math noise has almost no alphabetic
	// material. A numeric table/form page is still usable because digits win.
	if letters < len(runes)/5 && digits < len(runes)/2 {
		if alphaWords < 5 || alphaLetters < 20 {
			return false
		}
	}
	return true
}

func pdfPageCount(ctx context.Context, path string) (int, bool) {
	if !util.HasBinary("pdfinfo") {
		return 0, false
	}
	b, err := util.RunLimited(ctx, 30*time.Second, "pdfinfo", path)
	if err != nil {
		return 0, false
	}
	re := regexp.MustCompile(`(?m)^Pages:\s+(\d+)`)
	m := re.FindSubmatch(b)
	if len(m) != 2 {
		return 0, false
	}
	n, _ := strconv.Atoi(string(m[1]))
	enc := regexp.MustCompile(`(?mi)^Encrypted:\s+yes`).Match(b)
	return n, enc
}

func pdfTextPages(ctx context.Context, path string) []string {
	if !util.HasBinary("pdftotext") {
		return nil
	}
	b, err := util.RunLimited(ctx, 5*time.Minute, "pdftotext", "-layout", "-enc", "UTF-8", path, "-")
	if err != nil {
		return nil
	}
	raw := strings.Split(string(b), "\f")
	// pdftotext appends a trailing form feed; drop the empty tail.
	if len(raw) > 0 && strings.TrimSpace(raw[len(raw)-1]) == "" {
		raw = raw[:len(raw)-1]
	}
	return raw
}

// renderPDFPages rasterizes an inclusive page range and emits one image per
// page. When OCR is enabled it also emits the recognized text for the page.
func renderPDFPages(ctx context.Context, src Source, cfg *config.Config, first, last, dpi int, sink Sink) (int, error) {
	if !util.HasBinary("pdftoppm") {
		return 0, fmt.Errorf("pdftoppm not found")
	}
	if dpi <= 0 {
		dpi = 140
	}
	dir, err := os.MkdirTemp("", "alkali-pdf-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	prefix := filepath.Join(dir, "page")
	args := []string{
		"-jpeg", "-jpegopt", "quality=82",
		"-r", strconv.Itoa(dpi),
		"-scale-to", "1400",
	}
	if first > 0 {
		args = append(args, "-f", strconv.Itoa(first), "-l", strconv.Itoa(last))
	}
	args = append(args, src.Path, prefix)
	if _, err := util.RunLimited(ctx, 10*time.Minute, "pdftoppm", args...); err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	emitted := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".jpg") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		page := first + emitted
		if n, ok := trailingNumber(e.Name()); ok {
			page = n
		}
		if err := sink(Part{Modality: ModalityImage, Image: b, ImageMIME: "image/jpeg", Page: page}); err != nil {
			return emitted, err
		}
		emitted++
		if cfg.Index.PDFOCR {
			text := ocrFile(ctx, filepath.Join(dir, e.Name()), cfg)
			if text != "" {
				if err := emitOCRText(src, cfg, text, page, sink); err != nil {
					return emitted, err
				}
			}
		}
	}
	if emitted == 0 {
		return 0, fmt.Errorf("pdftoppm produced no pages")
	}
	return emitted, nil
}

func trailingNumber(name string) (int, bool) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	i := len(base) - 1
	for i >= 0 && base[i] >= '0' && base[i] <= '9' {
		i--
	}
	if i == len(base)-1 {
		return 0, false
	}
	n, err := strconv.Atoi(base[i+1:])
	return n, err == nil
}

// contiguousRuns groups sorted page indices into inclusive [first,last] ranges
// so a scanned PDF can be rasterized with one pdftoppm process per run.
func contiguousRuns(idxs []int) [][2]int {
	if len(idxs) == 0 {
		return nil
	}
	var out [][2]int
	first, prev := idxs[0], idxs[0]
	for _, idx := range idxs[1:] {
		if idx == prev+1 {
			prev = idx
			continue
		}
		out = append(out, [2]int{first, prev})
		first, prev = idx, idx
	}
	out = append(out, [2]int{first, prev})
	return out
}
