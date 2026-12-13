package query

import (
	"strings"
	"testing"
	"time"
)

func FuzzParse(f *testing.F) {
	f.Add("last year tax return")
	f.Add("code: retry backoff")
	f.Add("march 2025 report pdf")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		if strings.TrimSpace(s) == "" {
			return
		}
		p := Parse(s, time.Date(2026, 12, 13, 0, 0, 0, 0, time.Local))
		if p.Semantic == "" && len(p.Phrases) == 0 && p.Expansion == "" {
			// A query made entirely of a date/type hint may legitimately be
			// empty; EmbedText falls back to Raw.
			if strings.TrimSpace(p.EmbedText()) == "" {
				t.Fatalf("empty embedding text for %q", s)
			}
		}
	})
}
