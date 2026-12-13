package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sparsh/alkali/internal/embed"
	"github.com/sparsh/alkali/internal/util"
)

type checkResult struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

func newDoctorCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check model, engine, tools and index setup",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			var checks []checkResult
			add := func(name string, ok bool, detail, hint string) {
				checks = append(checks, checkResult{Name: name, OK: ok, Detail: detail, Hint: hint})
			}

			add("config", true, cfg.Path, "")
			for _, root := range cfg.Index.Roots {
				st, err := os.Stat(root)
				add("root "+root, err == nil && st.IsDir(), boolDetail(err), "fix index.roots")
			}
			add("data dir", dirWritable(cfg.Index.DataDir), cfg.Index.DataDir, "make it writable")

			for _, m := range embed.CheckModels(cfg) {
				name := filepath.Base(m.Path)
				if m.Path == "" {
					add("model "+name, true, "disabled", "")
					continue
				}
				add("model "+name, m.OK, boolDetailOr(m.Reason, humanBytes(m.Bytes)), "run 'alkali model install'")
			}
			if _, err := os.Stat(cfg.Model.Binary); err != nil {
				add("llama-server", false, cfg.Model.Binary, "run scripts/setup-llama.sh or set model.binary")
			} else {
				detail := cfg.Model.Binary
				if out, err := exec.Command(cfg.Model.Binary, "--version").Output(); err == nil {
					line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
					if line != "" {
						detail += " (" + line + ")"
					}
				}
				add("llama-server", true, detail, "")
			}
			st := embed.NewServer(cfg).Status(cmd.Context())
			add("embedding server", st.Healthy, st.URL, "run 'alkali server start'")
			if fi, err := os.Stat(filepath.Join(cfg.OCRDataDir(), "eng.traineddata")); err == nil {
				add("ocr data", true, fi.Name()+" "+humanBytes(fi.Size()), "")
			} else {
				add("ocr data", false, "eng.traineddata missing", "run 'alkali model install'")
			}
			for _, b := range []string{"pdftotext", "pdftoppm", "ffmpeg", "ffprobe"} {
				add(b, util.HasBinary(b), lookup(b), "install poppler-utils / ffmpeg")
			}
			add("anydoc", util.HasBinary(cfg.Extract.AnyDocBinary), cfg.Extract.AnyDocBinary, "optional; run scripts/install-engines.sh")
			add("pdf2md", util.HasBinary(cfg.Extract.PDFInspectorBinary), cfg.Extract.PDFInspectorBinary, "optional; run scripts/install-engines.sh")
			add("detect-pdf", util.HasBinary(cfg.Extract.PDFDetectBinary), cfg.Extract.PDFDetectBinary, "optional; run scripts/install-engines.sh")
			add("tesseract", util.HasBinary("tesseract"), lookup("tesseract"), "optional; needed for screenshot text")
			add("quickshell", util.HasBinary("quickshell"), lookup("quickshell"), "optional; needed for 'alkali gui'")
			add("xdg-open", util.HasBinary("xdg-open"), lookup("xdg-open"), "optional; GUI Open button")
			ds := util.HasBinary(cfg.Dsearch.Binary)
			add("dsearch", ds, cfg.Dsearch.Binary, "optional but recommended for exact-word search")
			if _, err := os.Stat(cfg.Candidate.DsearchMetastore); err == nil {
				add("dsearch metastore", true, cfg.Candidate.DsearchMetastore, "")
			} else {
				add("dsearch metastore", false, cfg.Candidate.DsearchMetastore, "run dsearch once, or set candidate.source=walk")
			}
			if _, err := os.Stat(cfg.DBPath()); err == nil {
				add("index", true, cfg.DBPath(), "")
			} else {
				add("index", false, "not built", "run 'alkali index'")
			}

			if jsonOut {
				return printJSON(checks)
			}
			okCount := 0
			for _, c := range checks {
				mark := "✓"
				if !c.OK {
					mark = "!"
				} else {
					okCount++
				}
				fmt.Printf("%s %-28s %s\n", mark, c.Name, c.Detail)
				if !c.OK && c.Hint != "" {
					fmt.Printf("  %-28s → %s\n", "", c.Hint)
				}
			}
			fmt.Printf("\n%d/%d checks passed\n", okCount, len(checks))
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print JSON")
	return cmd
}

func dirWritable(dir string) bool {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	f, err := os.CreateTemp(dir, ".alkali-check-")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	_ = os.Remove(name)
	return true
}

func lookup(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return "not found"
	}
	return p
}

func boolDetail(err error) string {
	if err != nil {
		return err.Error()
	}
	return "ok"
}

func boolDetailOr(detail string, fallback any) string {
	if detail == "" {
		return fmt.Sprint(fallback)
	}
	return detail
}
