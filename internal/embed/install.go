package embed

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sparsh/alkali/internal/config"
)

// ModelRepo is the official ggml-org conversion of EmbeddingGemma 2.
const ModelRepo = "ggml-org/embeddinggemma-2-GGUF"

// OCRRepoURL is optional Tesseract language data for screenshot text.
const OCRRepoURL = "https://raw.githubusercontent.com/tesseract-ocr/tessdata_fast/main/eng.traineddata"

// ModelFiles are the text backbone and the vision+audio projector.
var ModelFiles = []struct {
	Name string
	URL  string
	Min  int64
}{
	{"embeddinggemma-2-Q8_0.gguf", hfURL("embeddinggemma-2-Q8_0.gguf"), 100 << 20},
	{"mmproj-embeddinggemma-2-Q8_0.gguf", hfURL("mmproj-embeddinggemma-2-Q8_0.gguf"), 200 << 20},
}

func hfURL(file string) string {
	return "https://huggingface.co/" + ModelRepo + "/resolve/main/" + file + "?download=true"
}

// ModelFileStatus describes one expected model file.
type ModelFileStatus struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

// CheckModels verifies the configured GGUF files.
func CheckModels(cfg *config.Config) []ModelFileStatus {
	paths := []struct {
		path string
		min  int64
	}{
		{cfg.Model.TextModel, 100 << 20},
		{cfg.Model.MMProj, 200 << 20},
	}
	out := make([]ModelFileStatus, 0, len(paths))
	for _, p := range paths {
		st := ModelFileStatus{Path: p.path}
		if p.path == "" {
			st.Reason = "disabled"
			out = append(out, st)
			continue
		}
		fi, err := os.Stat(p.path)
		if err != nil {
			st.Reason = "missing"
			out = append(out, st)
			continue
		}
		st.Bytes = fi.Size()
		if fi.Size() < p.min {
			st.Reason = fmt.Sprintf("too small (%d bytes)", fi.Size())
			out = append(out, st)
			continue
		}
		f, err := os.Open(p.path)
		if err != nil {
			st.Reason = err.Error()
			out = append(out, st)
			continue
		}
		magic := make([]byte, 4)
		_, err = io.ReadFull(f, magic)
		f.Close()
		if err != nil || string(magic) != "GGUF" {
			st.Reason = "not a GGUF file"
			out = append(out, st)
			continue
		}
		st.OK = true
		out = append(out, st)
	}
	return out
}

// Install downloads the model files into the configured paths. Existing valid
// files are kept unless force is set.
func Install(ctx context.Context, cfg *config.Config, progress io.Writer, force bool) error {
	if err := os.MkdirAll(filepath.Dir(cfg.Model.TextModel), 0o755); err != nil {
		return err
	}
	targets := []struct {
		dest string
		name string
		min  int64
	}{
		{cfg.Model.TextModel, ModelFiles[0].Name, ModelFiles[0].Min},
		{cfg.Model.MMProj, ModelFiles[1].Name, ModelFiles[1].Min},
	}
	for i, t := range targets {
		if t.dest == "" {
			continue
		}
		if !force {
			if fi, err := os.Stat(t.dest); err == nil && fi.Size() >= t.min {
				if hasGGUFMagic(t.dest) {
					fmt.Fprintf(progress, "✓ %s already present (%s)\n", filepath.Base(t.dest), humanBytes(fi.Size()))
					continue
				}
			}
		}
		if err := download(ctx, ModelFiles[i].URL, t.dest, progress, hasGGUFMagic); err != nil {
			return fmt.Errorf("download %s: %w", t.name, err)
		}
	}
	// Tesseract data is small and makes screenshots searchable by exact text.
	ocrDest := filepath.Join(cfg.OCRDataDir(), "eng.traineddata")
	if !force {
		if fi, err := os.Stat(ocrDest); err == nil && fi.Size() > 1<<20 {
			fmt.Fprintf(progress, "✓ %s already present (%s)\n", filepath.Base(ocrDest), humanBytes(fi.Size()))
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(ocrDest), 0o755); err != nil {
		return err
	}
	if err := download(ctx, OCRRepoURL, ocrDest, progress, func(path string) bool {
		fi, err := os.Stat(path)
		return err == nil && fi.Size() > 1<<20
	}); err != nil {
		// OCR is optional; a missing traineddata must not fail model install.
		fmt.Fprintf(progress, "  (ocr data skipped: %v)\n", err)
	}
	return nil
}

func hasGGUFMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 4)
	if _, err := io.ReadFull(f, b); err != nil {
		return false
	}
	return string(b) == "GGUF"
}

func download(ctx context.Context, url, dest string, progress io.Writer, valid func(string) bool) error {
	part := dest + ".part"
	_ = os.Remove(part)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "alkali/0.1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	pw := &progressWriter{
		w:     progress,
		label: filepath.Base(dest),
		total: resp.ContentLength,
		start: time.Now(),
		last:  time.Now(),
	}
	if _, err := io.Copy(io.MultiWriter(f, pw), resp.Body); err != nil {
		return err
	}
	fmt.Fprintln(progress)
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if valid != nil && !valid(part) {
		_ = os.Remove(part)
		return fmt.Errorf("downloaded file failed validation")
	}
	return os.Rename(part, dest)
}

type progressWriter struct {
	w       io.Writer
	label   string
	total   int64
	written int64
	start   time.Time
	last    time.Time
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n := len(b)
	p.written += int64(n)
	if time.Since(p.last) > 500*time.Millisecond {
		p.last = time.Now()
		elapsed := time.Since(p.start).Seconds()
		speed := float64(p.written) / max(elapsed, 0.001)
		if p.total > 0 {
			pct := float64(p.written) / float64(p.total) * 100
			fmt.Fprintf(p.w, "\r  %s  %5.1f%%  %s / %s  %s/s   ", p.label, pct,
				humanBytes(p.written), humanBytes(p.total), humanBytes(int64(speed)))
		} else {
			fmt.Fprintf(p.w, "\r  %s  %s  %s/s   ", p.label, humanBytes(p.written), humanBytes(int64(speed)))
		}
	}
	return n, nil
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

// ModelSummary is a compact human string for status output.
func ModelSummary(cfg *config.Config) string {
	var parts []string
	for _, s := range CheckModels(cfg) {
		name := filepath.Base(s.Path)
		if s.OK {
			parts = append(parts, fmt.Sprintf("%s (%s)", name, humanBytes(s.Bytes)))
		} else {
			parts = append(parts, fmt.Sprintf("%s: %s", name, strings.TrimSpace(s.Reason)))
		}
	}
	return strings.Join(parts, ", ")
}
