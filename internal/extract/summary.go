package extract

import (
	"sort"
	"strings"
	"unicode"
)

// Summarize builds an extractive, deterministic document card: title,
// headings, opening sentences and frequent meaningful terms. It is not an LLM
// summary; it is fast, local, and stable across runs, and it exists so a
// long document still has one vector that describes the whole file.
func Summarize(title, text string, maxChars int) string {
	if maxChars <= 0 {
		maxChars = 500
	}
	text = normalizeText(text)
	var b strings.Builder
	b.WriteString("Summary — ")
	if title != "" {
		b.WriteString(title)
	} else {
		b.WriteString("untitled document")
	}
	if heads := headingLines(text, 6); len(heads) > 0 {
		b.WriteString(". Sections: ")
		b.WriteString(strings.Join(heads, " · "))
	}
	if opening := firstSentences(text, 2, 360); opening != "" {
		b.WriteString(". Opening: ")
		b.WriteString(opening)
	}
	if kws := topKeywords(text, 12); len(kws) > 0 {
		b.WriteString(". Key terms: ")
		b.WriteString(strings.Join(kws, ", "))
	}
	return truncateRunes(b.String(), maxChars)
}

func summaryFromChunks(title string, chunks []string, maxChars int) string {
	if len(chunks) == 0 {
		return Summarize(title, "", maxChars)
	}
	var b strings.Builder
	for i := 0; i < len(chunks) && i < 2; i++ {
		b.WriteString(chunks[i])
		b.WriteByte('\n')
	}
	return Summarize(title, b.String(), maxChars)
}

func headingLines(text string, max int) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || len(line) > 100 {
			continue
		}
		isHead := strings.HasPrefix(line, "#") || strings.HasSuffix(line, ":") || isShortCaps(line)
		if !isHead {
			continue
		}
		line = strings.TrimLeft(line, "# ")
		line = strings.TrimSuffix(line, ":")
		if line == "" || seen[strings.ToLower(line)] {
			continue
		}
		seen[strings.ToLower(line)] = true
		out = append(out, line)
		if len(out) >= max {
			break
		}
	}
	return out
}

func isShortCaps(s string) bool {
	if len(s) < 4 || len(s) > 60 {
		return false
	}
	letters, upper := 0, 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			letters++
			if unicode.IsUpper(r) {
				upper++
			}
		}
	}
	return letters >= 4 && upper*10 >= letters*8
}

func firstSentences(text string, n, maxChars int) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	var out []string
	start := 0
	count := 0
	for i := 0; i < len(text) && count < n; i++ {
		if text[i] == '.' || text[i] == '!' || text[i] == '?' {
			if i+1 < len(text) && text[i+1] == ' ' {
				out = append(out, strings.TrimSpace(text[start:i+1]))
				start = i + 2
				count++
				i++
			}
		}
	}
	if len(out) == 0 {
		return truncateRunes(text, maxChars)
	}
	return truncateRunes(strings.Join(out, " "), maxChars)
}

var summaryStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "that": true,
	"this": true, "from": true, "have": true, "has": true, "are": true,
	"was": true, "were": true, "will": true, "would": true, "could": true,
	"should": true, "which": true, "there": true, "their": true, "they": true,
	"into": true, "about": true, "your": true, "you": true, "our": true,
	"not": true, "but": true, "all": true, "any": true, "can": true,
	"more": true, "than": true, "then": true, "when": true, "what": true,
	"where": true, "who": true, "how": true, "also": true, "such": true,
}

func topKeywords(text string, max int) []string {
	text = strings.ToLower(text)
	counts := map[string]int{}
	start := -1
	flush := func(end int) {
		if start < 0 || end-start < 4 {
			start = -1
			return
		}
		w := text[start:end]
		if summaryStopwords[w] {
			start = -1
			return
		}
		counts[w]++
		start = -1
	}
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
	}
	flush(len(text))
	type kw struct {
		word  string
		score int
	}
	list := make([]kw, 0, len(counts))
	for w, n := range counts {
		list = append(list, kw{w, n * (len(w) + 2)})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score == list[j].score {
			return list[i].word < list[j].word
		}
		return list[i].score > list[j].score
	})
	out := make([]string, 0, max)
	for _, k := range list {
		if len(out) >= max {
			break
		}
		out = append(out, k.word)
	}
	return out
}
