# Alkali

<p align="center"><img src="assets/alkali-icon.svg" width="112" alt="Alkali icon"></p>

[![CI](https://github.com/iSparsh/alkali/actions/workflows/ci.yml/badge.svg)](https://github.com/iSparsh/alkali/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Local, multimodal semantic search for the files already on your machine.
Ask for *"last year's tax return"* or *"the diffusion final report"* and get
the file, the page, or the moment in an audio/video file.

Alkali is the intelligence layer. It builds a semantic index over text, PDFs,
images, audio and video, and fuses it with the keyword index that
[dsearch](https://github.com/duxlabs-dev/dux-search) already maintains. The
CLI, HTTP API and Quickshell window are separate clients.

See [`CHANGELOG.md`](CHANGELOG.md) for release notes.

**Status:** working core (Linux). Text, PDF, image, OCR, audio and video paths
are implemented, tested, and measured on a real home directory. The CLI, local
HTTP API, and a Quickshell search/preview window are working.

---

## How it works

```
             dsearch metastore ──┐
             filesystem walk ────┤→ candidate files
                                 │
  ┌──────────────────────────────▼──────────────────────────────┐
  │ representation plan (per file)                              │
  │  full text · code · structured sample · PDF pages ·          │
  │  image+OCR · media windows · metadata-only                 │
  └──────────────────────────────┬──────────────────────────────┘
                                 │
             ┌───────────────────▼───────────────────┐
             │ EmbeddingGemma 2 (llama.cpp, Q8_0)    │
             │ one 512-d space: text, image, audio   │
             └───────────────────┬───────────────────┘
                                 │
        SQLite metadata + flat memory-mapped vectors + dedup hashes
                                 │
  query ──► deterministic parser ──► query embedding ──► SIMD scan
            (time, type, code)          │
                                        ├── dsearch keyword channel
                                        ├── filename/title channel
                                        └── reciprocal-rank fusion + boosts
                                 │
                          files, pages, timestamps
```

### Why EmbeddingGemma 2

[EmbeddingGemma 2](https://huggingface.co/google/embeddinggemma-2) is a 740M
parameter open model (Apache 2.0) that maps text, code, images, audio and video
into **one shared 512-dimensional space** (Matryoshka-truncated from the
model's native 768). That is the property that makes
"a dog on the beach" match a photo and "where they talk about sleep" match a
recording without a pipeline of separate captioning, ASR and text models.

It is small enough for a laptop GPU and accurate enough for real use:

| Modality | Benchmark | Score |
|---|---|---|
| Text | MTEB multilingual v2 | 61.36 |
| Code | MTEB code | 78.68 |
| Image | MIEB lite | 65.67 |
| Visual docs | MMEB v2 VisDoc | 67.84 |
| Video | MMEB v2 Video | 50.67 |
| Audio | MSEB retrieval | 69.54 |

Alkali runs the **Q8_0** GGUF (295 MiB text + 530 MiB vision/audio projector).
Q8 is used instead of a smaller quant because on a local corpus the model is not
the bottleneck, and quantized vectors are only comparable when the whole index
was built with the same file. The model supports Matryoshka truncation to
512/256/128 dimensions; Alkali defaults to 512, which halves vector storage
with little retrieval loss. Set `model.dim = 768` for maximum quality.

Other models considered:

| Model | Why not the default |
|---|---|
| Jina Embeddings v4 / Qwen3-VL-Embedding | Stronger on some document benchmarks, but 2–10× the compute and memory; a 3.8B model is tight on an 8 GB laptop GPU. |
| ColPali / ColQwen | Excellent PDF page retrieval, but multi-vector storage is 10–100× larger and the model is separate from text/audio. |
| CLIP/SigLIP + text embedder | Two spaces mean cross-modal search needs a captioning/translation step. |
| Generative VLMs (LFM3-VL, Qwen-VL) | They describe images; they do not produce one embedding per input. Wrong tool for retrieval. |

The embedding server is llama.cpp. Alkali accepts the unified global `llama`
CLI (`llama serve`) or a standalone `llama-server`. The upstream
`llama-server`/`llama` path has verified EmbeddingGemma 2 multimodal
`/v1/embeddings` support. Any OpenAI-compatible server that accepts the same
content parts can be used by setting `model.host`, `model.port`, and
`model.auto_start = false`.

### External document engines

When installed, two MIT-licensed Firecrawl tools become the default document
readers (native fallback otherwise):

- **[anydoc](https://github.com/firecrawl/anydoc)** for DOCX/PPTX/XLSX/ODT/RTF/
  EPUB/CSV: one clean Markdown output, tables/notes/equations; ~4–15 ms/doc.
- **[pdf-inspector](https://github.com/firecrawl/pdf-inspector)** for PDFs:
  text/scanned classification, reading order, tables, Markdown; ~0.1–4 s/doc.
  Scanned or mixed pages still go through our raster + Tesseract + vision path.

Install with `scripts/install-engines.sh` (npm + cargo). Alkali detects
`anydoc`, `pdf2md` and `detect-pdf` on `PATH`; set `[extract]` paths explicitly
if they live elsewhere.

### Content policy: code, large files, summaries

Alkali is deliberately conservative about what it puts in the semantic index:

- **Code is off by default.** Source trees are high-volume and better served by
  ripgrep/LSP; `alkali index --code` (or `index.index_code = true`) opts in.
  When enabled, generated/minified files and code larger than
  `index.max_code_bytes` (512 KiB) are skipped.
- **Sensitive and locked files are skipped.** `.env`, private keys, `.pem`/`.p12`,
  `.ssh`/`.aws`/`.gnupg`, password stores, `.sig`/`.asc`/`.gpg`, office
  `~$`/`.~lock.` markers and files whose first 16 KiB contains private-key or
  secret-assignment patterns never enter the semantic index. Encrypted PDFs are
  detected and recorded as skipped. Flags: `skip_sensitive`, `skip_locked`.
- **Media is always ingested** as image vectors, OCR text, 30 s audio windows,
  or sampled video frames. Icons/thumbnails under 4 KiB are skipped.
- **A file is never embedded whole.** Text is split into ~1,200-character
  (roughly 300-token) chunks; embedding batches are capped at ~1,800 estimated
  tokens so each request fits the server's batch. A 1.6 MiB note is 511
  chunks, not one giant prompt.
- **Long text and PDFs get a summary card.** One extractive vector is built
  from the title, section headings, opening sentences and frequent meaningful
  terms. The remaining budget is filled with structure-aware samples
  (headings, first/last, even spread). The card is marked
  `Summary — …` and returned as the top snippet, so the file has a global
  representation without paying for every page.
- **Structured data is sampled** by schema/header plus spread records; logs are
  collapsed to templates with counts.
- **Exact strings are not the embedding's job.** dsearch, OCR text and the
  filename channel cover invoice numbers, error codes and names.

The summary is extractive, not generative: no LLM call per file, no extra VRAM,
deterministic output. A generative summary is a future option for corpora where
the eval set shows it is worth the cost.

### Ingestion parallelism and media reduction

- **File extraction runs in a worker pool** (`index.workers`, default 8).
- **Embedding text batches run concurrently** up to `model.parallel`; llama-server
  uses the same number of slots. `parallel = 0` auto-selects a conservative
  count from free VRAM and keeps `vram_reserve_mb` free.
- **SQLite has one writer.** WAL permits many readers but still one writer, so a
  dedicated commit path serializes database/vector writes; extraction and
  embedding stay parallel and the data is safe.
- **Video** uses scene-change frames (`video_scene_detection`) and falls back to
  bounded fixed-rate sampling when a clip has no scene changes. Frames are
  downscaled before inference.
- **Audio** skips near-silent 30 s windows with a fast RMS VAD (`vad`), so dead
  air is not embedded. Long audio/video is capped and sampled.
- **Images** are visual-only by default; EXIF date/camera/GPS is parsed quickly
  and stored for time filtering. Set `ocr_images = true` for OCR.
- MRL truncation is available via `model.dim` (128/256/512/768); the default is
  512. Int8/binary vector storage is not implemented yet.

### Why this index shape

- **No ANN by default.** A 512-d float32 vector is 2 KiB. 100k chunks is about
  200 MB and a SIMD scan is a few milliseconds. Exact brute force is simpler
  and better than HNSW at this scale. The scan is parallel and uses AVX2 via
  `vek`; the measured dot product is **~75 ns** for 768 floats (less at 512).
- **SQLite + a flat vector file.** Metadata, chunks, hashes and timings live in
  SQLite. Vectors live in an append-only, 64-byte-aligned, memory-mapped file.
  There is no vector database to operate, and backtraces are inspectable.
- **Representation plans, not magic caps.** Every file gets an explicit plan
  (`full_text`, `structured_sample`, `pdf_pages`, `image_ocr`, `media_windows`,
  `metadata_only`). The plan and its reason are stored, shown by
  `alkali inspect`, and audited by `alkali lint`.
- **Dedup.** Identical chunks (PDF headers, license blocks, repeated rows) share
  one vector. The measured reuse on a real corpus is ~5%, and it removes the
  worst boilerplate duplication.
- **Hybrid retrieval.** Semantic similarity is excellent at meaning and bad at
  invoice numbers. dsearch's Bleve index supplies exact words; a local filename
  channel supplies names; reciprocal-rank fusion combines them; time and type
  hints act as soft boosts.

### Large files, code, and the context budget

Alkali never sends a whole file to the embedder. A text passage is at most
1,200 characters (roughly 300 tokens), and a text batch is capped at ~1,800
estimated tokens, well inside the model's 8K context. A long file is therefore
handled in three layers:

1. **Chunking.** Structure-aware boundaries (paragraph → line → sentence) with
   a small overlap. Each chunk is independently retrievable.
2. **A document card.** If a file exceeds its chunk budget (or 8 MiB of text),
   Alkali embeds one extractive card first: title, section headings, opening
   sentences and frequent meaningful terms. That gives the whole file a global
   vector even if only part of its body fits.
3. **Representative sampling.** The remaining budget goes to the opening, the
   end, headings and an even spread of the middle — not the first N chunks. The
   original file remains available for exact search and for the user to open.

The card is deterministic and costs no extra model; a generative summary would
add a second LLM, latency and VRAM, and is deliberately not in the hot path.

**Code is off by default.** Source files are high-volume, overlap heavily, and
are better searched with ripgrep/LSP. When `index.index_code = true` (or
`alkali index --code`), code is chunked by line windows, and files over
`max_code_bytes`, generated files (`DO NOT EDIT`), lockfiles and minified assets
are still skipped. This follows DigUp's split between the general index and an
opt-in code index.

Media is always ingested: images as a visual vector plus OCR text, audio as
overlapping 30 s windows, video as sampled frames plus its soundtrack.

### Query understanding

`last year tax return` becomes:

- semantic query: `tax return 2025` (the resolved year is added)
- soft time window: `2025-01-01 .. 2026-01-01`
- time boost for files in that window, plus a smaller boost for files whose
  name mentions 2025

`diffusion final report` stays semantic. `tax return pdf` adds a hard `.pdf`
filter. `code: retry a failed call with backoff` switches to source-code
search, but only if code was indexed (`alkali index --code`). Quoted phrases are kept for exact matching. The parser is deterministic
and takes microseconds; it is not an LLM call.

### dsearch integration

Alkali does **not** reimplement file discovery. With
`candidate.source = "auto"` it unions:

1. paths from dsearch's bbolt metastore (`~/.cache/danksearch/meta.db`), which
   already respects dsearch's roots and exclusions, and
2. a bounded filesystem walk (default depth 6), so newly created files are not
   missed between dsearch syncs.

At query time it calls `dsearch search <query> --json` as the keyword channel.
If dsearch is not running, the channel is skipped with a warning and semantic
search still works. Alkali only reads dsearch's data; it never mutates the
dsearch index.

---

## Quick start

### One-command install

```sh
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/install.sh | sh
```

The installer detects the distro and package manager, installs the required
runtime tools, offers dsearch and Quickshell, sets up llama.cpp if needed,
downloads the embedding model, and can build the first index. It asks before
anything large or system-wide.

Useful options:

```sh
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/install.sh | sh -s -- --no-gui
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/install.sh | sh -s -- --no-index
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/install.sh | sh -s -- --prefix ~/.local
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/install.sh | sh -s -- --yes
```

Uninstall with the generated manifest:

```sh
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/uninstall.sh | sh
```

### Dependencies

Required for indexing:

| Dependency | Why |
|---|---|
| `llama.cpp` (`llama` or `llama-server`) | runs EmbeddingGemma 2 |
| EmbeddingGemma 2 Q8_0 GGUF + mmproj | text, image, audio and video embeddings |
| `poppler-utils` / `poppler` | PDF text and page rasterization |
| `ffmpeg`, `ffprobe` | image conversion, audio and video |
| `git` | source install and gitignore handling |
| `curl` or `wget` | model and release downloads |
| `tesseract` + `eng.traineddata` | OCR for screenshots and scanned PDFs |
| Go 1.26+ | building from source |

Optional:

| Dependency | Why |
|---|---|
| `dsearch` | exact-word search and candidate metastore |
| `quickshell` | the desktop overlay (`alkali gui`) |
| `anydoc` / `pdf2md` / `detect-pdf` | cleaner Office/PDF extraction; native fallbacks exist |
| `gum` | used only by `install.sh` for prompts |

`install.sh` installs the required packages with the system package manager and
only downloads a temporary `gum` if one is missing. See
[`docs/DEPENDENCIES.md`](docs/DEPENDENCIES.md) for the full audit and fallback
chain.

### Manual build

```sh
git clone https://github.com/iSparsh/alkali.git && cd alkali
scripts/setup-llama.sh          # uses a global llama; --build only if absent
go build -o bin/alkali ./cmd/alkali
bin/alkali doctor
bin/alkali                      # first-run setup: folders, model, first index
```

Optional extraction engines:

```sh
scripts/install-engines.sh      # anydoc + pdf-inspector; not required
```

### Commands

```sh
alkali setup                     # re-run the setup wizard
alkali index                     # incremental scan
alkali index --full              # wipe and rebuild (also compacts vectors)
alkali index --ext .pdf,.docx    # subset, useful for a first pass
alkali index --dry-run --json    # see counts before work
alkali watch                     # rescan on an interval

alkali search "diffusion final report"
alkali search "dog on a beach" --type image
alkali search "budget spreadsheet" --ext xlsx --limit 5
alkali search "last year tax return" --after 2025-01-01 --before 2027-01-01
alkali search "diffusion final report" --min-confidence 0.6
alkali index --code                # opt in before code search
alkali search "code: retry with backoff" --debug

alkali status                    # files, chunks, vectors, model, server
alkali doctor                    # dependency/model/index checks
alkali inspect <path>            # why a file was indexed this way, and its chunks
alkali lint                      # capped files, errors, metadata-only, dedup ratio
alkali eval --queries queries.json --failures

alkali server start|stop|status   # start is explicit and stays running
alkali serve                      # local HTTP/JSON API on 127.0.0.1:18081
alkali gui                        # Quickshell desktop window (uses the API)
alkali model install|status
```

Search, index, status, model, server, eval, lint and inspect accept `--json`.

A one-shot `index` or `search` starts llama-server only when needed and stops it
when the command finishes (`model.auto_stop = true`). A server you started with
`alkali server start`, or one that was already running, is left alone. Use
`auto_stop = false` or run `alkali server start` if you want a warm server for
repeated searches.
`alkali search --debug` prints the parsed query, the resolved time window,
channel ranks, and per-stage timings.

### HTTP API

`alkali serve` exposes the same core to a GUI or another client. The Quickshell
GUI is just one client: point `alkali gui --ui /path/to/config` at another
Quickshell config, or run `alkali serve` and use any HTTP client. The GUI
process receives `ALKALI_API_URL` and `ALKALI_API_TOKEN`.

```sh
alkali serve --addr 127.0.0.1:18081
# The command prints the exact token path; normally:
token=$(cat "$XDG_RUNTIME_DIR/alkali/api-token")

curl -H "Authorization: Bearer $token" http://127.0.0.1:18081/v1/health
curl -H "Authorization: Bearer $token" http://127.0.0.1:18081/v1/status

curl -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
  -d '{"query":"last year tax return","limit":10}' \
  http://127.0.0.1:18081/v1/search

curl -H "Authorization: Bearer $token" \
  "http://127.0.0.1:18081/v1/preview?path=$HOME/Documents/tax.pdf"

curl -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
  -d '{"full":false,"source":"auto"}' \
  http://127.0.0.1:18081/v1/index
```

Endpoints: `GET /v1/health`, `/v1/status`, `/v1/preview`, `/v1/folders`,
`/v1/types`, `/v1/jobs/{id}`, `/v1/jobs/{id}/events` (SSE);
`POST /v1/search`, `/v1/index`, `/v1/jobs/{id}/cancel`.

The API binds loopback by default, requires a bearer token (written with mode
0600 under the runtime directory), and keeps one warm searcher/server for the
life of `alkali serve`. `--no-auth` is available for local development only.

### Desktop window

`alkali gui` starts an in-process loopback API and launches the Quickshell
window in [`ui/`](ui/). The API and QML layers stay separate; the window only
speaks HTTP/JSON.

```sh
alkali gui
```

The UI is plain QtQuick with its own theme and components. It does not depend
on DMS, Dux Shell or `dux-qml-common`. It is a layer-shell `PanelWindow`
overlay, like a launcher, so it does not tile and needs no compositor window
rule. Press Escape or the close button to quit.

---

## Evaluation

Retrieval quality is measured, not asserted. `alkali eval` takes a JSON file:

```json
[
  {"query": "last year tax return", "expect": ["2025-Form1NPR"]},
  {"query": "screenshot of find and replace", "expect": ["2026-12-07_21-59-14"]},
  {"query": "openmp tasking lecture", "expect": ["openmp-tasking"]}
]
```

and reports recall@1/5/10, MRR, and p50/p95 latency. The development set below
was 10 real queries against 502 real files / 7,434 chunks (Desktop, Documents,
screenshots):

A generated testbed is available for a quick end-to-end check:

```sh
scripts/make-testbed.sh
bin/alkali -c testdata/testbed.config.toml index --full
bin/alkali -c testdata/testbed.config.toml eval --queries testdata/testbed.queries.json --failures
```

| Metric | Result |
|---|---|
| recall@1 | 0.80 |
| recall@5 | 1.00 |
| recall@10 | 1.00 |
| MRR | 0.87 |
| p50 latency | 34–77 ms |
| indexing throughput | 4–6 files/s (text/PDF), 0.4 files/s with OCR |

The one recall@1 miss was a visual ER diagram; it ranked #2 behind a SQL notes
file. That is the expected signal for a reranker or a visual-document model,
not a reason to add more heuristics.

### What to tune, and what not to

Published chunking studies in 2026 found that simple structure-aware or
fixed-window chunking matches or beats semantic/LLM chunking on corpus
retrieval; chunk size and parsing quality matter more than the splitter. Alkali
therefore uses:

- structure-aware boundaries (paragraphs, pages, slides, sheets, functions),
- 1,200-character chunks with 200-character overlap,
- title + path context in the document prefix,
- and **evaluation** before changing those numbers.

Recommended process for a new corpus:

1. Label 20–30 real queries with the path that should answer them.
2. Run `alkali eval` and keep the misses.
3. Change one variable at a time (chunk size, overlap, semantic string handling,
   dim, fusion weights).
4. Keep the change only if recall/MRR improves on the held-out queries.

Tests cover invariants (UTF-8 validity, chunk bounds, query parsing, storage,
wire formats, end-to-end indexing with a fake embedder) and fuzz the chunker,
structured sampler and parser. They do not encode arbitrary thresholds as
expectations.

---

## Configuration

The generated config is at `~/.config/alkali/config.toml`; see
[`config.example.toml`](config.example.toml). Important knobs:

| Key | Default | Notes |
|---|---|---|
| `index.roots` | `["~"]` | Directories to index. |
| `index.max_depth` | `6` | Bounds filesystem walks. |
| `index.skip_hidden` | `true` | Skips dotfiles and dot-directories. |
| `index.skip_other` | `true` | Skips binaries, object files, archives, caches and unknown formats. |
| `index.respect_gitignore` | `true` | In a git repo, uses `git ls-files --exclude-standard`; ignored files are not candidates. |
| `index.max_text_bytes` | 8 MiB | Larger text is summarized and sampled, not fully embedded. |
| `index.max_chunks_per_file` | 512 | Global safety ceiling; plans have smaller budgets. |
| `index.index_code` | `false` | Source code is opt-in. `alkali index --code` enables it for one run. |
| `index.max_code_bytes` | 512 KiB | Large code files are skipped even when code indexing is on. |
| `index.min_image_bytes` | 4 KiB | Icons and thumbnails are skipped. |
| `index.skip_sensitive` | `true` | `.env`, keys, credentials, signature blobs, `.ssh`/`.aws`, secret-looking content. |
| `index.skip_locked` | `true` | Office lock files (`~$…`), swap files, sibling lock markers. |
| `index.pdf_ocr` | `true` | OCR rasterized PDF pages (scans, image-only pages). |
| `index.ocr` | `true` | Tesseract text from images. |
| `index.ocr_images` | `false` | OCR every image? Off by default; visual vectors + EXIF only. |
| `index.ocr_screenshots` | `false` | OCR screenshot-named images only; opt in. |
| `index.ocr_min_confidence` | 55 | Drop low-confidence OCR (handwriting, blur). |
| `candidate.source` | `auto` | `auto` = dsearch ∪ walk; also `dsearch` or `walk`. |
| `model.dim` | `512` | MRL: 128/256/512/768. Rebuild with `--full` to change. |
| `model.parallel` | `0` | llama-server slots; `0` auto-selects from free VRAM. |
| `model.auto_stop` | `true` | Stop a server Alkali started when the command ends. `server start` and pre-existing servers stay up. |
| `model.low_priority` | `true` | Run llama-server under nice so foreground work wins. |
| `model.image_max_tokens` | 280 | Vision budget 70–1120; raise for diagrams/pages. |
| `model.port` | `18080` | Avoids the common 8080. |
| `search.chunk_top_k` | 200 | Chunk candidates before file aggregation. |
| `search.min_confidence` | `0.5` | Drop results below this 0..1 confidence. `0` disables filtering. |
| `search.rrf_k` | 60 | Reciprocal-rank-fusion constant. |
| `search.lexical_weight` | 0.65 | dsearch channel weight. |
| `extract.office_engine` | `auto` | anydoc when installed, native fallback. |
| `extract.pdf_engine` | `auto` | pdf-inspector when installed, Poppler fallback. |

---

## Performance and resource use

On the development machine (RTX 4060 Laptop 8 GB, i7-13700HX):

- Model + projector resident: ~2.3 GB VRAM.
- Query embedding: ~15–40 ms; total search p50 34–77 ms.
- 768-float dot product: **75 ns** single-thread (`BenchmarkDot768`); 512 floats are faster.
- Text indexing: 4–6 files/s; OCR images: ~0.4 files/s.
- Storage: ~2 KiB per chunk at the default 512-d float32 (3 KiB at 768-d).

The vector scan is parallel across cores. At 100k chunks it is still a few
milliseconds; at >1M chunks an ANN layer (HNSW/usearch) becomes worth adding.
That is a deliberate threshold, not a premature dependency.

## Privacy

Everything runs locally. The only network calls are the one-time model/OCR
download and the optional dsearch process (local socket). No telemetry, no
accounts, no uploads.

## XDG layout

- Config: `$XDG_CONFIG_HOME/alkali/config.toml` (default `~/.config/alkali`).
- Data: `$XDG_DATA_HOME/alkali` (default `~/.local/share/alkali`) — SQLite,
  vectors, models, Tesseract data.
- State: `$XDG_STATE_HOME/alkali` (default `~/.local/state/alkali`) — logs.
- Runtime: `$XDG_RUNTIME_DIR/alkali` — server pid/lock; falls back to
  `$XDG_DATA_HOME/alkali/run` when the runtime directory is unavailable.
- Temporary OCR/PDF render files use `$TMPDIR` and are removed immediately.

`ALKALI_CONFIG`, `ALKALI_DATA_DIR` and `ALKALI_STATE_DIR` override the
respective paths.

## Limitations

- Linux-first. The vector mmap and server management are Unix-specific.
- OCR quality depends on Tesseract and language data; only `eng` is downloaded
  by default (add more files to `~/.local/share/alkali/tessdata`).
- Scanned PDFs are rasterized up to a per-file budget; a 1,000-page scan is
  sampled, not fully embedded.
- Timestamps use filesystem mtime. EXIF capture dates are not yet used.
- No reranker yet; top-k recall is high, but top-1 can lose to a strong lexical
  match. A small cross-encoder is the next quality lever.
- Near-duplicate images (slightly different screenshots) are embedded
  separately; only exact byte duplicates share a vector.
- The GUI is an early search/preview window; setup and index progress are still CLI-driven.

## Roadmap

1. GUI setup, folder/file-type selection, and index progress.
2. Reranker (small cross-encoder or EmbeddingGemma-based) for top-1 precision.
3. Perceptual-hash dedup for screenshots and video frames.
4. EXIF/creation-date metadata in the time channel.
5. dsearch watcher event subscription instead of interval rescans.
6. MRL 256-d index profile for large corpora; ANN past ~1M chunks.
7. Optional contextual summaries (Anthropic-style) for long documents.
8. Strata / OpenAI-compatible provider adapter.

## License

MIT. EmbeddingGemma 2 is Apache 2.0; llama.cpp is MIT. dsearch is MIT.
