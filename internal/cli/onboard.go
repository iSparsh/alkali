package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/core"
	"github.com/sparsh/alkali/internal/embed"
	"github.com/sparsh/alkali/internal/index"
)

func runOnboard(cmd *cobra.Command, force bool) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if cfg.Path == "" {
		cfg.Path = config.DefaultPath()
	}
	if cfg.Onboarded && !force {
		fmt.Fprintln(cmd.OutOrStdout(), "Alkali is already set up.")
		fmt.Fprintln(cmd.OutOrStdout(), `Try: alkali search "last year tax return"`)
		return cmd.Help()
	}

	in := bufio.NewReader(os.Stdin)
	interactive := isTTY(os.Stdin)
	out := cmd.OutOrStdout()

	if !interactive && os.Getenv("ALKALI_ROOTS") == "" {
		fmt.Fprintln(out, "First run: open a terminal and run `alkali` (or `alkali setup`) to choose folders.")
		fmt.Fprintln(out, "Non-interactive setup also accepts ALKALI_ROOTS=/path/one,/path/two.")
		return nil
	}

	if interactive {
		fmt.Fprintln(out, "Welcome to Alkali.")
		fmt.Fprintln(out, "It builds a private semantic index of your files using EmbeddingGemma 2.")
		fmt.Fprintln(out)
	}
	roots := chooseRoots(in, out, interactive)
	if len(roots) == 0 {
		return fmt.Errorf("no readable directories selected")
	}
	cfg.Index.Roots = roots
	cfg.Onboarded = true
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	if err := config.WriteDefault(cfg, cfg.Path, true); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nConfig: %s\n", cfg.Path)
	fmt.Fprintf(out, "Data:   %s\n", cfg.Index.DataDir)
	fmt.Fprintf(out, "Roots:  %s\n\n", strings.Join(roots, ", "))

	if !modelsReady(cfg) {
		fmt.Fprintln(out, "EmbeddingGemma 2 model files are missing.")
		if interactive && askYes(in, out, "Download them now (~825 MiB)?", true) {
			if err := embed.Install(cmd.Context(), cfg, cmd.ErrOrStderr(), false); err != nil {
				return err
			}
		} else {
			fmt.Fprintln(out, "Run `alkali model install` before indexing.")
			return nil
		}
	}
	if !interactive || askYes(in, out, "Start indexing now?", true) {
		fmt.Fprintln(out)
		fmt.Fprintln(out, "Indexing. Ctrl-C is safe; the next run resumes.")
		fmt.Fprintln(out)
		stats, err := core.New(cfg).Index(cmd.Context(), index.Options{Progress: progressRenderer(cmd.OutOrStdout())}, cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "\nIndexed %d files, %d chunks in %s.\n", stats.Indexed, stats.Chunks, stats.Duration.Round(time.Second))
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Try:")
	fmt.Fprintln(out, `  alkali search "last year tax return"`)
	fmt.Fprintln(out, `  alkali search "diffusion final report"`)
	fmt.Fprintln(out, `  alkali search "a dog on the beach" --type image`)
	return nil
}

func chooseRoots(in *bufio.Reader, out io.Writer, interactive bool) []string {
	if env := os.Getenv("ALKALI_ROOTS"); env != "" {
		var roots []string
		for _, p := range strings.Split(env, ",") {
			p = config.ExpandPath(strings.TrimSpace(p))
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				roots = append(roots, p)
			}
		}
		if len(roots) > 0 {
			return roots
		}
	}
	home, _ := os.UserHomeDir()
	common := []string{}
	for _, name := range []string{"Documents", "Desktop", "Downloads", "Pictures"} {
		p := filepath.Join(home, name)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			common = append(common, p)
		}
	}
	if len(common) == 0 && home != "" {
		common = []string{home}
	}
	if !interactive {
		return common
	}
	fmt.Fprintln(out, "What should be indexed?")
	fmt.Fprintf(out, "  1) Common folders (recommended): %s\n", strings.Join(common, ", "))
	fmt.Fprintf(out, "  2) Full home directory: %s\n", home)
	fmt.Fprintln(out, "  3) Custom paths")
	fmt.Fprint(out, "Choice [1]: ")
	line, _ := in.ReadString('\n')
	switch strings.TrimSpace(line) {
	case "2":
		return []string{home}
	case "3":
		fmt.Fprint(out, "Paths (comma-separated, ~ allowed): ")
		line, _ = in.ReadString('\n')
		var roots []string
		for _, p := range strings.Split(line, ",") {
			p = config.ExpandPath(strings.TrimSpace(p))
			if p == "" {
				continue
			}
			if st, err := os.Stat(p); err != nil || !st.IsDir() {
				fmt.Fprintf(out, "  skipping %s (not a directory)\n", p)
				continue
			}
			roots = append(roots, p)
		}
		if len(roots) > 0 {
			return roots
		}
		return common
	default:
		return common
	}
}

func modelsReady(cfg *config.Config) bool {
	for _, m := range embed.CheckModels(cfg) {
		if !m.OK && m.Path != "" {
			return false
		}
	}
	return true
}

func askYes(in *bufio.Reader, out io.Writer, prompt string, def bool) bool {
	suffix := " [Y/n]: "
	if !def {
		suffix = " [y/N]: "
	}
	fmt.Fprint(out, prompt+suffix)
	line, _ := in.ReadString('\n')
	s := strings.ToLower(strings.TrimSpace(line))
	if s == "" {
		return def
	}
	return s == "y" || s == "yes"
}

func progressRenderer(w io.Writer) func(index.ProgressInfo) {
	tty := isTTY(w)
	lastPct := -1
	lastDone := -1
	lastAt := time.Time{}
	return func(p index.ProgressInfo) {
		if p.Done < lastDone {
			return
		}
		lastDone = p.Done
		pct := 0
		if p.Total > 0 {
			pct = p.Done * 100 / p.Total
		}
		if !tty {
			if pct != lastPct && (pct >= lastPct+10 || p.Done == p.Total) || time.Since(lastAt) > 10*time.Second {
				fmt.Fprintf(w, "%3d%%  %d/%d  %.1f files/s  chunks %d  %s\n",
					pct, p.Done, p.Total, p.Rate, p.Chunks, shortETA(p.ETA))
				lastPct = pct
				lastAt = time.Now()
			}
			return
		}
		const width = 28
		fill := 0
		if p.Total > 0 {
			fill = p.Done * width / p.Total
		}
		bar := strings.Repeat("=", fill) + strings.Repeat(" ", width-fill)
		if fill > 0 && fill < width {
			bar = bar[:fill-1] + ">" + bar[fill:]
		}
		fmt.Fprintf(w, "\r[%s] %3d%%  %d/%d  %.1f f/s  %s  %s   ",
			bar, pct, p.Done, p.Total, p.Rate, shortETA(p.ETA),
			shortPath(p.Path, 42))
		if p.Done == p.Total {
			fmt.Fprintln(w)
		}
	}
}

func shortETA(d time.Duration) string {
	if d <= 0 {
		return "--"
	}
	d = d.Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm", h, m)
	}
	if m > 0 {
		return fmt.Sprintf("%dm%02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

func shortPath(p string, n int) string {
	r := []rune(p)
	if len(r) <= n {
		return p
	}
	return "…" + string(r[len(r)-n:])
}
