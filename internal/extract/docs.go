package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/store"
	"github.com/sparsh/alkali/internal/util"
)

func extractDocument(ctx context.Context, src Source, cfg *config.Config, sink Sink) error {
	switch src.Ext {
	case ".docx":
		return extractZippedText(src, cfg, sink, "word/document.xml", ".docx")
	case ".odt", ".odp", ".ods", ".epub":
		return extractOpenDocument(ctx, src, cfg, sink)
	case ".rtf":
		b, err := os.ReadFile(src.Path)
		if err != nil {
			return err
		}
		return emitChunks(src, cfg, stripRTF(string(b)), 0, sink)
	case ".doc":
		if util.HasBinary("antiword") {
			b, err := util.RunLimited(ctx, 0, "antiword", src.Path)
			if err == nil && len(b) > 0 {
				return emitChunks(src, cfg, string(b), 0, sink)
			}
		}
		return emitNameOnly(src, sink)
	}
	return emitNameOnly(src, sink)
}

func extractZippedText(src Source, cfg *config.Config, sink Sink, member, kind string) error {
	z, err := zip.OpenReader(src.Path)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != member {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(rc, cfg.Index.MaxFileBytes))
		rc.Close()
		if err != nil {
			return err
		}
		return emitChunks(src, cfg, xmlToText(b), 0, sink)
	}
	return emitNameOnly(src, sink)
}

// xmlToText extracts visible text from OOXML/ODF. It keeps paragraph and cell
// boundaries and ignores everything else.
func xmlToText(b []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(b))
	var out strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p", "h", "row", "tr", "table-row", "list-item":
				out.WriteByte('\n')
			case "tab":
				out.WriteByte('\t')
			case "br", "line-break":
				out.WriteByte('\n')
			case "cell", "tc", "td":
				out.WriteString(" | ")
			}
		case xml.CharData:
			out.Write(t)
		}
	}
	return out.String()
}

func extractOpenDocument(ctx context.Context, src Source, cfg *config.Config, sink Sink) error {
	_ = ctx
	if src.Ext == ".epub" {
		return extractEPUB(src, cfg, sink)
	}
	z, err := zip.OpenReader(src.Path)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != "content.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(rc, cfg.Index.MaxFileBytes))
		rc.Close()
		if err != nil {
			return err
		}
		return emitChunks(src, cfg, xmlToText(b), 0, sink)
	}
	return emitNameOnly(src, sink)
}

func extractEPUB(src Source, cfg *config.Config, sink Sink) error {
	z, err := zip.OpenReader(src.Path)
	if err != nil {
		return err
	}
	defer z.Close()
	names := make([]string, 0, len(z.File))
	for _, f := range z.File {
		l := strings.ToLower(f.Name)
		if strings.HasSuffix(l, ".xhtml") || strings.HasSuffix(l, ".html") || strings.HasSuffix(l, ".htm") {
			names = append(names, f.Name)
		}
	}
	sort.Strings(names)
	var all strings.Builder
	for _, name := range names {
		for _, f := range z.File {
			if f.Name != name {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				continue
			}
			b, err := io.ReadAll(io.LimitReader(rc, 4<<20))
			rc.Close()
			if err == nil {
				all.WriteString(stripHTML(string(b)))
				all.WriteString("\n\n")
			}
		}
	}
	return emitChunks(src, cfg, all.String(), 0, sink)
}

func extractSlides(ctx context.Context, src Source, cfg *config.Config, sink Sink) error {
	_ = ctx
	z, err := zip.OpenReader(src.Path)
	if err != nil {
		return err
	}
	defer z.Close()
	type slide struct {
		n    int
		name string
	}
	var slides []slide
	for _, f := range z.File {
		base := filepath.Base(f.Name)
		if !strings.HasPrefix(base, "slide") || !strings.HasSuffix(base, ".xml") {
			continue
		}
		if strings.Contains(f.Name, "/slides/") {
			numStr := strings.TrimSuffix(strings.TrimPrefix(base, "slide"), ".xml")
			n, err := strconv.Atoi(numStr)
			if err == nil {
				slides = append(slides, slide{n: n, name: f.Name})
			}
		}
	}
	sort.Slice(slides, func(i, j int) bool { return slides[i].n < slides[j].n })
	if len(slides) == 0 {
		return emitNameOnly(src, sink)
	}
	for _, s := range slides {
		for _, f := range z.File {
			if f.Name != s.name {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				continue
			}
			b, err := io.ReadAll(io.LimitReader(rc, 8<<20))
			rc.Close()
			if err != nil {
				continue
			}
			text := xmlToText(b)
			// Notes are where presenters put the useful prose.
			notes := fmt.Sprintf("ppt/notesSlides/notesSlide%d.xml", s.n)
			for _, nf := range z.File {
				if nf.Name != notes {
					continue
				}
				nrc, err := nf.Open()
				if err != nil {
					continue
				}
				nb, err := io.ReadAll(io.LimitReader(nrc, 2<<20))
				nrc.Close()
				if err == nil {
					text += "\n" + xmlToText(nb)
				}
			}
			if err := emitChunks(src, cfg, text, s.n, sink); err != nil {
				return err
			}
		}
	}
	return nil
}

func extractSheet(ctx context.Context, src Source, plan Plan, cfg *config.Config, sink Sink) error {
	switch src.Ext {
	case ".csv", ".tsv":
		b, err := os.ReadFile(src.Path)
		if err != nil {
			return err
		}
		return emitChunksBudgetText(src, cfg, structuredSample(b, src.Ext, 40), 0, effectiveBudget(plan, cfg), sink)
	case ".xlsx":
		return extractXLSX(src, plan, cfg, sink)
	case ".ods":
		return extractOpenDocumentSheet(src, plan, cfg, sink)
	case ".xls":
		if util.HasBinary("catdoc") {
			b, err := util.RunLimited(ctx, 0, "catdoc", src.Path)
			if err == nil && len(b) > 0 {
				return emitChunksBudgetText(src, cfg, sampleLines(string(b), 200), 0, effectiveBudget(plan, cfg), sink)
			}
		}
		return emitNameOnly(src, sink)
	}
	return emitNameOnly(src, sink)
}

func extractOpenDocumentSheet(src Source, plan Plan, cfg *config.Config, sink Sink) error {
	z, err := zip.OpenReader(src.Path)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != "content.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(rc, cfg.Index.MaxFileBytes))
		rc.Close()
		if err != nil {
			return err
		}
		return emitChunksBudgetText(src, cfg, sampleLines(xmlToText(b), 200), 0, effectiveBudget(plan, cfg), sink)
	}
	return emitNameOnly(src, sink)
}

func extractXLSX(src Source, plan Plan, cfg *config.Config, sink Sink) error {
	z, err := zip.OpenReader(src.Path)
	if err != nil {
		return err
	}
	defer z.Close()

	shared := xlsxSharedStrings(z)
	sheets := xlsxSheets(z)
	if len(sheets) == 0 {
		return emitNameOnly(src, sink)
	}
	remaining := effectiveBudget(plan, cfg)
	for idx, sh := range sheets {
		if remaining <= 0 {
			break
		}
		text := sampleLines(xlsxSheetText(z, sh.target, shared), 200)
		if strings.TrimSpace(text) == "" {
			continue
		}
		n, err := emitChunksBudget(src, cfg, "Sheet: "+sh.name+"\n"+text, idx+1, remaining, sink)
		if err != nil {
			return err
		}
		remaining -= n
	}
	return nil
}

type xlsxSheet struct {
	name   string
	target string
}

func xlsxSharedStrings(z *zip.ReadCloser) []string {
	b := zipMember(z, "xl/sharedStrings.xml")
	if b == nil {
		return nil
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	var out []string
	var cur strings.Builder
	inSI := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				// text node follows
			}
		case xml.CharData:
			if inSI {
				cur.Write(t)
			}
		case xml.EndElement:
			if t.Name.Local == "si" && inSI {
				out = append(out, cur.String())
				inSI = false
			}
		}
	}
	return out
}

func xlsxSheets(z *zip.ReadCloser) []xlsxSheet {
	b := zipMember(z, "xl/workbook.xml")
	if b == nil {
		return nil
	}
	rels := map[string]string{}
	if rb := zipMember(z, "xl/_rels/workbook.xml.rels"); rb != nil {
		dec := xml.NewDecoder(bytes.NewReader(rb))
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Relationship" {
				var id, target string
				for _, a := range se.Attr {
					switch a.Name.Local {
					case "Id":
						id = a.Value
					case "Target":
						target = a.Value
					}
				}
				if id != "" {
					target = strings.TrimPrefix(target, "/xl/")
					target = strings.TrimPrefix(target, "xl/")
					if !strings.HasPrefix(target, "xl/") {
						target = "xl/" + target
					}
					rels[id] = target
				}
			}
		}
	}
	var out []xlsxSheet
	dec := xml.NewDecoder(bytes.NewReader(b))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "sheet" {
			continue
		}
		var name, rid string
		for _, a := range se.Attr {
			switch a.Name.Local {
			case "name":
				name = a.Value
			case "id":
				rid = a.Value
			}
		}
		target := rels[rid]
		if target == "" {
			target = fmt.Sprintf("xl/worksheets/sheet%d.xml", len(out)+1)
		}
		out = append(out, xlsxSheet{name: name, target: target})
	}
	return out
}

func xlsxSheetText(z *zip.ReadCloser, target string, shared []string) string {
	b := zipMember(z, target)
	if b == nil {
		return ""
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	var out strings.Builder
	var row strings.Builder
	col := 0
	inCell := false
	inValue := false
	inInline := false
	cellType := ""
	var cell strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row.Reset()
				col = 0
			case "c":
				inCell = true
				cell.Reset()
				cellType = ""
				for _, a := range t.Attr {
					if a.Name.Local == "t" {
						cellType = a.Value
					}
				}
			case "v":
				if inCell {
					inValue = true
				}
			case "is":
				if inCell {
					inInline = true
				}
			}
		case xml.CharData:
			if inCell && (inValue || inInline) {
				cell.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inValue = false
			case "is":
				inInline = false
			case "c":
				if inCell {
					val := cell.String()
					if cellType == "s" {
						if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n >= 0 && n < len(shared) {
							val = shared[n]
						}
					}
					if strings.TrimSpace(val) != "" {
						if col > 0 {
							row.WriteByte('\t')
						}
						row.WriteString(strings.TrimSpace(val))
						col++
					}
					inCell = false
				}
			case "row":
				if row.Len() > 0 {
					out.WriteString(row.String())
					out.WriteByte('\n')
				}
			}
		}
	}
	return out.String()
}

func zipMember(z *zip.ReadCloser, name string) []byte {
	for _, f := range z.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, 256<<20))
		if err != nil {
			return nil
		}
		return b
	}
	return nil
}

var rtfControl = regexp.MustCompile(`\\[a-zA-Z]+-?\d*\s?`)

func stripRTF(s string) string {
	s = strings.ReplaceAll(s, `\'`, "'")
	s = rtfControl.ReplaceAllString(s, " ")
	s = strings.NewReplacer("{", " ", "}", " ", `\\`, " ").Replace(s)
	return s
}

func emitChunks(src Source, cfg *config.Config, text string, page int, sink Sink) error {
	_, err := emitChunksBudget(src, cfg, text, page, 512, sink)
	return err
}

func emitChunksBudgetText(src Source, cfg *config.Config, text string, page, budget int, sink Sink) error {
	_, err := emitChunksBudget(src, cfg, text, page, budget, sink)
	return err
}

func emitChunksBudget(src Source, cfg *config.Config, text string, page, budget int, sink Sink) (int, error) {
	text = normalizeText(text)
	if strings.TrimSpace(text) == "" {
		if err := emitNameOnly(src, sink); err != nil {
			return 0, err
		}
		return 1, nil
	}
	chunks := ChunkText(text, cfg.Chunk.TextChars, cfg.Chunk.TextOverlap)
	if len(chunks) == 0 {
		if err := emitNameOnly(src, sink); err != nil {
			return 0, err
		}
		return 1, nil
	}
	if budget <= 0 {
		budget = 1
	}
	n := 0
	if page == 0 && len(chunks) > budget && budget > 1 {
		card := summaryFromChunks(src.Title, chunks, 600)
		if strings.TrimSpace(card) != "" {
			if err := sink(Part{Modality: ModalityText, Text: card}); err != nil {
				return n, err
			}
			n++
			budget--
		}
	}
	if len(chunks) > budget {
		if page == 0 {
			chunks = sampleChunks(chunks, budget)
		} else {
			chunks = chunks[:budget]
		}
	}
	for _, c := range chunks {
		if err := sink(Part{Modality: ModalityText, Text: c, Page: page}); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Ensure the compiler keeps store imported for callers building Kind values.
var _ = store.KindText
