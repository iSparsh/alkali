package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sparsh/alkali/internal/core"
	"github.com/sparsh/alkali/internal/search"
)

type evalCase struct {
	Query  string   `json:"query"`
	Expect []string `json:"expect"`
	Type   string   `json:"type,omitempty"`
}

type evalRow struct {
	Query     string  `json:"query"`
	Rank      int     `json:"rank"`
	Hit       bool    `json:"hit"`
	Top       string  `json:"top"`
	LatencyMS float64 `json:"latency_ms"`
}

type evalReport struct {
	Cases    int       `json:"cases"`
	Recall1  float64   `json:"recall_at_1"`
	Recall5  float64   `json:"recall_at_5"`
	Recall10 float64   `json:"recall_at_10"`
	MRR      float64   `json:"mrr"`
	P50MS    float64   `json:"p50_ms"`
	P95MS    float64   `json:"p95_ms"`
	Rows     []evalRow `json:"rows"`
}

func newEvalCmd() *cobra.Command {
	var (
		queriesPath string
		jsonOut     bool
		limit       int
		showFails   bool
	)
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "Measure retrieval quality against a query set",
		Long: "Queries are JSON objects: {\"query\": \"...\", \"expect\": [\"path substring\"]}.\n" +
			"Use a local, private file for real evaluations; testdata/eval.sample.json is a template.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if queriesPath == "" {
				return fmt.Errorf("--queries is required")
			}
			b, err := os.ReadFile(queriesPath)
			if err != nil {
				return err
			}
			var cases []evalCase
			if err := json.Unmarshal(b, &cases); err != nil {
				return fmt.Errorf("parse %s: %w", queriesPath, err)
			}
			cfg, err := load()
			if err != nil {
				return err
			}
			s, err := core.New(cfg).OpenSearch()
			if err != nil {
				return err
			}
			defer s.Close()
			if limit <= 0 {
				limit = 10
			}
			rep := evalReport{Cases: len(cases)}
			var latencies []float64
			for _, c := range cases {
				opts := search.Options{Limit: limit}
				if c.Type != "" {
					opts.Kinds = parseKinds(c.Type)
				}
				start := time.Now()
				resp, err := s.Search(cmd.Context(), c.Query, opts)
				lat := float64(time.Since(start).Microseconds()) / 1000
				if err != nil {
					return fmt.Errorf("%s: %w", c.Query, err)
				}
				latencies = append(latencies, lat)
				rank := 0
				top := ""
				if len(resp.Results) > 0 {
					top = resp.Results[0].Path
				}
				for i, r := range resp.Results {
					if matchesAny(r.Path, c.Expect) {
						rank = i + 1
						break
					}
				}
				rep.Rows = append(rep.Rows, evalRow{
					Query: c.Query, Rank: rank, Hit: rank > 0, Top: top, LatencyMS: lat,
				})
				if rank == 1 {
					rep.Recall1++
				}
				if rank > 0 && rank <= 5 {
					rep.Recall5++
				}
				if rank > 0 && rank <= 10 {
					rep.Recall10++
				}
				if rank > 0 {
					rep.MRR += 1 / float64(rank)
				}
			}
			if len(cases) > 0 {
				n := float64(len(cases))
				rep.Recall1 /= n
				rep.Recall5 /= n
				rep.Recall10 /= n
				rep.MRR /= n
			}
			sort.Float64s(latencies)
			if len(latencies) > 0 {
				rep.P50MS = percentile(latencies, 0.50)
				rep.P95MS = percentile(latencies, 0.95)
			}
			if jsonOut {
				return printJSON(rep)
			}
			fmt.Printf("cases %d\n", rep.Cases)
			fmt.Printf("recall@1 %.3f   recall@5 %.3f   recall@10 %.3f   MRR %.3f\n", rep.Recall1, rep.Recall5, rep.Recall10, rep.MRR)
			fmt.Printf("latency  p50 %.0f ms   p95 %.0f ms\n", rep.P50MS, rep.P95MS)
			if showFails {
				fmt.Println()
				for _, r := range rep.Rows {
					if r.Hit {
						continue
					}
					fmt.Printf("MISS  %s\n      top: %s\n", r.Query, r.Top)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&queriesPath, "queries", "", "JSON file of queries and expected path substrings")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print JSON")
	cmd.Flags().IntVarP(&limit, "limit", "n", 10, "results per query")
	cmd.Flags().BoolVar(&showFails, "failures", false, "list misses")
	return cmd
}

func matchesAny(path string, needles []string) bool {
	if len(needles) == 0 {
		return false
	}
	low := strings.ToLower(path)
	for _, n := range needles {
		if strings.Contains(low, strings.ToLower(n)) {
			return true
		}
	}
	return false
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(p * float64(len(sorted)-1))
	return sorted[idx]
}
