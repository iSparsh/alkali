// Package extract turns files into text, image and audio parts for embedding.
package extract

import (
	"path/filepath"
	"strings"

	"github.com/sparsh/alkali/internal/store"
)

// Source describes one file to read.
type Source struct {
	Path    string
	Rel     string
	Title   string
	Kind    store.Kind
	Ext     string
	Size    int64
	MtimeNS int64
}

// Modality is how a part is embedded.
type Modality string

const (
	ModalityText  Modality = "text"
	ModalityImage Modality = "image"
	ModalityAudio Modality = "audio"
	ModalityFrame Modality = "frame"
)

// Part is the unit sent to the embedding model.
type Part struct {
	Modality  Modality
	Text      string // text, or caption/label for media
	Image     []byte // JPEG/PNG bytes
	ImageMIME string
	Audio     []byte // complete 16 kHz mono WAV
	Page      int    // 1-based PDF page / slide / sheet index
	StartMS   int64  // audio/video position
	EndMS     int64
	// ExifTimeNS is the photo capture time when known.
	ExifTimeNS int64
}

// Sink receives parts in order. Returning an error aborts the file.
type Sink func(Part) error

// Detect classifies a path. It is intentionally extension-first: content
// sniffing binary formats is expensive and the extension set is stable.
func Detect(path string) (store.Kind, string) {
	ext := strings.ToLower(filepath.Ext(path))
	base := strings.ToLower(filepath.Base(path))
	switch ext {
	case ".pdf":
		return store.KindPDF, ext
	case ".doc", ".docx", ".odt", ".rtf", ".epub", ".pages":
		return store.KindDoc, ext
	case ".xls", ".xlsx", ".ods", ".csv", ".tsv":
		return store.KindSheet, ext
	case ".ppt", ".pptx", ".odp", ".key":
		return store.KindSlide, ext
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".tif", ".tiff", ".heic", ".heif", ".avif":
		return store.KindImage, ext
	case ".mp3", ".wav", ".flac", ".ogg", ".oga", ".m4a", ".aac", ".opus", ".wma", ".aiff":
		return store.KindAudio, ext
	case ".mp4", ".mkv", ".mov", ".webm", ".avi", ".m4v", ".mpg", ".mpeg", ".wmv", ".flv":
		return store.KindVideo, ext
	}
	if isCodeExt(ext) {
		return store.KindCode, ext
	}
	if isTextExt(ext) {
		return store.KindText, ext
	}
	switch base {
	case "makefile", "dockerfile", "containerfile", "justfile", "rakefile", "gemfile",
		"procfile", "license", "readme", "changelog", "authors", "notice", "go.mod", "go.sum":
		return store.KindText, ext
	}
	if strings.HasPrefix(base, ".") && ext == "" {
		return store.KindText, ext
	}
	return store.KindOther, ext
}

func isCodeExt(ext string) bool {
	switch ext {
	case ".go", ".rs", ".c", ".h", ".cc", ".cpp", ".cxx", ".hpp", ".m", ".mm",
		".py", ".pyi", ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".vue", ".svelte",
		".java", ".kt", ".kts", ".scala", ".clj", ".cljs", ".rb", ".php", ".pl", ".pm",
		".sh", ".bash", ".zsh", ".fish", ".ps1", ".bat", ".cmd", ".lua", ".swift",
		".cs", ".fs", ".vb", ".sql", ".r", ".jl", ".dart", ".ex", ".exs", ".erl",
		".hs", ".ml", ".nim", ".zig", ".v", ".sol", ".asm", ".s", ".glsl", ".hlsl",
		".wgsl", ".proto", ".graphql", ".tf", ".nix", ".cmake", ".mk":
		return true
	}
	return false
}

func isTextExt(ext string) bool {
	switch ext {
	case ".txt", ".md", ".markdown", ".rst", ".org", ".log", ".json", ".jsonl",
		".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".env", ".properties",
		".html", ".htm", ".css", ".scss", ".sass", ".less", ".xml", ".tex", ".bib",
		".ipynb", ".srt", ".vtt", ".sub", ".diff", ".patch", ".desktop", ".service":
		return true
	}
	return false
}
