// Package config defines Alkali's on-disk configuration and defaults.
package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	// AppName is used for XDG directories.
	AppName = "alkali"
	// SchemaVersion is bumped when the metadata store layout changes.
	SchemaVersion = 1
	// EmbeddingDim is EmbeddingGemma 2's native output width.
	EmbeddingDim = 768
	// DefaultDim is the MRL width used for new indexes.
	DefaultDim = 512
)

// Config is the complete Alkali configuration.
type Config struct {
	// Onboarded is flipped after the first-run setup wizard.
	Onboarded bool            `toml:"onboarded"`
	Index     IndexConfig     `toml:"index"`
	Candidate CandidateConfig `toml:"candidate"`
	Model     ModelConfig     `toml:"model"`
	Extract   ExtractConfig   `toml:"extract"`
	Chunk     ChunkConfig     `toml:"chunk"`
	Search    SearchConfig    `toml:"search"`
	Dsearch   DsearchConfig   `toml:"dsearch"`

	// Path is where this configuration was loaded from (not serialized).
	Path string `toml:"-"`
}

type IndexConfig struct {
	// Roots are the directories to index. "~" and environment variables expand.
	Roots []string `toml:"roots"`
	// DataDir holds the database, vectors, models and logs.
	DataDir string `toml:"data_dir"`
	// StateDir holds logs and other persistent state (XDG_STATE_HOME).
	StateDir string `toml:"state_dir"`
	// ExcludeDirs are directory basenames skipped anywhere in the tree.
	ExcludeDirs []string `toml:"exclude_dirs"`
	// ExcludeGlobs are matched against the full path and basename.
	ExcludeGlobs []string `toml:"exclude_globs"`
	// MaxFileBytes skips larger files. Media files have their own cap.
	MaxFileBytes int64 `toml:"max_file_bytes"`
	// MaxTextBytes bounds how much of a text-like file is read.
	MaxTextBytes int64 `toml:"max_text_bytes"`
	// MaxChunksPerFile caps vectors for one file.
	MaxChunksPerFile int `toml:"max_chunks_per_file"`
	// MaxDepth bounds filesystem walks (0 = unlimited).
	MaxDepth int `toml:"max_depth"`
	// MaxMediaBytes caps audio/video files.
	MaxMediaBytes int64 `toml:"max_media_bytes"`
	// SkipOther skips files without a known text/document/media kind (binaries,
	// object files, model weights, databases, archives).
	SkipOther bool `toml:"skip_other"`
	// RespectGitignore uses `git ls-files --exclude-standard` when a directory
	// is a git repository, so ignored files never enter the candidate set.
	RespectGitignore bool `toml:"respect_gitignore"`
	// FollowSymlinks is off by default to avoid loops.
	FollowSymlinks bool `toml:"follow_symlinks"`
	// SkipHidden skips dotfiles and dot-directories.
	SkipHidden bool `toml:"skip_hidden"`
	// Workers controls parallel extraction. Embedding is serialized by the model.
	Workers int `toml:"workers"`
	// IndexCode enables source-code indexing. Off by default, like DigUp:
	// code is high-volume and better served by ripgrep/LSP; semantic code
	// search is opt-in.
	IndexCode bool `toml:"index_code"`
	// MaxCodeBytes skips large source files even when code indexing is on.
	MaxCodeBytes int64 `toml:"max_code_bytes"`
	// MinImageBytes skips icons/thumbnails that carry little semantic value.
	MinImageBytes int64 `toml:"min_image_bytes"`
	// SkipSensitive skips .env, keys, credentials, signature blobs and files
	// whose first 16 KiB contains private-key/secret patterns.
	SkipSensitive bool `toml:"skip_sensitive"`
	// SkipLocked skips office lock files and files with a sibling lock marker.
	SkipLocked bool `toml:"skip_locked"`
	// PDFOCR runs Tesseract on rasterized PDF pages (scans, image-only pages).
	PDFOCR bool `toml:"pdf_ocr"`
	// OCR enables Tesseract text extraction from images.
	OCR bool `toml:"ocr"`
	// OCRLanguages is passed to tesseract, e.g. "eng".
	OCRLanguages string `toml:"ocr_languages"`
	// OCRMinConfidence drops low-confidence OCR text (handwriting, blur).
	OCRMinConfidence int `toml:"ocr_min_confidence"`
	// OCRImages runs Tesseract on every image file. Off by default for speed.
	OCRImages bool `toml:"ocr_images"`
	// OCRScreenshots runs Tesseract only for screenshot-like paths; this keeps
	// screenshot text searchable without OCRing a photo library.
	OCRScreenshots bool `toml:"ocr_screenshots"`
	// WatchInterval is how often `alkali watch` rescans, e.g. "5m".
	WatchInterval string `toml:"watch_interval"`
	// FaceDetect is reserved for future use.
	FaceDetect bool `toml:"face_detect"`
}

type CandidateConfig struct {
	// Source is "dsearch", "walk" or "auto". auto uses the dsearch metastore
	// when it is readable and falls back to a filesystem walk.
	Source string `toml:"source"`
	// DsearchMetastore is dsearch's bbolt file list. The dsearch index path is
	// usually ~/.cache/danksearch/index, so the metastore is one level up.
	DsearchMetastore string `toml:"dsearch_metastore"`
}

type ModelConfig struct { // Binary is the llama-server executable.
	Binary string `toml:"binary"`
	// TextModel is the EmbeddingGemma 2 GGUF.
	TextModel string `toml:"text_model"`
	// MMProj is the vision+audio projector GGUF. Empty disables media.
	MMProj string `toml:"mmproj"`
	// Host and Port are where llama-server listens.
	Host string `toml:"host"`
	Port int    `toml:"port"`
	// GPULayers is passed as -ngl. 99 means "all".
	GPULayers int `toml:"gpu_layers"`
	// Context is the server context size.
	Context int `toml:"context"`
	// Batch and UBatch are llama.cpp batch sizes.
	Batch  int `toml:"batch"`
	UBatch int `toml:"ubatch"`
	// Parallel request slots; match client concurrency.
	Parallel int `toml:"parallel"`
	// LowPriority starts llama-server under nice/ionice so indexing does not
	// starve foreground work. It does not make VRAM preemptible.
	LowPriority bool `toml:"low_priority"`
	// VRAMReserveMB is kept free when parallel=0 auto-selects slots.
	VRAMReserveMB int `toml:"vram_reserve_mb"`
	// ImageMaxTokens is passed as --image-max-tokens (70..1120). Higher values
	// preserve more visual detail for diagrams/pages at extra cost.
	ImageMaxTokens int `toml:"image_max_tokens"`
	// Dim is the stored vector width. Must be 128/256/512/768 for MRL.
	Dim int `toml:"dim"`
	// AutoStart starts llama-server on demand for index/search.
	AutoStart bool `toml:"auto_start"`
	// AutoStop stops a server Alkali started when the command that needed it
	// finishes. Servers started explicitly with `alkali server start`, or
	// already running before the command, are left alone.
	AutoStop bool `toml:"auto_stop"`
	// StartupTimeout seconds.
	StartupTimeout int `toml:"startup_timeout"`
	// ExtraArgs are appended to the llama-server command line.
	ExtraArgs []string `toml:"extra_args"`
}

type ExtractConfig struct {
	// OfficeEngine: auto, anydoc, or native.
	OfficeEngine string `toml:"office_engine"`
	// PDFEngine: auto, pdf-inspector, or poppler.
	PDFEngine string `toml:"pdf_engine"`
	// AnyDocBinary and PDFInspectorBinary allow explicit paths.
	AnyDocBinary       string `toml:"anydoc_binary"`
	PDFInspectorBinary string `toml:"pdf_inspector_binary"`
	PDFDetectBinary    string `toml:"pdf_detect_binary"`
}

type ChunkConfig struct {
	TextChars            int     `toml:"text_chars"`
	TextOverlap          int     `toml:"text_overlap"`
	CodeLines            int     `toml:"code_lines"`
	CodeOverlap          int     `toml:"code_overlap"`
	AudioWindow          int     `toml:"audio_window_sec"`
	AudioOverlap         int     `toml:"audio_overlap_sec"`
	VideoMaxFrames       int     `toml:"video_max_frames"`
	VideoMinIntervalMS   int     `toml:"video_min_interval_ms"`
	VideoScene           bool    `toml:"video_scene_detection"`
	VideoSceneThreshold  float64 `toml:"video_scene_threshold"`
	VAD                  bool    `toml:"vad"`
	VADThresholdDB       float64 `toml:"vad_threshold_db"`
	VADSilenceRatio      float64 `toml:"vad_silence_ratio"`
	PDFDPI               int     `toml:"pdf_dpi"`
	PDFPageImageMinChars int     `toml:"pdf_page_image_min_chars"`
	MaxPDFPages          int     `toml:"max_pdf_pages"`
	MaxVideoDurationSec  int     `toml:"max_video_duration_sec"`
	MaxAudioDurationSec  int     `toml:"max_audio_duration_sec"`
}

type SearchConfig struct {
	// ChunkTopK is how many chunks the vector channel retrieves.
	ChunkTopK int `toml:"chunk_top_k"`
	// FileTopK is how many files are returned.
	FileTopK int `toml:"file_top_k"`
	// RRFK is the reciprocal-rank-fusion constant.
	RRFK int `toml:"rrf_k"`
	// Weights for each channel.
	VectorWeight   float64 `toml:"vector_weight"`
	LexicalWeight  float64 `toml:"lexical_weight"`
	FilenameWeight float64 `toml:"filename_weight"`
	// TimeBoost multiplies scores when a file's mtime matches the query time.
	TimeBoost float64 `toml:"time_boost"`
	// TypeBoost multiplies scores when the file type matches a query hint.
	TypeBoost float64 `toml:"type_boost"`
	// MaxCandidates limits the fused candidate pool.
	MaxCandidates int `toml:"max_candidates"`
	// MinConfidence drops results below this 0..1 confidence. 0 disables.
	MinConfidence float64 `toml:"min_confidence"`
	// LexicalEnabled enables the dsearch channel.
	LexicalEnabled bool `toml:"lexical_enabled"`
}

type DsearchConfig struct {
	Binary string `toml:"binary"`
	// TimeoutMS bounds the lexical search subprocess.
	TimeoutMS int `toml:"timeout_ms"`
}

// Load reads configPath, applying defaults for missing values.
func Load(configPath string) (*Config, error) {
	if configPath == "" {
		configPath = DefaultPath()
	}
	cfg := Default()
	if _, err := os.Stat(configPath); err == nil {
		if _, err := toml.DecodeFile(configPath, cfg); err != nil {
			return nil, fmt.Errorf("parse %s: %w", configPath, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	cfg.Path = configPath
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// DefaultPath is the user configuration file.
func DefaultPath() string {
	if x := os.Getenv("ALKALI_CONFIG"); x != "" {
		return ExpandPath(x)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(homeDir(), ".config")
	}
	return filepath.Join(dir, AppName, "config.toml")
}

// DefaultDataDir is the XDG data directory.
func DefaultDataDir() string {
	if x := os.Getenv("ALKALI_DATA_DIR"); x != "" {
		return ExpandPath(x)
	}
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, AppName)
	}
	return filepath.Join(homeDir(), ".local", "share", AppName)
}

// DefaultStateDir is the XDG state directory (logs, persistent runtime state).
func DefaultStateDir() string {
	if x := os.Getenv("ALKALI_STATE_DIR"); x != "" {
		return ExpandPath(x)
	}
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, AppName)
	}
	return filepath.Join(homeDir(), ".local", "state", AppName)
}

// Default returns a fully populated configuration.
func Default() *Config {
	data := DefaultDataDir()
	llama := findLlamaServer()
	return &Config{
		Index: IndexConfig{
			Roots:            []string{homeDir()},
			DataDir:          data,
			StateDir:         DefaultStateDir(),
			ExcludeDirs:      defaultExcludes(),
			ExcludeGlobs:     defaultExcludeGlobs(),
			MaxFileBytes:     256 << 20,
			MaxTextBytes:     8 << 20,
			MaxChunksPerFile: 512,
			MaxDepth:         6,
			MaxMediaBytes:    8 << 30,
			FollowSymlinks:   false,
			SkipHidden:       true,
			SkipOther:        true,
			RespectGitignore: true,
			Workers:          min(8, max(2, runtime.NumCPU())),
			IndexCode:        false,
			MaxCodeBytes:     512 << 10,
			MinImageBytes:    4 << 10,
			SkipSensitive:    true,
			SkipLocked:       true,
			PDFOCR:           true,
			OCR:              true,
			OCRLanguages:     "eng",
			OCRMinConfidence: 55,
			OCRImages:        false,
			OCRScreenshots:   false,
			WatchInterval:    "5m",
		},
		Candidate: CandidateConfig{
			Source:           "auto",
			DsearchMetastore: defaultDsearchMetastore(),
		},
		Extract: ExtractConfig{
			OfficeEngine:       "auto",
			PDFEngine:          "auto",
			AnyDocBinary:       findTool("anydoc", []string{"~/.npm-global/bin/anydoc", "~/.local/bin/anydoc"}),
			PDFInspectorBinary: findTool("pdf2md", []string{"~/.cargo/bin/pdf2md", "~/.local/bin/pdf2md"}),
			PDFDetectBinary:    findTool("detect-pdf", []string{"~/.cargo/bin/detect-pdf", "~/.local/bin/detect-pdf"}),
		},
		Model: ModelConfig{
			Binary:         llama,
			TextModel:      filepath.Join(data, "models", "embeddinggemma-2-Q8_0.gguf"),
			MMProj:         filepath.Join(data, "models", "mmproj-embeddinggemma-2-Q8_0.gguf"),
			Host:           "127.0.0.1",
			Port:           18080,
			GPULayers:      99,
			Context:        8192,
			Batch:          2048,
			UBatch:         2048,
			Parallel:       0,
			LowPriority:    true,
			VRAMReserveMB:  2048,
			ImageMaxTokens: 280,
			Dim:            DefaultDim,
			AutoStart:      true,
			AutoStop:       true,
			StartupTimeout: 90,
		},
		Chunk: ChunkConfig{
			TextChars:            1200,
			TextOverlap:          200,
			CodeLines:            80,
			CodeOverlap:          10,
			AudioWindow:          30,
			AudioOverlap:         5,
			VideoMaxFrames:       240,
			VideoMinIntervalMS:   1000,
			VideoScene:           true,
			VideoSceneThreshold:  0.30,
			VAD:                  true,
			VADThresholdDB:       -35,
			VADSilenceRatio:      0.85,
			PDFDPI:               150,
			PDFPageImageMinChars: 40,
			MaxPDFPages:          500,
			MaxVideoDurationSec:  6 * 3600,
			MaxAudioDurationSec:  3 * 3600,
		},
		Search: SearchConfig{
			ChunkTopK:      200,
			FileTopK:       20,
			RRFK:           60,
			VectorWeight:   1.0,
			LexicalWeight:  0.65,
			FilenameWeight: 0.45,
			TimeBoost:      1.12,
			TypeBoost:      1.08,
			MaxCandidates:  400,
			MinConfidence:  0.5,
			LexicalEnabled: true,
		},
		Dsearch: DsearchConfig{Binary: "dsearch", TimeoutMS: 4000},
	}
}

func (c *Config) normalize() {
	c.Index.DataDir = ExpandPath(c.Index.DataDir)
	if c.Index.DataDir == "" {
		c.Index.DataDir = DefaultDataDir()
	}
	c.Index.StateDir = ExpandPath(c.Index.StateDir)
	if c.Index.StateDir == "" {
		c.Index.StateDir = DefaultStateDir()
	}
	for i, r := range c.Index.Roots {
		c.Index.Roots[i] = ExpandPath(r)
	}
	c.Model.Binary = ExpandPath(c.Model.Binary)
	c.Extract.AnyDocBinary = ExpandPath(c.Extract.AnyDocBinary)
	c.Extract.PDFInspectorBinary = ExpandPath(c.Extract.PDFInspectorBinary)
	c.Extract.PDFDetectBinary = ExpandPath(c.Extract.PDFDetectBinary)
	if c.Extract.OfficeEngine == "" {
		c.Extract.OfficeEngine = "auto"
	}
	if c.Extract.PDFEngine == "" {
		c.Extract.PDFEngine = "auto"
	}
	if c.Extract.AnyDocBinary == "" {
		c.Extract.AnyDocBinary = "anydoc"
	}
	if c.Extract.PDFInspectorBinary == "" {
		c.Extract.PDFInspectorBinary = "pdf2md"
	}
	if c.Extract.PDFDetectBinary == "" {
		c.Extract.PDFDetectBinary = "detect-pdf"
	}
	c.Model.TextModel = ExpandPath(c.Model.TextModel)
	c.Model.MMProj = ExpandPath(c.Model.MMProj)
	c.Candidate.DsearchMetastore = ExpandPath(c.Candidate.DsearchMetastore)
	if c.Index.Workers <= 0 {
		c.Index.Workers = 4
	}
	if c.Index.MaxTextBytes <= 0 {
		c.Index.MaxTextBytes = 8 << 20
	}
	if c.Index.MaxChunksPerFile <= 0 {
		c.Index.MaxChunksPerFile = 512
	}
	if c.Index.MaxCodeBytes <= 0 {
		c.Index.MaxCodeBytes = 512 << 10
	}
	if c.Index.MinImageBytes <= 0 {
		c.Index.MinImageBytes = 4 << 10
	}
	if c.Index.OCRMinConfidence <= 0 {
		c.Index.OCRMinConfidence = 55
	}
	if c.Model.Host == "" {
		c.Model.Host = "127.0.0.1"
	}
	if c.Model.Port == 0 {
		c.Model.Port = 18080
	}
	if c.Model.Dim == 0 {
		c.Model.Dim = EmbeddingDim
	}
	if c.Model.Context <= 0 {
		c.Model.Context = 8192
	}
	if c.Model.Batch <= 0 {
		c.Model.Batch = 8192
	}
	if c.Model.UBatch <= 0 {
		c.Model.UBatch = 2048
	}
	if c.Model.ImageMaxTokens <= 0 {
		c.Model.ImageMaxTokens = 280
	}
	if c.Chunk.TextChars <= 0 {
		c.Chunk.TextChars = 1200
	}
	if c.Chunk.TextOverlap < 0 {
		c.Chunk.TextOverlap = 0
	}
	if c.Search.ChunkTopK <= 0 {
		c.Search.ChunkTopK = 200
	}
	if c.Search.MinConfidence < 0 {
		c.Search.MinConfidence = 0
	}
	if c.Search.MinConfidence > 1 {
		c.Search.MinConfidence = 1
	}
	if c.Search.FileTopK <= 0 {
		c.Search.FileTopK = 20
	}
	if c.Search.RRFK <= 0 {
		c.Search.RRFK = 60
	}
}

// Validate checks values that would otherwise fail late.
func (c *Config) Validate() error {
	if len(c.Index.Roots) == 0 {
		return errors.New("index.roots is empty")
	}
	switch c.Candidate.Source {
	case "", "auto", "dsearch", "walk":
	default:
		return fmt.Errorf("candidate.source: unknown %q (want auto, dsearch or walk)", c.Candidate.Source)
	}
	switch c.Model.Dim {
	case 128, 256, 512, 768:
	default:
		return fmt.Errorf("model.dim: %d is not an MRL width (128, 256, 512, 768)", c.Model.Dim)
	}
	if c.Chunk.TextOverlap >= c.Chunk.TextChars {
		return errors.New("chunk.text_overlap must be smaller than chunk.text_chars")
	}
	if c.Chunk.AudioOverlap >= c.Chunk.AudioWindow {
		return errors.New("chunk.audio_overlap_sec must be smaller than audio_window_sec")
	}
	return nil
}

// EnsureDirs creates the data directory tree.
func (c *Config) EnsureDirs() error {
	for _, d := range []string{
		c.Index.DataDir,
		filepath.Join(c.Index.DataDir, "models"),
		c.StateDir(),
		c.LogDir(),
		c.RunDir(),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// DBPath is the SQLite metadata database.
func (c *Config) DBPath() string { return filepath.Join(c.Index.DataDir, "alkali.db") }

// VectorPath is the append-only vector file.
func (c *Config) VectorPath() string { return filepath.Join(c.Index.DataDir, "vectors.bin") }

// StateDir holds persistent state (logs).
func (c *Config) StateDir() string {
	if c.Index.StateDir != "" {
		return c.Index.StateDir
	}
	return DefaultStateDir()
}

// RunDir holds the embedding server's pid and lock. Per XDG, runtime files go
// under XDG_RUNTIME_DIR when available, with a data-dir fallback.
func (c *Config) RunDir() string {
	if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" {
		return filepath.Join(x, AppName)
	}
	return filepath.Join(c.Index.DataDir, "run")
}

// LogDir holds logs.
func (c *Config) LogDir() string { return filepath.Join(c.StateDir(), "logs") }

// OCRDataDir holds optional Tesseract language data.
func (c *Config) OCRDataDir() string { return filepath.Join(c.Index.DataDir, "tessdata") }

// EmbeddingURL is the llama-server base URL.
func (c *Config) EmbeddingURL() string {
	return fmt.Sprintf("http://%s:%d", c.Model.Host, c.Model.Port)
}

// WriteDefault writes cfg to path, creating parents. It refuses to overwrite
// unless force is set.
func WriteDefault(cfg *Config, path string, force bool) error {
	if path == "" {
		path = DefaultPath()
	}
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s already exists (use --force)", path)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	enc := toml.NewEncoder(&b)
	if err := enc.Encode(cfg); err != nil {
		return err
	}
	header := "# Alkali configuration. Secrets are never stored here.\n" +
		"# Model: google/embeddinggemma-2 (Apache 2.0) via llama.cpp.\n\n"
	return os.WriteFile(path, []byte(header+b.String()), 0o644)
}

// ExpandPath expands ~, $HOME and environment variables.
func ExpandPath(p string) string {
	if p == "" {
		return ""
	}
	p = os.ExpandEnv(p)
	if p == "~" {
		return homeDir()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir(), p[2:])
	}
	return p
}

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

func defaultDsearchMetastore() string {
	if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		return filepath.Join(x, "danksearch", "meta.db")
	}
	return filepath.Join(homeDir(), ".cache", "danksearch", "meta.db")
}

func findTool(name string, candidates []string) string {
	if p, err := execLookPath(name); err == nil {
		return p
	}
	for _, c := range candidates {
		p := ExpandPath(c)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return name
}

func findLlamaServer() string {
	if p, err := execLookPath("llama-server"); err == nil {
		return p
	}
	if p, err := execLookPath("llama"); err == nil {
		return p
	}
	candidates := []string{
		filepath.Join(homeDir(), ".local", "bin", "llama"),
		filepath.Join(homeDir(), ".local", "share", AppName, "src", "llama.cpp", "build", "bin", "llama-server"),
		filepath.Join(homeDir(), ".unsloth", "llama.cpp", "build", "bin", "llama-server"),
		filepath.Join(homeDir(), ".local", "share", AppName, "bin", "llama-server"),
		"/usr/local/bin/llama-server",
		"/usr/bin/llama-server",
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return "llama-server"
}

// execLookPath is a variable for tests.
var execLookPath = exec.LookPath

func defaultExcludes() []string {
	return []string{
		".git", ".hg", ".svn", "node_modules", "bower_components", ".npm", ".yarn",
		"site-packages", "__pycache__", ".venv", "venv", ".tox", ".pytest_cache",
		".eggs", "dist", "build", "out", "bin", "obj", "target", "vendor",
		".gradle", ".m2", "bundle", ".cache", ".next", ".nuxt", ".serverless",
		".Trash", ".Trash-1000", "Library", ".cargo", ".rustup", ".pyenv",
		".rbenv", ".nvm", ".composer", ".gem", ".idea", ".vscode",
		"pgdata", "pg_data", ".postgres", ".postgresql", ".mysql", ".mongodb",
		".redis", "go", "proc", "sys", "dev",
		"artifacts", "previews", "coverage", "htmlcov", "storybook-static",
		"playwright-report", "cypress", "test-results", ".turbo", ".svelte-kit",
		".angular", ".expo", ".dart_tool", ".pub-cache", "DerivedData",
		"Pods", "Carthage", "jspm_packages", ".terraform", "dist-newstyle",
	}
}

func defaultExcludeGlobs() []string {
	return []string{
		"*.tmp", "*.part", "*.crdownload", "*.lock", "*.swp", "*.swo",
		"*.so", "*.so.*", "*.a", "*.o", "*.obj", "*.dll", "*.dylib", "*.exe",
		"*.class", "*.jar", "*.war", "*.wasm", "*.pyc", "*.pyd", "*.beam",
		"*.pt", "*.pth", "*.onnx", "*.safetensors", "*.gguf", "*.ggml", "*.bin",
		"*.sqlite", "*.sqlite3", "*.db", "*.db-*", "*.parquet", "*.avro",
		"*.orc", "*.pkl", "*.npy", "*.npz", "*.h5", "*.hdf5",
		"*.zip", "*.tar", "*.tar.*", "*.gz", "*.bz2", "*.xz", "*.7z", "*.rar",
		"*.iso", "*.img", "*.dmg", "*.deb", "*.rpm", "*.apk",
		"*.map", "*.min.js", "*.min.css", "package-lock.json", "pnpm-lock.yaml",
		"yarn.lock", "Cargo.lock", "go.sum", "poetry.lock", "composer.lock",
		"Gemfile.lock", "flake.lock",
	}
}
