package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/core"
)

func testServer(t *testing.T) (*Server, *config.Config) {
	t.Helper()
	cfg := config.Default()
	cfg.Index.Roots = []string{t.TempDir()}
	cfg.Index.DataDir = t.TempDir()
	return New(core.New(cfg), Options{Token: "secret", Version: "test"}), cfg
}

func TestHealthIsUnauthenticated(t *testing.T) {
	s, _ := testServer(t)
	defer s.Close()
	req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["schema"] != Schema {
		t.Fatalf("schema = %v", body["schema"])
	}
}

func TestStatusRequiresToken(t *testing.T) {
	s, _ := testServer(t)
	defer s.Close()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/status", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
}

func TestSearchValidation(t *testing.T) {
	s, _ := testServer(t)
	defer s.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/search", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
}

func TestFolders(t *testing.T) {
	s, _ := testServer(t)
	defer s.Close()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "Documents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/folders?path="+dir, nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		Entries []folderEntry `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Entries) != 1 || body.Entries[0].Name != "Documents" {
		t.Fatalf("entries = %+v", body.Entries)
	}
}

func TestTokenCreateIsStable(t *testing.T) {
	cfg := config.Default()
	cfg.Index.DataDir = t.TempDir()
	cfg.Index.StateDir = t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	first, err := LoadOrCreateToken(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 64 {
		t.Fatalf("token length = %d", len(first))
	}
	second, err := LoadOrCreateToken(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("token changed between reads")
	}
	info, err := os.Stat(TokenPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
}
