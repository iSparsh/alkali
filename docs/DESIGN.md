# Design notes

This document records the decisions behind Alkali, the evidence for them, and
the parts that are deliberately unfinished. It is meant to be read before
changing the indexing policy or the search pipeline.

## 1. Problem

Find a file on a Linux machine by describing what is in it:

- "last year tax return" — a PDF, a year, a semantic concept.
- "diffusion final report" — a document whose title may not say "diffusion".
- "the clause about pets in the lease" — a page inside a PDF.
- "where they talk about sleep" — a moment in a recording.
- "a dog on the beach" — a photo, in any language.
- "code: retry a failed call with backoff" — a function in a repo.

The machine already has 20k+ files and a keyword index (dsearch). The missing
piece is meaning and multimodality, not another file walker.

Non-goals for the core: UI, cloud sync, collaborative search, modifying or
uploading files, or replacing dsearch. The CLI, HTTP API and Quickshell window
are separate clients.

## 2. Core and adapters

The domain pipeline (policy, extraction, chunking, embedding orchestration,
fusion, storage) lives in `internal/{config,corpus,extract,index,query,search,
store,vecstore}`. External systems sit behind narrow adapters:

| Adapter | Package | Used for |
|---|---|---|
| dsearch metastore + CLI | `internal/dsearch` | candidate paths and lexical hits |
| llama.cpp server/client | `internal/embed` | model lifecycle and embeddings |
| CLI | `internal/cli` | flags, prompts, terminal output |
| HTTP/JSON | `internal/api` | GUI/API transport |

`internal/core` is the composition root: it constructs the adapters and
exposes `Index`, `OpenSearch`, `Search`, and `Status`. CLI and API call the
Engine, not the adapters. This keeps dsearch/bbolt/subprocess details out of
the indexing and search packages and leaves a clean seam for extracting the
core later. Filesystem walking remains core because it is the fallback source,
not an external service.

## 3. Requirements

| Requirement | Consequence |
|---|---|
| Fully local | local model, local index, no telemetry |
| Fast enough to use interactively | query p50 under ~150 ms; no LLM in the hot path |
| Small enough for an 8 GB laptop GPU | sub-1B quantized embedding model |
| Text + images + audio + video | one shared embedding space |
| Exact strings still work | keyword channel, OCR, filename channel |
| Handles arbitrary home directories | explicit ingestion policy, budgets, observability |
| Reproducible and debuggable | deterministic parser, stored plans, `inspect`/`lint` |

## 4. Why one multimodal embedding space

The alternative is a pipeline: OCR/captioning/ASR → text embedding. That
introduces three failure surfaces and loses non-textual similarity (a photo of a
diagram, a sound, a video frame). EmbeddingGemma 2 puts all modalities into one
768-d space (truncated to 512 by default), so one query vector is compared
against every chunk regardless of modality.

Key model facts used by the implementation:

- 740M parameters total; 270M text backbone, optional 170M vision and 300M
  audio encoders.
- 8,192-token context; 280 tokens per image by default; 25 tokens per second of
  audio; 1 frame per second for video.
- Task prefixes matter. Queries use `task: search result | query: ...`; code
  queries use `task: code retrieval | query: ...`; documents use
  `title: {title} | text: {content}`.
- Matryoshka truncation: 768 → 512 → 256 → 128, re-normalized after slicing.
- Do **not** run in float16; use BF16 or quantized GGUF. Alkali uses Q8_0.
- The llama.cpp server accepts OpenAI-style content arrays for images and
  audio; this was verified against the local build.

Why Q8_0 rather than Q4: embedding quality is cheap to preserve on a 740M model,
and vectors from different quantizations are close but not identical. A corpus
must be indexed and queried with the same weights. Q8_0 keeps one artifact for
text and media and avoids a quality variable that is hard to measure.

## 5. Serving: global llama.cpp

Alkali uses the system `llama`/`llama-server`; it does not vendor a clone.
`parallel` controls server slots and client concurrency (default 0, auto from
free VRAM).
`low_priority` wraps the server in nice; VRAM itself is not preemptible, so
lower `parallel`/`gpu_layers` if the GPU is busy.

`llama-server` has upstream `gemma-embedding2` support (llama.cpp PR #30054),
including `--mmproj`, `/v1/embeddings` with image/audio content parts, and mean
pooling. Strata is faster for large generative models, but the multimodal
embedding endpoint is the path that has been exercised here.

The code talks to any OpenAI-compatible `/v1/embeddings` server. To use Strata
or a remote server:

```toml
[model]
auto_start = false
host = "127.0.0.1"
port = 9931
```

If that server does not accept image/audio content parts, text search still
works; media parts will fail per-part and be counted in `skipped_parts`.

## 6. Index shape

### 5.1 SQLite + flat vectors

SQLite holds:

- `files(path, size, mtime, kind, plan, reason, timings, status, ...)`
- `chunks(file_id, modality, page, start_ms, end_ms, text, vec_off)`
- `chunk_hashes(hash, vec_off, chunk_id)` for dedup
- `meta(key, value)`

Vectors are appended to `vectors.bin`: a 64-byte header, then 64-byte-aligned
float32 vectors. Search mmaps the file and scans it.

Why not a vector database:

- 100k chunks × 512 × 4 B ≈ 200 MB at the default width; a SIMD brute-force
  scan is a few ms.
- Exact results, no recall/latency tradeoff, no index-build lifecycle.
- No external service to install or version.
- The whole index is one SQLite file plus one binary blob; easy to inspect,
  back up, or delete.

At >1M chunks, add an ANN structure behind the same interface. The measure is
query latency and recall on the eval set, not corpus size alone.

### 5.2 Why not one vector per file

A file with 80 pages averages unrelated topics into one vector. Chunks are the
retrieval unit; files are the result unit. The best chunk per file is returned
with page/timestamp, and file scores aggregate the top few chunks.

### 5.3 SIMD

`vecstore.Dot` uses `vek32.Dot` (AVX2 runtime dispatch with a scalar fallback).
Measured on the development machine: **75.36 ns/op** for 768 floats. The scan is
parallelized across cores with per-worker top-k heaps and a merge. A small
per-file cap (4 chunks) prevents one long document from filling the candidate
pool.

## 7. Ingestion policy

Arbitrary file-size caps are a poor primitive: they silently discard the end of
a document and cannot explain themselves. Alkali chooses a **representation
plan** per file and records it.

| Plan | Used for | Behaviour | Budget |
|---|---|---|---|
| `full_text` | prose, markdown, documents | structure-aware chunks | 512 |
| `code` | source files (opt-in) | line windows with overlap; generated/minified and >`max_code_bytes` skipped | 256 |
| `structured_sample` | JSON/CSV/TSV/logs/sheets | schema + evenly spread records/templates | 48–64 |
| `pdf_pages` | PDFs | text pages, rasterize image-only pages, sample across long docs | 768 |
| `image_ocr` | images | image vector + Tesseract text | 16 |
| `media_windows` | audio/video | overlapping 30 s audio windows, sampled frames | 512–768 |
| `metadata_only` | binaries/unknown | path/title only | 1 |

Code indexing is off by default (`index.index_code = false`), matching DigUp.
When enabled, files larger than `index.max_code_bytes` (512 KiB), minified
assets, lockfiles and generated-code banners are skipped. `min_image_bytes`
(4 KiB) skips icons and thumbnails. The file's plan, reason, extract/embed
timings, chunk count and reused count are stored and shown by
`alkali inspect`.

Sensitive and locked files are filtered before chunking: `.env`, key material,
credential stores, `.ssh`/`.aws`/`.gnupg`, signature blobs, office lock markers
and files whose first 16 KiB looks like a private key or secret assignment.
Encrypted PDFs are detected with `pdfinfo` and recorded as skipped rather than
failed. `skip_sensitive` and `skip_locked` default to true.

### 6.1 Structured data

Embedding every row of a 5,000-row CSV or every record of a JSON export is
expensive and retrieves badly: unique numbers and IDs dominate the vector.
The sampler keeps:

- the schema/header,
- a spread of records across the file (not the first N),
- for logs, normalized templates ranked by frequency with one example each.

This is a lossy representation by design. The file remains findable by name and
by the sampled content; exact lookup belongs to the keyword channel (dsearch)
and the original file.

### 6.2 Chunking

Current defaults: 1,200 characters, 200 overlap, recursive boundaries
(paragraph → line → sentence → word). Code: 80 lines, 10 overlap.

Research context (2026):

- A SIGIR 2026 reproduction found simple structure-based methods match or beat
  LLM-guided chunking for in-corpus retrieval; contextualized chunking helps
  corpus retrieval but can hurt in-document retrieval.
- A multi-objective study found expensive chunkers rarely give consistent gains
  over simple ones; the best choice depends on model, corpus and metric.
- Chroma's chunking evaluation and several 2026 replications find chunk size and
  overlap move recall more than the splitter, and parsing errors dominate.
- Anthropic-style contextual retrieval (an LLM writes a short document context
  per chunk) reduces top-20 failures substantially, but costs one LLM call per
  chunk and must be re-run when the chunker changes.

Alkali therefore does the cheap 80%: structure-aware boundaries and a
`title: ... | text: ...` document prefix. It does not call an LLM per chunk. If
the eval set shows recall@20 is high but ranking is poor, add a reranker before
adding contextual summaries.

Semantic chunking is not used: it requires embedding every sentence, makes
boundaries model-dependent, and has not shown consistent gains in the cited
studies.

### 6.2.1 Long documents: card plus sample

A file is never embedded as one prompt. Text chunks are ~1,200 characters
(about 300 tokens), and batches are capped at ~1,800 estimated tokens so they
fit `n_batch`.

When a document exceeds its chunk budget (or a text file exceeds
`max_text_bytes`), Alkali emits one **extractive document card**:

- title and path,
- section headings,
- opening sentences,
- frequent meaningful terms (stopword-filtered).

Then it spends the rest of the budget on `sampleChunks`: first two, last one,
headings, and an even spread through the document. For PDFs, pages are sampled
across the whole file; scanned PDFs rasterize a spread of pages rather than only
the first N. The card is stored as a normal text chunk (`Summary — …`) so the
file has a global vector and its snippet reads like a description.

This is not an LLM summary. It is deterministic, costs one embedding, and can be
replaced by a generative summarizer later if an eval shows it is worth the
latency/VRAM. It solves the failure mode where a 500-page PDF contributes 500
local chunks but no representation of the whole document.

### 6.3 Deduplication

`chunk_hashes` maps a normalized content hash to one vector. When a chunk's
content repeats (PDF headers/footers, license blocks, repeated table rows), the
row is inserted with the existing `vec_off` and the model is not called.

Tradeoff: text dedup hashes content only, not the document title. A chunk shared
across two files reuses the vector produced under the first file's title prefix.
The filename channel separately preserves file-level distinction. This is
acceptable for boilerplate and avoids losing the main benefit.

The measured reuse on a real 502-file corpus was ~4.8%. Exact byte dedup also
applies to images, frames and audio windows.

### 6.4 Scanned PDFs and OCR

- Text pages use `pdftotext` (poppler) and become text chunks with page numbers.
- Pages with little or no text are rasterized (`pdftoppm`, JPEG, max 1400 px),
  embedded visually, and **OCR'd** with Tesseract when `pdf_ocr` is enabled, so
  scans gain exact-text chunks as well as visual vectors.
- Pages whose text layer is garbled (private-use glyphs, math noise, broken
  font encoding) are treated as image pages and routed to the raster/OCR path.
- Image OCR can be disabled with `ocr_images = false` for visual-only indexes;
  PDF pages still use `pdf_ocr`.
- OCR text is accepted only when Tesseract's mean word confidence is at least
  `ocr_min_confidence` (default 55). Handwritten pages usually score in the
  20s; they keep their image vector but do not inject garbage text into the
  index.
- A fully scanned PDF is sampled across the document, not cut off after the
  first N pages; the visual budget is capped so a 1,000-page scan does not take
  hours.
- Images get an image vector plus Tesseract text, so a screenshot is findable
  both by what it shows and by exact strings in it.
- OCR language data is downloaded once to `~/.local/share/alkali/tessdata`.

## 8. Query understanding

The parser is deterministic (regex + date arithmetic), not an LLM:

- **Time**: last/this/past year/month/week, yesterday/today, `in 2024`, bare
  years, quarters, `March 2025`, `last 30 days`, `before/after/since`.
- **Types**: pdf, screenshot/photo/image, video, audio/recording, spreadsheet,
  slide/presentation, document, code, note.
- **Code**: `code:` prefix switches the query prefix and hard-filters to code.
- **Phrases**: double-quoted strings are kept for the lexical channel.

Time is a **soft boost**, not a hard filter, because a 2025 tax return is often
modified in 2026. The resolved year is appended to the semantic query so the
document content containing "2025" also ranks higher. Explicit `--after` /
`--before` are hard filters.

## 9. Fusion

Three channels produce file-level ranks:

1. **Semantic**: top 200 chunks from the vector scan, aggregated per file
   (max + 0.35×second + 0.15×third), top 4 chunks per file.
2. **Keyword**: `dsearch search <query> --json`, top 150, path-mapped to indexed
   files. One fuzzy retry if there are no hits.
3. **Filename**: token overlap against path and title, plus a large boost for
   the exact query phrase.

Reciprocal-rank fusion (`k=60`) combines them. Then:

- time window boost (`1.12×`) for matching mtime, smaller boosts for a year in
  the name or proximity;
- type boost (`1.08×`) for parsed kinds/extensions;
- best chunk fetched for the snippet, page or timestamp.

RRF was chosen over score normalization because the channels have incomparable
score scales. Weights are config values, not hard-coded.

Fusion also computes a user-facing confidence in 0..1:

- `0.65 × best chunk cosine` for the semantic channel;
- `+0.25` when dsearch returns the file, `+0.10` when the filename matches;
- a `0.55` floor for exact keyword/name hits without a semantic vector.

Results are sorted by confidence first, RRF second, and anything below
`search.min_confidence` (default `0.5`) is dropped. A fuzzy dsearch retry only
contributes hits above `0.02`; the fuzzy channel otherwise returns thousands of
near-random paths. This is a UI safeguard, not a reranker: semantic-only
results need a high cosine to survive.

## 10. Evaluation

`alkali eval` takes a JSON query set and reports recall@1/5/10, MRR and p50/p95
latency. The development set on 502 real files / 7,434 chunks scored:

- recall@1 0.80, recall@5 1.00, recall@10 1.00, MRR 0.87
- p50 34–77 ms depending on page cache and dsearch

The single top-1 miss was a visual ER diagram behind a strong SQL notes match.
That is a reranker/visual-document problem, not a chunker problem.

Why not more tests for every heuristic: thresholds are corpus-dependent. The
test suite asserts invariants and wire formats, fuzzes parsers/chunkers, and
includes an end-to-end pipeline test with a deterministic fake embedder. The
golden query set is the quality contract; it lives with the user's private
corpus and is not committed.

For a new corpus:

1. Label 20–30 queries with the expected path.
2. Keep a held-out subset.
3. Compare one change at a time (chunk size, dim, fusion weights, parsing).
4. Report recall/MRR with the same query set and latency budget.

A future improvement is paired bootstrap confidence intervals for A/B
comparisons; 10 queries is enough to catch regressions, not to prove a 1-point
gain.

## 11. Failure modes and observability

Known failure modes and the intended response:

| Symptom | Diagnosis | Response |
|---|---|---|
| A data export generated thousands of chunks | plan was `full_text`/`structured_sample` with a high budget | `alkali lint`, lower the plan budget or sample |
| Vector file much larger than live chunks | interrupted/full reindexes leave orphans | `alkali index --full` compacts |
| A file is unfindable | `alkali inspect` shows `metadata_only` or an error | add a reader or exclude it |
| Screenshot text missing | OCR data or Tesseract missing | `alkali model install`, check `tessdata` |
| Top-1 is wrong but top-5 is right | lexical/semantic ranking conflict | reranker or adjust fusion |
| Server fails to start | old llama.cpp without `gemma-embedding2` | rebuild with `scripts/setup-llama.sh` |

`alkali status` shows files, chunks, unique vs reused vectors, plan counts,
model files and server health. `alkali lint` surfaces capped files, errors,
metadata-only files and dedup ratio. Every file row stores extract/embed
timings, so slow formats are visible.

## 12. Alternatives considered

- **File-walk only, no dsearch**: simpler, but duplicates the user's existing
  index and loses the Bleve keyword channel.
- **Bleve for vectors**: Bleve is a text index; approximating vectors there
  would add complexity without SIMD control.
- **DuckDB/Postgres/pgvector**: operationally heavier, no benefit at this scale.
- **A generative VLM for captions**: slower, lossy, and unnecessary when the
  embedding model already aligns modalities.
- **One model per modality**: better specialist scores possible, but two spaces
  and a translation step; worse product shape.
- **LLM query parser**: higher latency and nondeterminism for a problem that
  regex + date arithmetic solves for common phrasings. Revisit for complex
  natural-language filters if eval demands it.
- **Semantic chunking**: evidence is mixed; cost is model-dependent boundaries
  and per-sentence embeddings. Revisit with an eval that shows a recall gain.

## 13. Scale path

- 0–1M chunks: current exact SIMD scan.
- 1M–10M: int8/binary quantization + two-stage scan (coarse int8, rescore
  float32), or HNSW/usearch behind the `Searcher` interface.
- Very large media libraries: perceptual-hash dedup, scene-change sampling,
  and optional transcript/ASR sidecar for exact audio text.
- Multiple machines: export the SQLite + vector file; there is no server state.

## 14. Open questions

- Does a small reranker improve top-1 enough to justify the extra VRAM/latency?
- Is 1,200 chars the best chunk size for this model, or 2,000–3,000 (the model
  supports 8K tokens)?
- Does MRL 256 lose enough quality on visual documents to matter? The model
  card says ~95% retention on image/video/speech; measure on the user's corpus.
- Should near-duplicate screenshots share a vector by perceptual hash? Likely
  yes for screenshot-heavy corpora.
- Can dsearch watcher events replace interval rescans without coupling to its
  IPC protocol?
