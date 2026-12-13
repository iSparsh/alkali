// Package query turns a natural-language request into a semantic string, a
// soft time window, and file-type hints. It is deliberately deterministic:
// a 10 ms regex pass beats loading a chat model for every keystroke, and it is
// debuggable when a result looks wrong.
package query

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sparsh/alkali/internal/store"
)

// Range is a half-open time window.
type Range struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Label string    `json:"label"`
}

// Contains reports whether t is in [Start, End).
func (r Range) Contains(t time.Time) bool {
	return !t.Before(r.Start) && t.Before(r.End)
}

// Parsed is the structured form of a search request.
type Parsed struct {
	Raw       string       `json:"raw"`
	Semantic  string       `json:"semantic"`
	Expansion string       `json:"expansion,omitempty"`
	Time      *Range       `json:"time,omitempty"`
	TimeText  string       `json:"time_text,omitempty"`
	Kinds     []store.Kind `json:"kinds,omitempty"`
	Exts      []string     `json:"exts,omitempty"`
	Phrases   []string     `json:"phrases,omitempty"`
	Code      bool         `json:"code,omitempty"`
}

// EmbedText is the query string actually sent to the model.
func (p Parsed) EmbedText() string {
	s := strings.TrimSpace(p.Semantic)
	if p.Expansion != "" {
		if s != "" {
			s += " "
		}
		s += p.Expansion
	}
	if s == "" {
		s = strings.TrimSpace(p.Raw)
	}
	return s
}

// LexicalText is what the keyword channel should search. It keeps the year so
// exact "2025" matches get a chance, but drops type words.
func (p Parsed) LexicalText() string {
	s := strings.TrimSpace(p.Semantic)
	if p.Expansion != "" {
		s += " " + p.Expansion
	}
	for _, ph := range p.Phrases {
		if !strings.Contains(strings.ToLower(s), strings.ToLower(ph)) {
			s += " " + ph
		}
	}
	if strings.TrimSpace(s) == "" {
		return p.Raw
	}
	return s
}

var monthNames = map[string]time.Month{
	"january": 1, "jan": 1, "february": 2, "feb": 2, "march": 3, "mar": 3,
	"april": 4, "apr": 4, "may": 5, "june": 6, "jun": 6, "july": 7, "jul": 7,
	"august": 8, "aug": 8, "september": 9, "sep": 9, "sept": 9, "october": 10,
	"oct": 10, "november": 11, "nov": 11, "december": 12, "dec": 12,
}

// Parse understands common date, type and code-search phrases. now is injected
// so tests are stable.
func Parse(raw string, now time.Time) Parsed {
	p := Parsed{Raw: raw}
	s := strings.TrimSpace(raw)
	loc := now.Location()

	// Quoted phrases first; they are exact-match hints.
	phraseRe := regexp.MustCompile(`"([^"]{2,120})"`)
	for _, m := range phraseRe.FindAllStringSubmatch(s, -1) {
		p.Phrases = append(p.Phrases, strings.TrimSpace(m[1]))
	}
	s = phraseRe.ReplaceAllString(s, " ")

	// code: prefix anywhere at the start.
	codeRe := regexp.MustCompile(`(?i)^\s*code:\s*`)
	if codeRe.MatchString(s) {
		p.Code = true
		p.Kinds = appendUniqueKind(p.Kinds, store.KindCode)
		s = codeRe.ReplaceAllString(s, "")
	}

	s = parseKinds(&p, s)
	s = parseTime(&p, s, now, loc)
	s = parseBareYears(&p, s, now, loc)

	p.Semantic = strings.Join(strings.Fields(s), " ")
	if p.Semantic == "" {
		p.Semantic = strings.Join(p.Phrases, " ")
	}
	return p
}

func parseKinds(p *Parsed, s string) string {
	type rule struct {
		re    *regexp.Regexp
		kinds []store.Kind
		exts  []string
	}
	rules := []rule{
		{regexp.MustCompile(`(?i)\b(pdf|pdfs)\b`), []store.Kind{store.KindPDF}, []string{".pdf"}},
		{regexp.MustCompile(`(?i)\b(screenshot|screenshots|screen shot|screen shots)\b`), []store.Kind{store.KindImage}, []string{".png", ".jpg", ".jpeg"}},
		{regexp.MustCompile(`(?i)\b(photo|photos|picture|pictures|image|images)\b`), []store.Kind{store.KindImage}, nil},
		{regexp.MustCompile(`(?i)\b(video|videos|clip|clips|movie|movies)\b`), []store.Kind{store.KindVideo}, nil},
		{regexp.MustCompile(`(?i)\b(audio|recording|recordings|podcast|podcasts|voice memo|voice memos)\b`), []store.Kind{store.KindAudio}, nil},
		{regexp.MustCompile(`(?i)\b(spreadsheet|spreadsheets|excel|xlsx|csv|sheet)\b`), []store.Kind{store.KindSheet}, []string{".xlsx", ".xls", ".csv", ".ods"}},
		{regexp.MustCompile(`(?i)\b(slide|slides|presentation|presentations|deck|decks|pptx|powerpoint)\b`), []store.Kind{store.KindSlide}, []string{".pptx", ".ppt", ".odp"}},
		{regexp.MustCompile(`(?i)\b(word doc|word document|docx|document|documents)\b`), []store.Kind{store.KindDoc}, []string{".docx", ".doc", ".odt", ".pdf"}},
		{regexp.MustCompile(`(?i)\b(code|source code|repo|repository|function|functions)\b`), []store.Kind{store.KindCode}, nil},
		{regexp.MustCompile(`(?i)\b(note|notes|markdown|text file|txt)\b`), []store.Kind{store.KindText}, nil},
	}
	for _, r := range rules {
		if r.re.MatchString(s) {
			p.Kinds = appendUniqueKind(p.Kinds, r.kinds...)
			p.Exts = appendUniqueString(p.Exts, r.exts...)
			// Keep the word when it is part of the content ("tax document"),
			// drop only explicit format names.
			if r.exts != nil || strings.Contains(r.re.String(), "pdf|pdfs") {
				s = r.re.ReplaceAllString(s, " ")
			}
		}
	}
	// Explicit extension filters.
	extRe := regexp.MustCompile(`(?i)\bext(?:ension)?:\.?([a-z0-9]{1,8})\b`)
	for _, m := range extRe.FindAllStringSubmatch(s, -1) {
		p.Exts = appendUniqueString(p.Exts, "."+strings.ToLower(m[1]))
	}
	s = extRe.ReplaceAllString(s, " ")
	return s
}

func parseTime(p *Parsed, s string, now time.Time, loc *time.Location) string {
	y, m, d := now.Date()
	startOfDay := time.Date(y, m, d, 0, 0, 0, 0, loc)
	thisYear := time.Date(y, 1, 1, 0, 0, 0, 0, loc)

	type rule struct {
		re  *regexp.Regexp
		run func(m []string) (Range, string)
	}
	rules := []rule{
		{regexp.MustCompile(`(?i)\b(last|previous|past) year\b`), func(_ []string) (Range, string) {
			start := thisYear.AddDate(-1, 0, 0)
			return Range{start, thisYear, "last year"}, strconv.Itoa(start.Year())
		}},
		{regexp.MustCompile(`(?i)\bthis year\b`), func(_ []string) (Range, string) {
			return Range{thisYear, thisYear.AddDate(1, 0, 0), "this year"}, strconv.Itoa(y)
		}},
		{regexp.MustCompile(`(?i)\b(last|previous|past) month\b`), func(_ []string) (Range, string) {
			start := time.Date(y, m, 1, 0, 0, 0, 0, loc).AddDate(0, -1, 0)
			return Range{start, start.AddDate(0, 1, 0), "last month"}, monthYear(start)
		}},
		{regexp.MustCompile(`(?i)\bthis month\b`), func(_ []string) (Range, string) {
			start := time.Date(y, m, 1, 0, 0, 0, 0, loc)
			return Range{start, start.AddDate(0, 1, 0), "this month"}, monthYear(start)
		}},
		{regexp.MustCompile(`(?i)\b(last|previous|past) week\b`), func(_ []string) (Range, string) {
			start := startOfDay.AddDate(0, 0, -7)
			return Range{start, startOfDay, "last week"}, ""
		},
		},
		{regexp.MustCompile(`(?i)\bthis week\b`), func(_ []string) (Range, string) {
			weekday := (int(now.Weekday()) + 6) % 7
			start := startOfDay.AddDate(0, 0, -weekday)
			return Range{start, start.AddDate(0, 0, 7), "this week"}, ""
		},
		},
		{regexp.MustCompile(`(?i)\byesterday\b`), func(_ []string) (Range, string) {
			start := startOfDay.AddDate(0, 0, -1)
			return Range{start, startOfDay, "yesterday"}, start.Format("2006-01-02")
		},
		},
		{regexp.MustCompile(`(?i)\btoday\b`), func(_ []string) (Range, string) {
			return Range{startOfDay, startOfDay.AddDate(0, 0, 1), "today"}, startOfDay.Format("2006-01-02")
		},
		},
		{regexp.MustCompile(`(?i)\b(?:in|during|from)\s+(20\d{2}|19\d{2})\b`), func(m []string) (Range, string) {
			yy, _ := strconv.Atoi(m[1])
			start := time.Date(yy, 1, 1, 0, 0, 0, 0, loc)
			return Range{start, start.AddDate(1, 0, 0), m[1]}, m[1]
		},
		},
		{regexp.MustCompile(`(?i)\bq([1-4])\s*(20\d{2})\b`), func(m []string) (Range, string) {
			q, _ := strconv.Atoi(m[1])
			yy, _ := strconv.Atoi(m[2])
			start := time.Date(yy, time.Month((q-1)*3+1), 1, 0, 0, 0, 0, loc)
			return Range{start, start.AddDate(0, 3, 0), "Q" + m[1] + " " + m[2]}, m[2]
		},
		},
		{regexp.MustCompile(`(?i)\b(january|jan|february|feb|march|mar|april|apr|may|june|jun|july|jul|august|aug|september|sept|sep|october|oct|november|nov|december|dec)\s+(20\d{2})\b`), func(m []string) (Range, string) {
			mo := monthNames[strings.ToLower(m[1])]
			yy, _ := strconv.Atoi(m[2])
			start := time.Date(yy, mo, 1, 0, 0, 0, 0, loc)
			return Range{start, start.AddDate(0, 1, 0), m[1] + " " + m[2]}, m[1] + " " + m[2]
		},
		},
		{regexp.MustCompile(`(?i)\b(?:last|past|previous)\s+(\d{1,2})\s+(day|days|week|weeks|month|months|year|years)\b`), func(m []string) (Range, string) {
			n, _ := strconv.Atoi(m[1])
			unit := strings.TrimSuffix(strings.ToLower(m[2]), "s")
			end := now
			start := end
			switch unit {
			case "day":
				start = end.AddDate(0, 0, -n)
			case "week":
				start = end.AddDate(0, 0, -7*n)
			case "month":
				start = end.AddDate(0, -n, 0)
			case "year":
				start = end.AddDate(-n, 0, 0)
			}
			return Range{start, end.Add(time.Second), "past " + m[1] + " " + m[2]}, ""
		},
		},
	}
	for _, r := range rules {
		if m := r.re.FindStringSubmatch(s); m != nil {
			rg, exp := r.run(m)
			p.Time = &rg
			p.TimeText = rg.Label
			p.Expansion = exp
			s = r.re.ReplaceAllString(s, " ")
			break
		}
	}
	return s
}

func parseBareYears(p *Parsed, s string, now time.Time, loc *time.Location) string {
	if p.Time != nil {
		return s
	}
	re := regexp.MustCompile(`\b(20\d{2}|19\d{2})\b`)
	if m := re.FindStringSubmatch(s); m != nil {
		yy, _ := strconv.Atoi(m[1])
		// Future years are more likely invoice/version numbers than dates.
		if yy >= 1990 && yy <= now.Year()+1 {
			start := time.Date(yy, 1, 1, 0, 0, 0, 0, loc)
			p.Time = &Range{start, start.AddDate(1, 0, 0), m[1]}
			p.TimeText = m[1]
			p.Expansion = m[1]
			s = re.ReplaceAllString(s, " ")
		}
	}
	return s
}

func monthYear(t time.Time) string { return t.Format("January 2006") }

func appendUniqueKind(dst []store.Kind, add ...store.Kind) []store.Kind {
	for _, k := range add {
		found := false
		for _, d := range dst {
			if d == k {
				found = true
				break
			}
		}
		if !found {
			dst = append(dst, k)
		}
	}
	return dst
}

func appendUniqueString(dst []string, add ...string) []string {
	for _, s := range add {
		found := false
		for _, d := range dst {
			if d == s {
				found = true
				break
			}
		}
		if !found {
			dst = append(dst, s)
		}
	}
	return dst
}
