package index_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/index"
	"github.com/sparsh/alkali/internal/search"
	"github.com/sparsh/alkali/internal/store"
)

// fakeEmbedder returns one-hot vectors for a few keywords. It exercises the
// full pipeline (extraction, batching, storage, vector scan, fusion) without a
// GPU or the real model. Retrieval quality is deliberately not measured here;
// that is what `alkali eval` and the golden set are for.
func fakeEmbedder(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input any `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		var texts []string
		switch v := req.Input.(type) {
		case string:
			texts = []string{v}
		case []any:
			for _, item := range v {
				switch x := item.(type) {
				case string:
					texts = append(texts, x)
				case map[string]any:
					// Image/audio content part; no text.
					texts = append(texts, "")
				}
			}
		}
		type datum struct {
			Object    string    `json:"object"`
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		out := struct {
			Object string  `json:"object"`
			Data   []datum `json:"data"`
		}{Object: "list"}
		for i, text := range texts {
			v := make([]float32, 768)
			low := strings.ToLower(text)
			switch {
			case strings.Contains(low, "tax"):
				v[0] = 1
			case strings.Contains(low, "pasta"), strings.Contains(low, "recipe"):
				v[1] = 1
			case strings.Contains(low, "diffusion"):
				v[2] = 1
			case strings.Contains(low, "zebra"):
				v[3] = 1
			case text == "":
				v[4] = 1 // media
			default:
				v[5] = 1
			}
			out.Data = append(out.Data, datum{Object: "embedding", Index: i, Embedding: v})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	})
	return httptest.NewServer(mux)
}

func testConfig(t *testing.T, srv *httptest.Server) (*config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	cfg := config.Default()
	cfg.Index.Roots = []string{dir}
	cfg.Index.DataDir = filepath.Join(dir, ".alkali-data")
	cfg.Index.StateDir = filepath.Join(dir, ".state")
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, ".runtime"))
	cfg.Index.SkipHidden = true
	cfg.Index.MaxDepth = 0
	cfg.Index.OCR = false
	cfg.Candidate.Source = "walk"
	cfg.Model.Host = host
	cfg.Model.Port = port
	cfg.Model.AutoStart = false
	cfg.Model.Dim = 768
	cfg.Search.LexicalEnabled = false
	cfg.Dsearch.Binary = "__missing_dsearch__"
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	return cfg, dir
}

func TestIndexAndSearchEndToEnd(t *testing.T) {
	srv := fakeEmbedder(t)
	defer srv.Close()
	cfg, dir := testConfig(t, srv)

	files := map[string]string{
		"tax-return-2025.txt": "State of Wisconsin income tax return for tax year 2025. This is a payment confirmation.",
		"pasta.txt":           "A recipe for pasta with tomato, garlic and basil.",
		"nested/notes.md":     "Project notes about diffusion models and the final report we need to write.",
	}
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ctx := context.Background()
	stats, err := index.Run(ctx, cfg, index.Options{Source: "walk"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Indexed != 3 {
		t.Fatalf("indexed = %d, want 3", stats.Indexed)
	}
	if stats.Chunks < 3 {
		t.Fatalf("chunks = %d", stats.Chunks)
	}

	// Second run is incremental.
	stats, err = index.Run(ctx, cfg, index.Options{Source: "walk"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Indexed != 0 || stats.Skipped != 3 {
		t.Fatalf("second run indexed=%d skipped=%d", stats.Indexed, stats.Skipped)
	}

	s, err := search.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cases := []struct {
		query string
		want  string
	}{
		{"last year tax return", "tax-return-2025.txt"},
		{"pasta recipe", "pasta.txt"},
		{"diffusion final report", "nested/notes.md"},
	}
	for _, c := range cases {
		resp, err := s.Search(ctx, c.query, search.Options{Limit: 3})
		if err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		if len(resp.Results) == 0 {
			t.Fatalf("%s: no results", c.query)
		}
		if !strings.Contains(resp.Results[0].Path, c.want) {
			t.Errorf("%s: top = %s, want %s", c.query, resp.Results[0].Path, c.want)
		}
	}
}

func TestExactDuplicateChunksShareVectors(t *testing.T) {
	srv := fakeEmbedder(t)
	defer srv.Close()
	cfg, dir := testConfig(t, srv)

	body := strings.Repeat("The same boilerplate license paragraph appears in both files. ", 8)
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := index.Run(context.Background(), cfg, index.Options{Source: "walk"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Chunks < 2 {
		t.Fatalf("chunks = %d", stats.Chunks)
	}
	if stats.Reused < 1 {
		t.Fatalf("expected at least one reused vector, got %d", stats.Reused)
	}
	db, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	unique, err := db.ChunkHashCount()
	if err != nil {
		t.Fatal(err)
	}
	if unique >= stats.Chunks {
		t.Fatalf("unique=%d chunks=%d; dedup did not fire", unique, stats.Chunks)
	}
}

func TestStructuredSampleNotEveryRow(t *testing.T) {
	srv := fakeEmbedder(t)
	defer srv.Close()
	cfg, dir := testConfig(t, srv)

	var b strings.Builder
	b.WriteString("id,name,amount\n")
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(&b, "%d,item-%d,%d\n", i, i, i*7)
	}
	if err := os.WriteFile(filepath.Join(dir, "data.csv"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	stats, err := index.Run(context.Background(), cfg, index.Options{Source: "walk"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Chunks > 64 {
		t.Fatalf("CSV produced %d chunks; structured plan should sample", stats.Chunks)
	}
}
