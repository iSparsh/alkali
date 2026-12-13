package extract

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// structuredSample turns a large machine-shaped file into a small, diverse
// textual sample. The point is to keep names, headers, schema and a spread of
// records in the embedding, not to faithfully reproduce every row. Embedding
// unique IDs and counters retrieves poorly and costs a vector each.
func structuredSample(data []byte, ext string, maxRecords int) string {
	if maxRecords <= 0 {
		maxRecords = 32
	}
	if len(data) > 8<<20 {
		data = data[:8<<20]
	}
	switch ext {
	case ".json":
		return sampleJSON(data, maxRecords)
	case ".jsonl":
		return sampleJSONL(data, maxRecords)
	case ".csv":
		return sampleDelimited(data, ',', maxRecords)
	case ".tsv":
		return sampleDelimited(data, '\t', maxRecords)
	case ".log":
		return sampleLogs(data, 24)
	default:
		return sampleLines(string(data), maxRecords*8)
	}
}

func sampleJSON(data []byte, maxRecords int) string {
	var v any
	if err := json.Unmarshal(data, &v); err == nil {
		switch t := v.(type) {
		case []any:
			var b strings.Builder
			fmt.Fprintf(&b, "# JSON array: %d records, %d sampled\n", len(t), min(len(t), maxRecords))
			for _, i := range spread(len(t), maxRecords) {
				rec, err := json.Marshal(t[i])
				if err != nil {
					continue
				}
				b.WriteString(truncateRunes(string(rec), 1200))
				b.WriteByte('\n')
			}
			return b.String()
		case map[string]any:
			var b strings.Builder
			fmt.Fprintf(&b, "# JSON object: %d keys, %d sampled\n", len(t), min(len(t), maxRecords))
			keys := make([]string, 0, len(t))
			for k := range t {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, i := range spread(len(keys), maxRecords) {
				k := keys[i]
				val, _ := json.Marshal(t[k])
				fmt.Fprintf(&b, "%s: %s\n", k, truncateRunes(string(val), 800))
			}
			return b.String()
		default:
			rec, _ := json.Marshal(t)
			return string(rec)
		}
	}
	// Not one JSON value: likely JSON Lines or malformed.
	return sampleJSONL(data, maxRecords)
}

func sampleJSONL(data []byte, maxRecords int) string {
	lines := nonEmptyLines(string(data))
	var b strings.Builder
	fmt.Fprintf(&b, "# JSON Lines: %d lines, %d sampled\n", len(lines), min(len(lines), maxRecords))
	for _, i := range spread(len(lines), maxRecords) {
		b.WriteString(truncateRunes(lines[i], 1200))
		b.WriteByte('\n')
	}
	return b.String()
}

func sampleDelimited(data []byte, comma rune, maxRows int) string {
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = comma
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil && len(rows) == 0 {
		return sampleLines(string(data), maxRows*8)
	}
	if len(rows) == 0 {
		return ""
	}
	header := rows[0]
	body := rows[1:]
	var b strings.Builder
	fmt.Fprintf(&b, "# %s: %d rows, %d sampled\n", map[rune]string{',': "CSV", '\t': "TSV"}[comma], len(body), min(len(body), maxRows))
	b.WriteString(strings.Join(header, " | "))
	b.WriteByte('\n')
	for _, i := range spread(len(body), maxRows) {
		row := body[i]
		if len(row) > 24 {
			row = row[:24]
		}
		b.WriteString(strings.Join(row, " | "))
		b.WriteByte('\n')
	}
	return b.String()
}

var (
	logTimestamp = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`)
	logUUID      = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	logHex       = regexp.MustCompile(`\b0x[0-9a-fA-F]+\b|\b[0-9a-fA-F]{16,}\b`)
	logIP        = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`)
	logNumber    = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)
)

// sampleLogs collapses repeated log lines to templates, then keeps the most
// frequent templates with one example. This is the log equivalent of sampling
// records: it keeps the signal and drops the counters.
func sampleLogs(data []byte, maxTemplates int) string {
	lines := nonEmptyLines(string(data))
	if len(lines) > 200000 {
		lines = lines[:200000]
	}
	type tpl struct {
		example string
		count   int
	}
	counts := map[string]*tpl{}
	for _, line := range lines {
		key := normalizeLogLine(line)
		t := counts[key]
		if t == nil {
			t = &tpl{example: line}
			counts[key] = t
		}
		t.count++
	}
	list := make([]*tpl, 0, len(counts))
	for _, t := range counts {
		list = append(list, t)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].count == list[j].count {
			return list[i].example < list[j].example
		}
		return list[i].count > list[j].count
	})
	var b strings.Builder
	fmt.Fprintf(&b, "# log: %d lines, %d templates, %d sampled\n", len(lines), len(list), min(len(list), maxTemplates))
	for _, t := range list[:min(len(list), maxTemplates)] {
		fmt.Fprintf(&b, "%d× %s\n", t.count, truncateRunes(t.example, 320))
	}
	return b.String()
}

func normalizeLogLine(s string) string {
	s = logTimestamp.ReplaceAllString(s, "<ts>")
	s = logUUID.ReplaceAllString(s, "<uuid>")
	s = logHex.ReplaceAllString(s, "<hex>")
	s = logIP.ReplaceAllString(s, "<ip>")
	s = logNumber.ReplaceAllString(s, "<n>")
	return strings.Join(strings.Fields(s), " ")
}

// sampleLines keeps the first line (usually a header) and then evenly spaced
// lines up to max.
func sampleLines(s string, max int) string {
	lines := nonEmptyLines(s)
	if len(lines) <= max {
		return s
	}
	var b strings.Builder
	for _, i := range spread(len(lines), max) {
		b.WriteString(lines[i])
		b.WriteByte('\n')
	}
	return b.String()
}

// sampleChunks keeps the beginning, the end, headings and an even spread of
// the middle. It is used when a file exceeds its plan budget.
func sampleChunks(chunks []string, max int) []string {
	if max <= 0 || len(chunks) <= max {
		return chunks
	}
	keep := map[int]bool{}
	for i := 0; i < min(2, len(chunks)); i++ {
		keep[i] = true
	}
	keep[len(chunks)-1] = true
	for i, c := range chunks {
		trimmed := strings.TrimSpace(c)
		if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "##") || isHeading(trimmed) {
			keep[i] = true
		}
	}
	for _, i := range spread(len(chunks), max) {
		keep[i] = true
	}
	idxs := make([]int, 0, len(keep))
	for i := range keep {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	if len(idxs) > max {
		// Preserve the ends and thin the middle if headings pushed us over.
		idxs = append(idxs[:max/2], idxs[len(idxs)-max/2:]...)
	}
	out := make([]string, 0, len(idxs))
	for _, i := range idxs {
		if i >= 0 && i < len(chunks) {
			out = append(out, chunks[i])
		}
	}
	return out
}

func isHeading(s string) bool {
	if len(s) == 0 || len(s) > 80 {
		return false
	}
	letters := 0
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			letters++
		} else if r >= 'a' && r <= 'z' {
			return false
		}
	}
	return letters >= 4
}

func spread(n, max int) []int {
	if max <= 0 || n <= 0 {
		return nil
	}
	if n <= max {
		out := make([]int, n)
		for i := range out {
			out[i] = i
		}
		return out
	}
	out := make([]int, 0, max)
	step := float64(n-1) / float64(max-1)
	for i := 0; i < max; i++ {
		idx := int(float64(i) * step)
		if len(out) == 0 || idx != out[len(out)-1] {
			out = append(out, idx)
		}
	}
	return out
}

func nonEmptyLines(s string) []string {
	raw := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := raw[:0]
	for _, l := range raw {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

var _ = strconv.Itoa
