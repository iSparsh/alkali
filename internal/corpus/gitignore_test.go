package corpus

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRespectsGitignore(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	if err := exec.Command("git", "-C", root, "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		".gitignore":        "ignored/\n*.log\n",
		"keep.txt":          "keep me",
		"new.txt":           "untracked and not ignored",
		"ignored/drop.md":   "drop me",
		"debug.log":         "drop log",
		"node_modules/x.js": "drop dependency",
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := exec.Command("git", "-C", root, "add", ".gitignore", "keep.txt").Run(); err != nil {
		t.Fatal(err)
	}
	cfg := testCfg(root)
	cfg.Index.RespectGitignore = true
	got, err := Discover(context.Background(), cfg, "walk", nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range got {
		names[filepath.Base(f.Path)] = true
	}
	if !names["keep.txt"] || !names["new.txt"] {
		t.Fatalf("missing allowed files: %v", names)
	}
	for _, bad := range []string{"drop.md", "debug.log", "x.js"} {
		if names[bad] {
			t.Fatalf("ignored file included: %v", names)
		}
	}
}
