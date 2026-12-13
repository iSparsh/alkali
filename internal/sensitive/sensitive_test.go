package sensitive

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPath(t *testing.T) {
	yes := []string{
		"/home/u/.env", "/home/u/.env.local", "/home/u/.ssh/id_rsa",
		"/home/u/.aws/credentials", "/home/u/cert.pem", "/home/u/server.key",
		"/home/u/release.sig", "/home/u/release.asc", "/home/u/vault.kdbx",
		"/home/u/profile.ovpn", "/home/u/wallet.dat", "/home/u/.netrc",
	}
	for _, p := range yes {
		if !IsPath(p) {
			t.Errorf("expected sensitive: %s", p)
		}
	}
	no := []string{"/home/u/notes.md", "/home/u/main.go", "/home/u/photo.jpg", "/home/u/readme.txt"}
	for _, p := range no {
		if IsPath(p) {
			t.Errorf("unexpected sensitive: %s", p)
		}
	}
}

func TestContent(t *testing.T) {
	if !ContentSensitive([]byte("-----BEGIN OPENSSH PRIVATE KEY-----\nabc")) {
		t.Fatal("private key not detected")
	}
	if !ContentSensitive([]byte(`AWS_SECRET_ACCESS_KEY="abcdefghijklmnop"`)) {
		t.Fatal("aws secret not detected")
	}
	if ContentSensitive([]byte("This document explains tax returns and refunds.")) {
		t.Fatal("prose flagged")
	}
}

func TestLocked(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "report.docx")
	if err := os.WriteFile(doc, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsLocked(doc) {
		t.Fatal("unlocked file flagged")
	}
	lock := filepath.Join(dir, "~$report.docx")
	if err := os.WriteFile(lock, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsLocked(doc) {
		t.Fatal("sibling office lock not detected")
	}
	if !IsLocked(filepath.Join(dir, "foo.swp")) {
		t.Fatal("swap file not detected")
	}
}
