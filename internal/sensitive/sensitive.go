// Package sensitive decides which files must never enter the semantic index:
// credentials, key material, signature blobs, password stores and lock files.
package sensitive

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// IsPath reports whether a path or filename is sensitive by name/location.
// This is checked before content is read.
func IsPath(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	low := strings.ToLower(path)

	if base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".env") {
		return true
	}
	switch base {
	case ".netrc", ".npmrc", ".pypirc", ".git-credentials", ".htpasswd", ".envrc",
		"credentials", "secrets", "passwords", "wallet.dat", "kubeconfig",
		"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "authorized_keys", "known_hosts",
		"credentials.db", "login.keychain", "login.keychain-db":
		return true
	}
	for _, suffix := range []string{
		".pem", ".key", ".p12", ".pfx", ".jks", ".keystore",
		".gpg", ".pgp", ".asc", ".sig", ".p7s", ".p7m", ".der",
		".kdbx", ".ovpn", ".mobileconfig", ".1pux", ".age", ".enc",
		".kubeconfig", ".tfstate", ".tfstate.backup",
	} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	if strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") ||
		strings.HasPrefix(base, "service-account") || strings.HasPrefix(base, "gcp-service-account") {
		return true
	}
	for _, part := range []string{
		"/.ssh/", "/.gnupg/", "/.aws/", "/.azure/", "/.kube/", "/.docker/",
		"/.config/gcloud/", "/.config/gh/", "/secrets/", "/private-keys/",
		"/wallets/", "/.password-store/",
	} {
		if strings.Contains(low, part) {
			return true
		}
	}
	return false
}

// IsLocked reports whether a file is a lock marker or has a sibling lock file
// from an office suite. It does not take OS-level advisory locks.
func IsLocked(path string) bool {
	base := filepath.Base(path)
	low := strings.ToLower(base)
	if strings.HasPrefix(base, "~$") || strings.HasPrefix(low, ".~lock.") {
		return true
	}
	for _, suffix := range []string{".lock", ".lck", ".swp", ".swo", ".swn"} {
		if strings.HasSuffix(low, suffix) {
			return true
		}
	}
	dir := filepath.Dir(path)
	for _, sibling := range []string{
		filepath.Join(dir, "~$"+base),
		filepath.Join(dir, ".~lock."+base+"#"),
	} {
		if _, err := os.Stat(sibling); err == nil {
			return true
		}
	}
	return false
}

var secretAssignment = regexp.MustCompile(`(?i)(password|passwd|secret|api[_-]?key|access[_-]?token|client[_-]?secret|private[_-]?key)\s*[:=]\s*["'][^"']{8,}`)

// ContentSensitive inspects a small head of a text-like file. It catches key
// material that was renamed to an innocent extension.
func ContentSensitive(head []byte) bool {
	if len(head) == 0 {
		return false
	}
	if !utf8.Valid(head) {
		head = bytes.ToValidUTF8(head, nil)
	}
	low := bytes.ToLower(head)
	for _, marker := range [][]byte{
		[]byte("begin rsa private key"),
		[]byte("begin dsa private key"),
		[]byte("begin ec private key"),
		[]byte("begin openssh private key"),
		[]byte("begin pgp private key"),
		[]byte("begin private key"),
		[]byte("aws_secret_access_key"),
		[]byte("client_secret"),
		[]byte("private_key"),
	} {
		if bytes.Contains(low, marker) {
			return true
		}
	}
	return secretAssignment.Match(head)
}

// FileContentSensitive reads up to 16 KiB and applies ContentSensitive.
func FileContentSensitive(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 16<<10)
	n, _ := f.Read(buf)
	return ContentSensitive(buf[:n])
}
