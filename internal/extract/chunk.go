package extract

import (
	"strings"
	"unicode/utf8"
)

// ChunkText splits s into overlapping windows of at most max runes, preferring
// paragraph, line, then sentence boundaries. It never splits a rune.
func ChunkText(s string, max, overlap int) []string {
	s = normalizeText(s)
	if strings.TrimSpace(s) == "" {
		return nil
	}
	r := []rune(s)
	if len(r) <= max {
		return []string{strings.TrimSpace(s)}
	}
	if max < 64 {
		max = 64
	}
	if overlap < 0 || overlap >= max {
		overlap = max / 6
	}
	var out []string
	for start := 0; start < len(r); {
		end := start + max
		if end >= len(r) {
			out = append(out, strings.TrimSpace(string(r[start:])))
			break
		}
		cut := bestCut(r, start, end, max)
		if cut <= start {
			cut = end
		}
		if cut > end {
			// A two-rune separator found at the boundary must not push the
			// chunk past max.
			cut = end
		}
		chunk := strings.TrimSpace(string(r[start:cut]))
		if chunk != "" {
			out = append(out, chunk)
		}
		next := cut - overlap
		if next <= start {
			next = cut
		}
		start = next
	}
	return out
}

func bestCut(r []rune, start, end, max int) int {
	// Search backwards up to 35% of the window for a natural break.
	lo := end - max/3
	if lo < start+max/2 {
		lo = start + max/2
	}
	for _, sep := range [][]rune{{'\n', '\n'}, {'\n'}, {'.', ' '}, {'!', ' '}, {'?', ' '}, {';', ' '}, {',', ' '}} {
		for i := end; i >= lo; i-- {
			if i < len(r) && matchAt(r, i, sep) {
				return i + len(sep)
			}
		}
	}
	// Last resort: whitespace.
	for i := end; i >= lo; i-- {
		if i < len(r) && (r[i] == ' ' || r[i] == '\t') {
			return i
		}
	}
	return end
}

func matchAt(r []rune, i int, sep []rune) bool {
	if i+len(sep) > len(r) {
		return false
	}
	for j := range sep {
		if r[i+j] != sep[j] {
			return false
		}
	}
	return true
}

// ChunkCode splits source by lines, keeping a small overlap so a function
// signature and its body usually stay together.
func ChunkCode(s string, linesPer, overlap int) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	if linesPer <= 0 {
		linesPer = 80
	}
	if overlap < 0 || overlap >= linesPer {
		overlap = linesPer / 8
	}
	if len(lines) <= linesPer {
		return []string{strings.TrimSpace(s)}
	}
	var out []string
	for start := 0; start < len(lines); {
		end := min(start+linesPer, len(lines))
		chunk := strings.TrimSpace(strings.Join(lines[start:end], "\n"))
		if chunk != "" {
			// Minified/generated files can have lines far beyond the model's
			// context; split those by characters as a second pass.
			if utf8.RuneCountInString(chunk) > maxCodeChars {
				out = append(out, ChunkText(chunk, maxCodeChars, maxCodeChars/8)...)
			} else {
				out = append(out, chunk)
			}
		}
		if end == len(lines) {
			break
		}
		start = end - overlap
		if start <= 0 {
			start = end
		}
	}
	return out
}

const maxCodeChars = 6000

// normalizeText strips control characters and collapses runs of blank lines.
func normalizeText(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, " ")
	}
	var b strings.Builder
	b.Grow(len(s))
	blank := 0
	for _, r := range s {
		switch {
		case r == '\r':
			continue
		case r == '\n':
			blank++
			if blank <= 2 {
				b.WriteRune(r)
			}
		case r == '\t':
			b.WriteByte(' ')
		case r < 0x20:
			b.WriteByte(' ')
		default:
			blank = 0
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Truncate shortens s to at most n runes for display.
func Truncate(s string, n int) string {
	s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
