package query

import (
	"testing"
	"time"

	"github.com/sparsh/alkali/internal/store"
)

func TestParseLastYear(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.Local)
	p := Parse("last year tax return", now)
	if p.Semantic != "tax return" {
		t.Fatalf("semantic = %q, want %q", p.Semantic, "tax return")
	}
	if p.Expansion != "2025" {
		t.Fatalf("expansion = %q, want 2025", p.Expansion)
	}
	if p.Time == nil {
		t.Fatal("time range missing")
	}
	if got := p.Time.Start.Format("2006-01-02"); got != "2025-01-01" {
		t.Fatalf("start = %s", got)
	}
	if got := p.Time.End.Format("2006-01-02"); got != "2026-01-01" {
		t.Fatalf("end = %s", got)
	}
	if got := p.EmbedText(); got != "tax return 2025" {
		t.Fatalf("embed text = %q", got)
	}
}

func TestParsePlain(t *testing.T) {
	p := Parse("diffusion final report", time.Now())
	if p.Time != nil || p.Expansion != "" {
		t.Fatalf("unexpected time: %+v", p)
	}
	if p.Semantic != "diffusion final report" {
		t.Fatalf("semantic = %q", p.Semantic)
	}
}

func TestParseTypesAndCode(t *testing.T) {
	p := Parse("code: retry a failed call with backoff", time.Now())
	if !p.Code {
		t.Fatal("expected code mode")
	}
	if len(p.Kinds) != 1 || p.Kinds[0] != store.KindCode {
		t.Fatalf("kinds = %v", p.Kinds)
	}
	if p.Semantic != "retry a failed call with backoff" {
		t.Fatalf("semantic = %q", p.Semantic)
	}

	p = Parse("tax return pdf", time.Now())
	if len(p.Exts) != 1 || p.Exts[0] != ".pdf" {
		t.Fatalf("exts = %v", p.Exts)
	}
	if p.Semantic != "tax return" {
		t.Fatalf("semantic = %q", p.Semantic)
	}
}

func TestParseBareYearAndMonth(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.Local)
	p := Parse("march 2025 report", now)
	if p.Time == nil || p.Time.Start.Month() != time.March || p.Time.Start.Year() != 2025 {
		t.Fatalf("time = %+v", p.Time)
	}
	if p.Semantic != "report" || p.Expansion != "march 2025" {
		t.Fatalf("semantic=%q expansion=%q", p.Semantic, p.Expansion)
	}

	p = Parse("budget 2024", now)
	if p.Time == nil || p.Time.Start.Year() != 2024 {
		t.Fatalf("time = %+v", p.Time)
	}
	if p.Semantic != "budget" || p.Expansion != "2024" {
		t.Fatalf("semantic=%q expansion=%q", p.Semantic, p.Expansion)
	}
}

func TestParseRelativeDays(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local)
	p := Parse("screenshots from the last 30 days", now)
	if p.Time == nil {
		t.Fatal("time missing")
	}
	days := p.Time.End.Sub(p.Time.Start).Hours() / 24
	if days < 29.9 || days > 30.1 {
		t.Fatalf("range = %.2f days", days)
	}
	if p.Semantic != "from the" {
		t.Fatalf("semantic = %q", p.Semantic)
	}
}

func TestParsePhrase(t *testing.T) {
	p := Parse(`find "payment declined" error`, time.Now())
	if len(p.Phrases) != 1 || p.Phrases[0] != "payment declined" {
		t.Fatalf("phrases = %v", p.Phrases)
	}
}
