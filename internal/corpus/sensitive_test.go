package corpus

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSensitiveAndLockedSkipped(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"notes.md":        "normal notes",
		".env":            "SECRET=x",
		"id_rsa":          "-----BEGIN OPENSSH PRIVATE KEY-----",
		"cert.pem":        "-----BEGIN CERTIFICATE-----",
		"locked.docx":     "doc",
		"~$locked.docx":   "lock",
		"config/keys.pem": "x",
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
	cfg := testCfg(root)
	got, err := Discover(context.Background(), cfg, "walk", nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range got {
		names = append(names, filepath.Base(f.Path))
	}
	for _, bad := range []string{".env", "id_rsa", "cert.pem", "locked.docx"} {
		for _, n := range names {
			if n == bad {
				t.Fatalf("%s should be skipped: %v", bad, names)
			}
		}
	}
	if len(names) != 1 || names[0] != "notes.md" {
		t.Fatalf("got %v", names)
	}
}
