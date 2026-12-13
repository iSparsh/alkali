# Changelog

## 0.1.0 (2026-12-13)

First public release.

- Local, multimodal semantic search over text, PDFs, images, audio and video.
- EmbeddingGemma 2 Q8_0 through llama.cpp, with 512-d MRL vectors.
- SQLite metadata and an mmap float32 vector store with exact SIMD search.
- Hybrid retrieval: semantic vectors, dsearch keyword hits, filename overlap
  and RRF, ranked by calibrated confidence.
- Confidence threshold with `--min-confidence` and a no-results state.
- PDFs, Office documents, spreadsheets, slides, images, audio and video
  extraction with native fallbacks.
- Local HTTP/JSON API (`alkali serve`) with token auth, preview, status and
  cancellable index jobs.
- Standalone Quickshell overlay (`alkali gui`) with search, previews, loading
  states and the graphite theme.
- One-command installer for apt/pacman/dnf/zypper/apk, optional dsearch,
  Quickshell, llama.cpp, model download, DMS keybind and first index.
- Manifest-based uninstaller.
- MIT licensed.
