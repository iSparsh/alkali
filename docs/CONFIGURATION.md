# Configuration

The generated config is `~/.config/alkali/config.toml`. See
[`config.example.toml`](../config.example.toml) for every key and comment.

```sh
alkali init                  # write the default config
alkali setup                 # re-run the interactive setup wizard
```

## Important keys

| Key | Default | Notes |
|---|---|---|
| `index.roots` | `["~"]` | Directories to index. |
| `index.max_depth` | `6` | Bounds filesystem walks. |
| `index.skip_hidden` | `true` | Skips dotfiles and dot-directories. |
| `index.skip_other` | `true` | Skips binaries, objects, archives, caches and unknown formats. |
| `index.respect_gitignore` | `true` | Uses `git ls-files --exclude-standard` in repositories. |
| `index.max_text_bytes` | 8 MiB | Larger text is summarized and sampled. |
| `index.max_chunks_per_file` | 512 | Global safety ceiling; plans have smaller budgets. |
| `index.index_code` | `false` | Source code is opt-in (`alkali index --code`). |
| `index.max_code_bytes` | 512 KiB | Large code files are skipped. |
| `index.min_image_bytes` | 4 KiB | Icons and thumbnails are skipped. |
| `index.skip_sensitive` | `true` | `.env`, keys, credentials, signatures, `.ssh`/`.aws`, secret-looking content. |
| `index.skip_locked` | `true` | Office lock files, swap files and lock markers. |
| `index.pdf_ocr` | `true` | OCR rasterized PDF pages. |
| `index.ocr` | `true` | Tesseract text from images. |
| `index.ocr_images` | `false` | OCR every image; off by default. |
| `index.ocr_screenshots` | `false` | OCR screenshot-named images; opt in. |
| `index.ocr_min_confidence` | 55 | Drop low-confidence OCR. |
| `candidate.source` | `auto` | `auto` = dsearch ∪ walk; also `dsearch` or `walk`. |
| `model.dim` | `512` | MRL: 128/256/512/768. Rebuild with `--full` to change. |
| `model.parallel` | `0` | Slots; `0` auto-selects from free VRAM. |
| `model.auto_stop` | `true` | Stop a server Alkali started when a command ends. |
| `model.low_priority` | `true` | Run llama-server under `nice`. |
| `model.image_max_tokens` | 280 | Vision budget 70–1120. |
| `model.port` | `18080` | Avoids the common 8080. |
| `search.chunk_top_k` | 200 | Chunk candidates before file aggregation. |
| `search.min_confidence` | `0.5` | Drop results below this 0..1 confidence. `0` disables. |
| `search.rrf_k` | 60 | Reciprocal-rank-fusion constant. |
| `search.lexical_weight` | `0.65` | dsearch channel weight. |
| `extract.office_engine` | `auto` | anydoc when installed, native fallback. |
| `extract.pdf_engine` | `auto` | pdf-inspector when installed, Poppler fallback. |

## XDG layout

- Config: `$XDG_CONFIG_HOME/alkali/config.toml` (default `~/.config/alkali`).
- Data: `$XDG_DATA_HOME/alkali` (default `~/.local/share/alkali`) — SQLite,
  vectors, models, Tesseract data.
- State: `$XDG_STATE_HOME/alkali` (default `~/.local/state/alkali`) — logs.
- Runtime: `$XDG_RUNTIME_DIR/alkali` — server pid/lock; falls back to
  `$XDG_DATA_HOME/alkali/run`.
- Temporary OCR/PDF render files use `$TMPDIR` and are removed immediately.

`ALKALI_CONFIG`, `ALKALI_DATA_DIR` and `ALKALI_STATE_DIR` override the
respective paths.

## Privacy

Everything runs locally. The only network calls are the one-time model/OCR
download and the optional dsearch process (local socket). No telemetry, no
accounts, no uploads.
