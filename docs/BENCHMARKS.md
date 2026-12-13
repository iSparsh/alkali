# Benchmarks

These are development-machine numbers, not a leaderboard. They exist to make
regressions visible and to justify the architecture choices.

## Machine

- CPU: 13th Gen Intel i7-13700HX (24 threads)
- GPU: NVIDIA RTX 4060 Laptop, 8 GB VRAM
- RAM: 29 GB
- OS: Linux, CUDA 13.5
- llama.cpp: built from `ggml-org/llama.cpp` master (Oct 2026 or later),
  `GGML_CUDA=ON`
- Model: `ggml-org/embeddinggemma-2-GGUF` Q8_0 (295.5 MiB) +
  `mmproj Q8_0` (529.1 MiB)

## Vector math

`internal/vecstore` benchmark (`BenchmarkDot768`):

```
BenchmarkDot768-24    16041277    75.36 ns/op
```

That is one 768-float dot product per 75 ns on one core. A 100k-chunk scan is
therefore ~7.5 ms of raw math single-threaded, before parallelization.

## Model and search latency

| Operation | Measured |
|---|---|
| First text embedding request (cold) | ~230 ms |
| Short-query embedding (warm) | ~15–40 ms |
| Image embedding (640×480 JPEG) | ~440 ms cold, ~150–250 ms warm |
| Audio embedding (5 s WAV) | ~155 ms |
| Query end-to-end p50 (502 files, 7,434 chunks, dsearch on) | 34–77 ms |
| Query end-to-end p95 | 77 ms |

End-to-end includes query parse, embedding, vector scan, dsearch process,
filename scoring and fusion.

## Indexing

Real corpus: 502 files / 7,434 chunks across Desktop, Documents and screenshots.

| Phase | Throughput |
|---|---|
| Text + PDF pages (first 300 files, 4,801 chunks) | ~4.1 files/s |
| Documents text + PDFs (180 files, 2,482 chunks) | ~4.2 files/s |
| Screenshots with OCR (17 files, 46 chunks) | ~0.4 files/s |
| Exact-chunk reuse | 4.8% of chunk rows |
| Storage | 20.8 MiB for 7,434 chunks (measured at 768-d f32; ~14 MiB at the 512-d default) |

OCR is the slow path (Tesseract per image). Without OCR, images are ~0.3–0.7 s
each.

PDF timing on the same machine:

| PDF | Result |
|---|---|
| 371-page book, born-digital | ~2.3 s `pdftotext`, 499 chunks, ~6 s embedding |
| 60-page tax form | ~0.3 s `pdftotext`, 368 chunks, ~5 s first embedding |
| scanned PDF | raster + OCR adds roughly 0.5–1 s/page; pages sampled/capped |

Code indexing is off by default; opt-in with `--code`, skipping generated and
oversized files.

## Retrieval quality (development query set)

10 queries, expected paths labeled by hand, run with `alkali eval`:

| Metric | Before indexing the missing visual | After |
|---|---|---|
| recall@1 | 0.80 | 0.80 |
| recall@5 | 0.90 | 1.00 |
| recall@10 | 0.90 | 1.00 |
| MRR | 0.82 | 0.87 |
| p50 latency | 69 ms | 34–77 ms |

The one top-1 miss was an ER diagram image ranking #2 behind a strong SQL notes
match. This is the intended signal: top-5 recall is high, ranking is the next
lever (reranker), not more indexing heuristics.

Generated testbed (`scripts/make-testbed.sh`): 8 files / 17 chunks covering
text, CSV, PDF, image, audio and video, recall@1 1.00, p50 24 ms. It is a smoke
test, not a quality benchmark.

## Interpreting the numbers

- **Do not compare across machines or model quantizations.** Vectors from Q8_0
  and Q4 differ; an index must be built and queried with the same weights.
- **Page cache matters.** Repeated queries are faster because `vectors.bin` is
  memory-mapped and warm.
- **dsearch adds ~20–40 ms.** Disable with `--no-lexical` to measure the semantic
  path alone.
- **OCR dominates screenshot indexing.** That is expected; it is a one-time cost
  per file and incremental thereafter.

## Firecrawl external engines (local tests)

| Input | Engine | Time |
|---|---|---:|
| ECE 759 report, 12 pages | pdf-inspector | 114 ms |
| 86-page financial report | pdf-inspector | 3.87 s |
| 60-page tax form | pdf-inspector | 686 ms; 5 OCR pages |
| DOCX | anydoc | 13 ms |
| XLSX | anydoc | 15 ms |
| CSV | anydoc | 6 ms |

The default path uses these when installed and falls back to Poppler/native.
Scanned PDFs still use raster + Tesseract + vision.

## Ingestion parallelism

- File extraction workers: `index.workers` (default 8).
- Embedding slots: `model.parallel` (default 0 = auto from free VRAM,
  reserve 2 GiB, cap 4).
- SQLite WAL still has one writer; a dedicated commit path serializes DB and
  vector writes. Workers only extract/embed and hand prepared chunks to it.
- Video uses scene-change frames; audio skips near-silent windows via RMS VAD.
