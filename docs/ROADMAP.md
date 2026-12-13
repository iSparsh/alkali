# Limitations and roadmap

## Limitations

- Linux-first. The vector mmap and server management are Unix-specific.
- OCR quality depends on Tesseract and language data; only `eng` is installed
  by default. Add more files to `~/.local/share/alkali/tessdata`.
- Scanned PDFs are rasterized up to a per-file budget; a 1,000-page scan is
  sampled, not fully embedded.
- Timestamps use filesystem mtime. EXIF capture dates are stored but not yet
  used as a time-filter source.
- No reranker yet; top-k recall is high, but top-1 can lose to a strong lexical
  match. A small cross-encoder is the next quality lever.
- Near-duplicate images (slightly different screenshots) are embedded
  separately; only exact byte duplicates share a vector.
- The GUI is an early search/preview window; setup and index progress are still
  CLI-driven.

## Roadmap

1. GUI setup, folder/file-type selection, and index progress.
2. Reranker (small cross-encoder or EmbeddingGemma-based) for top-1 precision.
3. Perceptual-hash dedup for screenshots and video frames.
4. EXIF/creation-date metadata in the time channel.
5. dsearch watcher event subscription instead of interval rescans.
6. MRL 256-d index profile for large corpora; ANN past ~1M chunks.
7. Optional contextual summaries for long documents.
8. Strata / OpenAI-compatible provider adapter.
