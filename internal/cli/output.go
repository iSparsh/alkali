package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/mattn/go-isatty"

	"github.com/sparsh/alkali/internal/search"
	"github.com/sparsh/alkali/internal/store"
)

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func printResults(w io.Writer, resp *search.Response, debug bool) {
	color := isTTY(w)
	bold := func(s string) string {
		if color {
			return "\x1b[1m" + s + "\x1b[0m"
		}
		return s
	}
	dim := func(s string) string {
		if color {
			return "\x1b[2m" + s + "\x1b[0m"
		}
		return s
	}
	if debug {
		p := resp.Query
		fmt.Fprintf(w, "%s\n", dim("query      "+p.Raw))
		fmt.Fprintf(w, "%s\n", dim("semantic   "+p.EmbedText()))
		if p.Time != nil {
			fmt.Fprintf(w, "%s\n", dim(fmt.Sprintf("time       %s  [%s .. %s)", p.Time.Label,
				p.Time.Start.Format("2006-01-02"), p.Time.End.Format("2006-01-02"))))
		}
		if len(p.Kinds) > 0 || len(p.Exts) > 0 {
			fmt.Fprintf(w, "%s\n", dim("hints      kinds="+joinKinds(p.Kinds)+" ext="+strings.Join(p.Exts, ",")))
		}
	}
	if len(resp.Results) == 0 {
		fmt.Fprintf(w, "\nNo matches. Try a broader phrase, or run %s.\n", bold("alkali index"))
	} else {
		fmt.Fprintf(w, "\n%s result%s in %.0f ms\n\n", bold(fmt.Sprintf("%d", len(resp.Results))),
			plural(len(resp.Results)), resp.TookMS)
	}
	for i, r := range resp.Results {
		loc := strings.ToLower(string(r.Kind))
		if r.Ext != "" {
			loc = strings.TrimPrefix(strings.ToLower(r.Ext), ".")
		}
		meta := []string{loc, humanBytes(r.Size), r.Mtime.Format("2006-01-02")}
		if r.Page > 0 {
			meta = append(meta, fmt.Sprintf("page %d", r.Page))
		}
		if r.StartMS > 0 || r.Modality == "audio" {
			meta = append(meta, clock(r.StartMS))
		}
		fmt.Fprintf(w, "%s %s\n", bold(fmt.Sprintf("%d.", i+1)), r.Path)
		fmt.Fprintf(w, "   %s\n", dim(strings.Join(meta, " · ")))
		if r.Snippet != "" {
			fmt.Fprintf(w, "   %s\n", r.Snippet)
		}
		if debug {
			parts := []string{fmt.Sprintf("score %.5f", r.Score)}
			if r.Vector != 0 {
				parts = append(parts, fmt.Sprintf("vec %.3f", r.Vector))
			}
			if r.Lexical > 0 {
				parts = append(parts, fmt.Sprintf("keyword #%d", r.Lexical))
			}
			if r.Filename > 0 {
				parts = append(parts, fmt.Sprintf("name #%d", r.Filename))
			}
			if len(r.Reasons) > 0 {
				parts = append(parts, strings.Join(r.Reasons, ", "))
			}
			fmt.Fprintf(w, "   %s\n", dim(strings.Join(parts, " · ")))
		}
		fmt.Fprintln(w)
	}
	for _, warn := range resp.Warnings {
		fmt.Fprintf(w, "%s %s\n", dim("warning:"), warn)
	}
	if debug {
		var keys []string
		for k := range resp.Timings {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s %.1f", k, resp.Timings[k]))
		}
		fmt.Fprintf(w, "%s\n", dim("timings    "+strings.Join(parts, " · ")+" ms"))
	}
}

func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fd := f.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func clock(ms int64) string {
	d := (time.Duration(ms) * time.Millisecond).Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func joinKinds(kinds []store.Kind) string {
	var out []string
	for _, k := range kinds {
		out = append(out, string(k))
	}
	return strings.Join(out, ",")
}
