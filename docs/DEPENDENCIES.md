# Dependency audit

This is the runtime and install-time dependency set after the ship-readiness
pass. The goal is one embedding engine, one local metadata store, standard
media/PDF tools, and no desktop-shell framework requirement.

## Go modules

All direct modules are used:

| Module | Used by | Why |
|---|---|---|
| `github.com/BurntSushi/toml` | config | read/write `config.toml` |
| `github.com/spf13/cobra` | CLI | command tree and flags |
| `github.com/viterin/vek` | vecstore | SIMD dot products |
| `go.etcd.io/bbolt` | dsearch adapter | read dsearch's metastore |
| `modernc.org/sqlite` | store | pure-Go SQLite, no CGO |
| `golang.org/x/sys` | embed | process/group/flock syscalls |
| `github.com/rwcarlsen/goexif` | extract | image EXIF metadata |
| `github.com/mattn/go-isatty` | CLI | real TTY detection |
| `github.com/cespare/xxhash/v2` | index | content chunk dedup |

`go mod tidy` leaves the graph unchanged.

## Required external tools

| Tool | Used for | Missing behavior |
|---|---|---|
| `llama` or `llama-server` | EmbeddingGemma 2 inference | cannot embed or index |
| `pdftotext`, `pdftoppm`, `pdfinfo` | PDF text and page rasterization | PDF-native path degrades |
| `ffmpeg`, `ffprobe` | image conversion, audio/video windows | media degrades to name-only |
| `tesseract` + `eng.traineddata` | scanned PDF and optional image OCR | OCR text missing; visual vectors remain |
| `git` | source install, `.gitignore` handling | source install fails; walk loses gitignore rules |
| `curl` or `wget` | model/source downloads | installer cannot bootstrap |
| Go 1.26+ | building from source | cannot build |

## Optional tools

| Tool | Used for | Missing behavior |
|---|---|---|
| `dsearch` | exact-word channel + metastore candidates | walk-only candidates, no lexical channel |
| `quickshell` | `alkali gui` overlay | CLI/API still work |
| `anydoc` | Office extraction | native Office readers |
| `pdf2md`, `detect-pdf` | cleaner PDF extraction | Poppler + native PDF path |
| `gum` | installer prompts only | plain prompts |
| `dms` | optional Alt+Shift+L keybind | no keybind is written |
| `xdg-open` | GUI Open button | Open action fails |

## Build-only tools

Only needed when `install.sh` must build llama.cpp:

`cmake`, a C/C++ toolchain, `pkg-config`/`pkgconf`, and libcurl development
headers. A distribution `llama-cpp` package is preferred when it provides a
working server; otherwise the installer builds a pinned source checkout.

## Removed or avoided dependencies

- **DMS / Dux Shell / `dux-qml-common`**: removed from the GUI. The window is
  plain QtQuick + Quickshell; DMS is only detected for an optional keybind.
- **Qt5Compat**: removed in favor of `QtQuick.Effects` (part of
  `qt6-declarative`).
- **npm and cargo**: not part of the install path. They are only needed if a
  user explicitly runs `scripts/install-engines.sh`.
- **`face_detect` config key**: dead setting removed.
- **Python, `jq`, `sqlite3` CLI**: not runtime dependencies. JSON is handled
  by the Go binary, SQLite is embedded, and the installer parses simple JSON
  with grep/awk.

## Fallback chain

```
candidates: dsearch metastore ∪ filesystem walk
lexical:    dsearch, or disabled
office:     anydoc, or native readers
PDF:        pdf-inspector, or Poppler + raster
OCR:        Tesseract, or visual-only
embeddings: llama.cpp + EmbeddingGemma 2
GUI:        Quickshell overlay, or CLI/HTTP API
```

## Installer

`install.sh` maps these packages per distro (`apt`, `pacman`, `dnf`, `zypper`,
`apk`), skips packages already installed, only asks for sudo when a package
actually needs installing, and removes temporary gum/build files on exit.
`uninstall.sh` reads `$XDG_DATA_HOME/alkali/install.tsv` and removes only the
binary, config, data, runtime state, models and keybind that the installer
created. System packages are intentionally left alone because they are shared.
