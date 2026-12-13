# Alkali

<p align="center"><img src="assets/alkali-icon.svg" width="112" alt="Alkali icon"></p>

[![CI](https://github.com/iSparsh/alkali/actions/workflows/ci.yml/badge.svg)](https://github.com/iSparsh/alkali/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Local, multimodal semantic search for the files already on your machine.

Ask for *"last year's tax return"*, *"the diffusion final report"*, or
*"a dog on a beach"* and get the file, the PDF page, or the moment in an audio
or video file. Everything runs locally.

<!-- Demo video goes here after approval. -->

## Features

- Semantic search over text, PDFs, Office documents, images, audio and video
  in one shared embedding space.
- Hybrid retrieval: semantic vectors, dsearch keyword hits, filename overlap
  and reciprocal-rank fusion.
- Understands time, file type and code hints in the query.
- Confidence-ranked results, a configurable threshold, and a no-results state.
- PDF page and media timestamp results, not just filenames.
- Local HTTP/JSON API and a standalone Quickshell overlay.
- One-command installer and a manifest-based uninstaller.
- CLI-first, no telemetry, no accounts, no uploads.

## Requirements

| Required | Optional |
|---|---|
| Linux | `dsearch` for exact-word search and its metastore |
| `llama.cpp` (`llama` or `llama-server`) | Quickshell for the desktop overlay |
| EmbeddingGemma 2 GGUF (~825 MiB) | `anydoc` / `pdf2md` for cleaner Office/PDF extraction |
| Poppler, FFmpeg, Tesseract | `gum` for the installer's prompts |
| Go 1.26+ when building from source | |

The installer handles the required packages and the model download. See
[`docs/DEPENDENCIES.md`](docs/DEPENDENCIES.md) for the full dependency audit and
fallback chain.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/install.sh | sh
```

The installer detects your distro and package manager, asks before installing
optional pieces, downloads the embedding model, and can build the first index.

```sh
# CLI only
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/install.sh | sh -s -- --no-gui

# Install now, index later
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/install.sh | sh -s -- --no-index
```

Uninstall:

```sh
curl -fsSL https://raw.githubusercontent.com/iSparsh/alkali/main/uninstall.sh | sh
```

Manual build:

```sh
git clone https://github.com/iSparsh/alkali.git && cd alkali
scripts/setup-llama.sh          # uses a global llama; --build only if absent
go build -o bin/alkali ./cmd/alkali
bin/alkali doctor
```

## Quick start

```sh
alkali                      # first-run setup: folders, model, first index
alkali search "last year tax return"
alkali search "dog on a beach" --type image
alkali search "budget spreadsheet" --ext xlsx --limit 5
alkali gui                  # optional Quickshell overlay
alkali serve                # local HTTP/JSON API
```

## Notes

- Linux-first. The vector mmap and server management are Unix-specific.
- The first install downloads about 825 MiB of model files.
- Source code is excluded by default; opt in with `alkali index --code`.
- A one-shot `index` or `search` starts llama-server only while it is needed.
  Use `alkali server start` or `model.auto_stop = false` for a warm server.
- dsearch, Quickshell and the Firecrawl extractors are optional; Alkali has
  working fallbacks without them.

## Documentation

| Topic | Link |
|---|---|
| Architecture and design | [`docs/DESIGN.md`](docs/DESIGN.md) |
| Configuration and XDG layout | [`docs/CONFIGURATION.md`](docs/CONFIGURATION.md) |
| HTTP API | [`docs/API.md`](docs/API.md) |
| Dependencies and fallbacks | [`docs/DEPENDENCIES.md`](docs/DEPENDENCIES.md) |
| Evaluation and tuning | [`docs/EVALUATION.md`](docs/EVALUATION.md) |
| Benchmarks | [`docs/BENCHMARKS.md`](docs/BENCHMARKS.md) |
| Model research notes | [`docs/RESEARCH.md`](docs/RESEARCH.md) |
| GUI notes and swapping the UI | [`ui/README.md`](ui/README.md) |
| Limitations and roadmap | [`docs/ROADMAP.md`](docs/ROADMAP.md) |
| Changelog | [`CHANGELOG.md`](CHANGELOG.md) |

Development:

```sh
make build
make test
make race
```

## Status

The core is working and tested on a real home directory. Text, PDF, image, OCR,
audio and video paths are implemented; the GUI is an early search/preview
window. See the [roadmap](docs/ROADMAP.md) for what is still missing.

## License

MIT. EmbeddingGemma 2 is Apache 2.0; its model card and license live with the
model files.
