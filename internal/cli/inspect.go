package cli

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/extract"
	"github.com/sparsh/alkali/internal/store"
)

func newInspectCmd() *cobra.Command {
	var (
		chunkLimit int
		jsonOut    bool
	)
	cmd := &cobra.Command{
		Use:   "inspect PATH",
		Short: "Explain how one file was indexed",
		Long: "Shows the representation plan, why it was chosen, timings, and the\n" +
			"chunks (with page/time) that were embedded.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			abs, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			db, err := store.Open(cfg.DBPath())
			if err != nil {
				return err
			}
			defer db.Close()
			f, err := db.FileByPath(abs)
			if err != nil {
				return err
			}
			if f == nil {
				return fmt.Errorf("%s is not in the index", abs)
			}
			chunks, err := db.ChunksForFile(f.ID, chunkLimit)
			if err != nil {
				return err
			}
			if jsonOut {
				return printJSON(struct {
					File   *store.File   `json:"file"`
					Chunks []store.Chunk `json:"chunks"`
				}{f, chunks})
			}
			fmt.Printf("path      %s\n", f.Path)
			fmt.Printf("kind      %s (%s)  %s  %s\n", f.Kind, f.Ext, humanBytes(f.Size), time.Unix(0, f.MtimeNS).Format("2006-01-02 15:04"))
			fmt.Printf("plan      %s — %s\n", f.Plan, f.Reason)
			fmt.Printf("chunks    %d (%d reused vectors)\n", f.ChunkCount, f.Reused)
			fmt.Printf("timing    extract %d ms · embed %d ms\n", f.ExtractMS, f.EmbedMS)
			fmt.Printf("status    %s", f.Status)
			if f.Error != "" {
				fmt.Printf(" — %s", f.Error)
			}
			fmt.Println()
			if len(chunks) == 0 {
				return nil
			}
			fmt.Printf("\n%-4s %-8s %-14s %-8s %s\n", "#", "modality", "location", "vec_off", "text")
			for _, c := range chunks {
				loc := ""
				if c.Page > 0 {
					loc = fmt.Sprintf("page %d", c.Page)
				}
				if c.StartMS > 0 || c.Modality == "audio" || c.Modality == "frame" {
					loc = clock(c.StartMS)
				}
				text := strings.Join(strings.Fields(c.Text), " ")
				if text == "" {
					text = "[" + c.Modality + "]"
				}
				fmt.Printf("%-4d %-8s %-14s %-8d %s\n", c.Ordinal, c.Modality, loc, c.VecOff, extract.Truncate(text, 110))
			}
			if f.ChunkCount > len(chunks) {
				fmt.Printf("… %d more chunks\n", f.ChunkCount-len(chunks))
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&chunkLimit, "chunks", 20, "number of chunks to show")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print JSON")
	return cmd
}

type lintIssue struct {
	Path   string `json:"path"`
	Plan   string `json:"plan"`
	Reason string `json:"reason"`
	Chunks int    `json:"chunks"`
	Budget int    `json:"budget"`
	Size   int64  `json:"size"`
	Status string `json:"status"`
	Issue  string `json:"issue"`
}

func newLintCmd() *cobra.Command {
	var (
		jsonOut bool
		all     bool
	)
	cmd := &cobra.Command{
		Use:   "lint",
		Short: "Flag suspicious indexing decisions",
		Long: "Turns emergent indexing problems into data: capped files, empty/error\n" +
			"files, metadata-only formats, and duplicate-vector ratios.",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			db, err := store.Open(cfg.DBPath())
			if err != nil {
				return err
			}
			defer db.Close()
			files, err := db.LoadFiles()
			if err != nil {
				return err
			}
			stats, err := db.Stats(cfg.VectorPath())
			if err != nil {
				return err
			}
			var issues []lintIssue
			counts := map[string]int{}
			for _, f := range files {
				src := extract.Source{Path: f.Path, Ext: f.Ext, Kind: f.Kind, Size: f.Size, Title: f.Title}
				plan := extract.PlanFor(src, cfg)
				budget := plan.MaxChunks
				if cfg.Index.MaxChunksPerFile > 0 && (budget <= 0 || cfg.Index.MaxChunksPerFile < budget) {
					budget = cfg.Index.MaxChunksPerFile
				}
				issue := ""
				switch {
				case f.Status == "error":
					issue = "error: " + f.Error
				case plan.Mode == extract.PlanMetadata && f.Kind != store.KindOther:
					issue = "metadata only"
				case f.ChunkCount >= budget && budget > 32:
					issue = "hit chunk budget"
				case f.ChunkCount == 0:
					issue = "no chunks"
				}
				if issue != "" {
					counts[strings.Split(issue, ":")[0]]++
					issues = append(issues, lintIssue{
						Path: f.Path, Plan: string(plan.Mode), Reason: plan.Reason,
						Chunks: f.ChunkCount, Budget: budget, Size: f.Size, Status: f.Status, Issue: issue,
					})
				}
			}
			sort.Slice(issues, func(i, j int) bool {
				if issues[i].Chunks == issues[j].Chunks {
					return issues[i].Path < issues[j].Path
				}
				return issues[i].Chunks > issues[j].Chunks
			})
			if jsonOut {
				return printJSON(struct {
					Stats  *store.Stats   `json:"stats"`
					Counts map[string]int `json:"counts"`
					Issues []lintIssue    `json:"issues"`
				}{stats, counts, issues})
			}
			reuse := 0.0
			if stats.Chunks > 0 {
				reuse = 100 * (1 - float64(stats.UniqueVectors)/float64(stats.Chunks))
			}
			fmt.Printf("index     %d files · %d chunks · %d unique vectors · %.1f%% reused\n",
				stats.Files, stats.Chunks, stats.UniqueVectors, reuse)
			if len(stats.Plans) > 0 {
				var parts []string
				for _, k := range []string{"full_text", "code", "structured_sample", "pdf_pages", "image_ocr", "media_windows", "metadata_only"} {
					if n := stats.Plans[k]; n > 0 {
						parts = append(parts, fmt.Sprintf("%s %d", k, n))
					}
				}
				fmt.Printf("plans     %s\n", strings.Join(parts, " · "))
			}
			if len(issues) == 0 {
				fmt.Println("no issues")
				return nil
			}
			var keys []string
			for k := range counts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var parts []string
			for _, k := range keys {
				parts = append(parts, fmt.Sprintf("%s %d", k, counts[k]))
			}
			fmt.Printf("issues    %s\n\n", strings.Join(parts, " · "))
			limit := 20
			if all {
				limit = len(issues)
			}
			for i, it := range issues {
				if i >= limit {
					fmt.Printf("… %d more (use --all)\n", len(issues)-limit)
					break
				}
				fmt.Printf("%-18s %5d/%-5d %-8s %s\n", it.Issue, it.Chunks, it.Budget, it.Plan, it.Path)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print JSON")
	cmd.Flags().BoolVar(&all, "all", false, "show every issue")
	return cmd
}

var _ = config.SchemaVersion
