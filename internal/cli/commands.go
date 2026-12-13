package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/embed"
	"github.com/sparsh/alkali/internal/index"
	"github.com/sparsh/alkali/internal/query"
	"github.com/sparsh/alkali/internal/search"
	"github.com/sparsh/alkali/internal/store"
)

func newInitCmd() *cobra.Command {
	var roots []string
	var force bool
	var llama string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create the config and data directories",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := config.Default()
			if len(roots) > 0 {
				cfg.Index.Roots = roots
			}
			if llama != "" {
				cfg.Model.Binary = config.ExpandPath(llama)
			}
			path := cfgPath
			if path == "" {
				path = config.DefaultPath()
			}
			if err := config.WriteDefault(cfg, path, force); err != nil {
				return err
			}
			if err := cfg.EnsureDirs(); err != nil {
				return err
			}
			fmt.Printf("Wrote %s\n", path)
			fmt.Printf("Data: %s\n", cfg.Index.DataDir)
			fmt.Printf("Roots: %s\n", strings.Join(cfg.Index.Roots, ", "))
			missing := false
			for _, m := range embed.CheckModels(cfg) {
				if !m.OK {
					missing = true
				}
			}
			if missing {
				fmt.Println("\nNext: alkali model install   (downloads the EmbeddingGemma 2 GGUF files)")
			}
			fmt.Println("Then: alkali index")
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&roots, "root", nil, "directory to index (repeatable; default $HOME)")
	cmd.Flags().StringVar(&llama, "llama", "", "path to a llama-server binary with EmbeddingGemma 2 support")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing config")
	return cmd
}

func newIndexCmd() *cobra.Command {
	opts := index.Options{}
	var jsonOut bool
	var includeCode, excludeCode bool
	cmd := &cobra.Command{
		Use:   "index",
		Short: "Index new and changed files",
		Long: "Reads files, embeds text, images, audio and video, and appends vectors.\n" +
			"Incremental by default: unchanged paths are skipped. --full wipes and rebuilds.\n" +
			"Source code is skipped unless --code or index.index_code = true.",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if includeCode {
				cfg.Index.IndexCode = true
			}
			if excludeCode {
				cfg.Index.IndexCode = false
			}
			if !opts.DryRun {
				for _, m := range embed.CheckModels(cfg) {
					if !m.OK && m.Path != "" {
						return fmt.Errorf("model file %s: %s (run 'alkali model install')", m.Path, m.Reason)
					}
				}
			}
			stats, err := index.Run(cmd.Context(), cfg, opts, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if jsonOut {
				return printJSON(stats)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.Full, "full", false, "wipe the index and rebuild from scratch")
	cmd.Flags().BoolVar(&opts.Force, "force", false, "re-embed unchanged files")
	cmd.Flags().StringVar(&opts.Source, "source", "", "candidate source: auto, dsearch or walk")
	cmd.Flags().IntVar(&opts.Limit, "limit", 0, "index at most N files (for testing)")
	cmd.Flags().StringSliceVar(&opts.Roots, "root", nil, "override configured roots")
	cmd.Flags().StringSliceVar(&opts.Exts, "ext", nil, "only index these extensions (e.g. .pdf,.docx)")
	cmd.Flags().StringSliceVar(&opts.Paths, "path", nil, "only index paths matching these strings")
	cmd.Flags().BoolVar(&includeCode, "code", false, "enable source-code indexing (off by default)")
	cmd.Flags().BoolVar(&excludeCode, "no-code", false, "skip source-code files")
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "show what would be indexed")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print stats as JSON")
	return cmd
}

func newSearchCmd() *cobra.Command {
	var (
		limit     int
		jsonOut   bool
		after     string
		before    string
		kinds     string
		exts      string
		noLexical bool
		debug     bool
	)
	cmd := &cobra.Command{
		Use:   "search QUERY",
		Short: "Search files by meaning",
		Example: `  alkali search "last year tax return"
  alkali search "diffusion final report"
  alkali search "dog on a beach" --type image
  alkali search 'code: retry a failed call with backoff'`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			s, err := search.Open(cfg)
			if err != nil {
				return err
			}
			defer s.Close()
			opts := search.Options{Limit: limit, NoLexical: noLexical, Debug: debug}
			if after != "" {
				t, err := parseDateFlag(after)
				if err != nil {
					return fmt.Errorf("--after: %w", err)
				}
				opts.After = &t
			}
			if before != "" {
				t, err := parseDateFlag(before)
				if err != nil {
					return fmt.Errorf("--before: %w", err)
				}
				opts.Before = &t
			}
			if kinds != "" {
				opts.Kinds = parseKinds(kinds)
			}
			if exts != "" {
				opts.Exts = parseExts(exts)
			}
			resp, err := s.Search(cmd.Context(), strings.Join(args, " "), opts)
			if err != nil {
				return err
			}
			if jsonOut {
				return printJSON(resp)
			}
			printResults(cmd.OutOrStdout(), resp, debug)
			return nil
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 0, "number of files to return")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print JSON")
	cmd.Flags().StringVar(&after, "after", "", "only files modified after this date (YYYY-MM-DD)")
	cmd.Flags().StringVar(&before, "before", "", "only files modified before this date (YYYY-MM-DD)")
	cmd.Flags().StringVar(&kinds, "type", "", "hard filter: pdf, image, audio, video, doc, sheet, slide, code, text")
	cmd.Flags().StringVar(&exts, "ext", "", "hard filter by extension(s), comma separated")
	cmd.Flags().BoolVar(&noLexical, "no-lexical", false, "skip the dsearch keyword channel")
	cmd.Flags().BoolVar(&debug, "debug", false, "show parsed query and timings")
	return cmd
}

func newStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show index, model and server status",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			type out struct {
				Config  string                  `json:"config"`
				DataDir string                  `json:"data_dir"`
				Roots   []string                `json:"roots"`
				Index   *store.Stats            `json:"index,omitempty"`
				Models  []embed.ModelFileStatus `json:"models"`
				Server  embed.Status            `json:"server"`
				Dsearch string                  `json:"dsearch_metastore"`
			}
			o := out{
				Config: cfg.Path, DataDir: cfg.Index.DataDir, Roots: cfg.Index.Roots,
				Models:  embed.CheckModels(cfg),
				Server:  embed.NewServer(cfg).Status(cmd.Context()),
				Dsearch: cfg.Candidate.DsearchMetastore,
			}
			if _, err := os.Stat(cfg.DBPath()); err == nil {
				if db, err := store.Open(cfg.DBPath()); err == nil {
					o.Index, _ = db.Stats(cfg.VectorPath())
					db.Close()
				}
			}
			if jsonOut {
				return printJSON(o)
			}
			fmt.Printf("Config     %s\n", o.Config)
			fmt.Printf("Data       %s\n", o.DataDir)
			fmt.Printf("Roots      %s\n", strings.Join(o.Roots, ", "))
			if o.Index != nil {
				fmt.Printf("Index      %d files, %d chunks, %s vectors, %s text\n",
					o.Index.Files, o.Index.Chunks, humanBytes(o.Index.VectorSize), humanBytes(o.Index.Bytes))
				if o.Index.Chunks > 0 && o.Index.UniqueVectors > 0 {
					fmt.Printf("Vectors    %d unique, %d reused (%.1f%%)\n",
						o.Index.UniqueVectors, o.Index.ReusedChunks,
						100*(1-float64(o.Index.UniqueVectors)/float64(o.Index.Chunks)))
				}
				parts := []string{}
				for _, k := range []string{"text", "code", "pdf", "doc", "sheet", "slide", "image", "audio", "video", "other"} {
					if n := o.Index.Kinds[k]; n > 0 {
						parts = append(parts, fmt.Sprintf("%s %d", k, n))
					}
				}
				if len(parts) > 0 {
					fmt.Printf("           %s\n", strings.Join(parts, " · "))
				}
				if len(o.Index.Plans) > 0 {
					var ps []string
					for _, k := range []string{"full_text", "code", "structured_sample", "pdf_pages", "image_ocr", "media_windows", "metadata_only"} {
						if n := o.Index.Plans[k]; n > 0 {
							ps = append(ps, fmt.Sprintf("%s %d", k, n))
						}
					}
					fmt.Printf("Plans      %s\n", strings.Join(ps, " · "))
				}
				if o.Index.Errors > 0 {
					fmt.Printf("Errors     %d files (retried on the next index)\n", o.Index.Errors)
				}
			} else {
				fmt.Println("Index      not built (run 'alkali index')")
			}
			fmt.Printf("Models     %s\n", modelLines(o.Models))
			if o.Server.Healthy {
				if o.Server.PID > 0 {
					fmt.Printf("Server     healthy at %s (pid %d)\n", o.Server.URL, o.Server.PID)
				} else {
					fmt.Printf("Server     healthy at %s (external process)\n", o.Server.URL)
				}
			} else if o.Server.Running {
				fmt.Printf("Server     starting/loading at %s (pid %d)\n", o.Server.URL, o.Server.PID)
			} else {
				fmt.Printf("Server     stopped (%s)\n", o.Server.URL)
			}
			fmt.Printf("dsearch    %s\n", o.Dsearch)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print JSON")
	return cmd
}

func newModelCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "model", Short: "Manage EmbeddingGemma 2"}
	var force bool
	install := &cobra.Command{
		Use:   "install",
		Short: "Download the Q8_0 text model and multimodal projector",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			return embed.Install(cmd.Context(), cfg, cmd.ErrOrStderr(), force)
		},
	}
	install.Flags().BoolVar(&force, "force", false, "re-download even if valid files exist")

	var jsonOut bool
	status := &cobra.Command{
		Use:   "status",
		Short: "Check model files",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			ms := embed.CheckModels(cfg)
			if jsonOut {
				return printJSON(ms)
			}
			for _, m := range ms {
				state := "ok"
				if !m.OK {
					state = m.Reason
				}
				fmt.Printf("%-10s %s (%s)\n", state, m.Path, humanBytes(m.Bytes))
			}
			fmt.Printf("llama-server: %s\n", cfg.Model.Binary)
			return nil
		},
	}
	status.Flags().BoolVar(&jsonOut, "json", false, "print JSON")
	cmd.AddCommand(install, status)
	return cmd
}

func newServerCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "server", Short: "Manage the embedding server"}
	cmd.AddCommand(&cobra.Command{
		Use:   "start",
		Short: "Start llama-server and wait until it is ready",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if err := embed.NewServer(cfg).Ensure(cmd.Context()); err != nil {
				return err
			}
			fmt.Printf("Embedding server ready at %s\n", cfg.EmbeddingURL())
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "stop",
		Short: "Stop the managed llama-server",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if err := embed.NewServer(cfg).Stop(); err != nil {
				return err
			}
			fmt.Println("Stopped.")
			return nil
		},
	})
	var jsonOut bool
	st := &cobra.Command{
		Use:   "status",
		Short: "Show embedding server status",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			s := embed.NewServer(cfg).Status(cmd.Context())
			if jsonOut {
				return printJSON(s)
			}
			fmt.Printf("url     %s\nrunning %v\nhealthy %v\npid     %d\ntext    %s\nmmproj  %s\nlog     %s\n",
				s.URL, s.Running, s.Healthy, s.PID, s.Model, s.MMProj, s.Log)
			return nil
		},
	}
	st.Flags().BoolVar(&jsonOut, "json", false, "print JSON")
	cmd.AddCommand(st)
	return cmd
}

func newWatchCmd() *cobra.Command {
	var interval time.Duration
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Re-scan and index on an interval",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if interval <= 0 {
				interval, _ = time.ParseDuration(cfg.Index.WatchInterval)
			}
			if interval <= 0 {
				interval = 5 * time.Minute
			}
			server := embed.NewServer(cfg)
			wasRunning := server.Status(cmd.Context()).Running
			if !wasRunning && cfg.Model.AutoStop {
				// A watcher keeps the model warm while it runs, then releases it.
				defer func() {
					if err := server.Stop(); err != nil {
						fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not stop embedding server: %v\n", err)
					}
				}()
			}
			fmt.Printf("Watching every %s (Ctrl-C to stop)\n", interval)
			run := func() {
				stats, err := index.Run(cmd.Context(), cfg, index.Options{KeepServer: true}, cmd.ErrOrStderr())
				if err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "index: %v\n", err)
					return
				}
				if stats.Indexed > 0 || stats.Deleted > 0 || stats.Failed > 0 {
					fmt.Fprintf(cmd.ErrOrStderr(), "%s: %d indexed, %d deleted, %d failed\n",
						time.Now().Format("15:04:05"), stats.Indexed, stats.Deleted, stats.Failed)
				}
			}
			run()
			t := time.NewTicker(interval)
			defer t.Stop()
			for {
				select {
				case <-cmd.Context().Done():
					return nil
				case <-t.C:
					run()
				}
			}
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", 0, "scan interval (default from config)")
	return cmd
}

func modelLines(ms []embed.ModelFileStatus) string {
	var parts []string
	for _, m := range ms {
		name := m.Path
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		if m.OK {
			parts = append(parts, name+" "+humanBytes(m.Bytes))
		} else {
			parts = append(parts, name+" ("+m.Reason+")")
		}
	}
	return strings.Join(parts, " · ")
}

func parseKinds(s string) []store.Kind {
	var out []store.Kind
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(strings.ToLower(p))
		switch p {
		case "pdf":
			out = append(out, store.KindPDF)
		case "image", "photo", "picture":
			out = append(out, store.KindImage)
		case "audio":
			out = append(out, store.KindAudio)
		case "video":
			out = append(out, store.KindVideo)
		case "doc", "document":
			out = append(out, store.KindDoc)
		case "sheet", "spreadsheet":
			out = append(out, store.KindSheet)
		case "slide", "presentation":
			out = append(out, store.KindSlide)
		case "code":
			out = append(out, store.KindCode)
		case "text":
			out = append(out, store.KindText)
		case "other":
			out = append(out, store.KindOther)
		}
	}
	return out
}

func parseExts(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(strings.ToLower(p))
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, ".") {
			p = "." + p
		}
		out = append(out, p)
	}
	return out
}

func parseDateFlag(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01", s); err == nil {
		return t, nil
	}
	if y, err := strconv.Atoi(s); err == nil && y > 1900 && y < 2200 {
		return time.Date(y, 1, 1, 0, 0, 0, 0, time.Local), nil
	}
	p := query.Parse(s, time.Now())
	if p.Time != nil {
		return p.Time.Start, nil
	}
	return time.Time{}, fmt.Errorf("cannot parse date %q", s)
}

func newSetupCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "setup",
		Short: "Run the first-time setup wizard again",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runOnboard(cmd, true)
		},
	}
}
