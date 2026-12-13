# Research notes

Sources consulted while choosing the model, ingestion policy and evaluation
method. Links are kept here so future changes can be checked against the same
evidence.

## Model

- **EmbeddingGemma 2 launch** — Google DeepMind, Oct 2026:
  <https://blog.google/innovation-and-ai/technology/developers-tools/embeddinggemma-2/>
  - 740M parameters, 270M text backbone, 170M vision + 300M audio encoders.
  - One 768-d space for text, code, images, video, audio; 8K context.
  - MRL truncation to 512/256/128; BF16 or quantized, not FP16.
- **Model card** — <https://huggingface.co/google/embeddinggemma-2>
  - Task prefixes: `task: search result | query: ...`,
    `title: {title} | text: {content}`, `task: code retrieval | query: ...`.
  - Image budget 280 tokens, audio 25 tokens/s, video 1 fps.
- **Technical report** — <https://arxiv.org/abs/2610.37364>
- **llama.cpp support** — PR #30054 (`gemma-embedding2`, text+vision+audio),
  and the `/v1/embeddings` content-array shape discussed in issue #30082:
  <https://github.com/ggml-org/llama.cpp/pull/30054>
- **GGUF** — <https://huggingface.co/ggml-org/embeddinggemma-2-GGUF>

Why it won: sub-1B, shared multimodal space, Apache 2.0, verified local
llama.cpp path. Larger specialists (Jina v4, Qwen3-VL-Embedding, ColPali) were
rejected for the default because of compute, VRAM or multi-vector storage.

## Chunking and ingestion

- **SIGIR 2026 chunking reproduction** —
  <https://dl.acm.org/doi/10.1145/3805712.3808575>
  - Simple structure-based methods match or beat LLM-guided chunking for
    in-corpus retrieval; contextualized chunking helps corpus retrieval but can
    hurt in-document retrieval.
- **Multi-objective chunking study** — <https://arxiv.org/html/2608.16586>
  - Expensive methods rarely give consistent gains; best strategy depends on
    model, corpus, metric and operational cost.
- **Chroma chunking evaluation** — <https://research.trychroma.com/evaluating-chunking>
  - Chunk size and overlap can move recall more than the splitter; overlap
    helps but enlarges the index.
- **Anthropic contextual retrieval** — <https://www.anthropic.com/news/contextual-retrieval>
  - Prepending an LLM-written document context cuts top-20 failures from 5.7%
    to 2.9% with contextual BM25; cost is one LLM call per chunk.
- **Late chunking** — <https://arxiv.org/abs/2409.04701>
  - Long-context token pooling helps, but needs token-level access; the
    llama.cpp embeddings endpoint returns pooled vectors, so this was not
    adopted.
- **LangChain chunking guide** — <https://docs.langchain.com/oss/python/langchain/chunking>
  - Structure-aware splitting, metadata on chunks, small-to-big retrieval.
- **Databricks RAG pipeline guide** — <https://docs.databricks.com/aws/en/generative-ai/tutorials/ai-cookbook/quality-data-pipeline-rag>
  - Parsing quality, deduplication (LSH), metadata, chunking boundaries.
- **Unstructured RAG ingestion** — <https://unstructured.io/insights/rag-systems-best-practices-unstructured-data-pipeline>
  - Treat parsing as a first-class constraint; one topic per chunk; preserve
    table/header structure.

Implications adopted:

- Keep chunking simple and structure-aware; do not use semantic chunking.
- Spend effort on parsing (PDFs, OOXML, OCR) and dedup instead.
- Add deterministic title/path context; do not call an LLM per chunk yet.
- Sample structured data instead of embedding every row.
- Store the representation decision so it can be audited.

## Evaluation

- **BEIR** — <https://github.com/beir-cellar/beir>
  - Recall@k / nDCG evaluation for heterogeneous retrieval.
- **MTEB** — <https://github.com/embeddings-benchmark/mteb>
  - Model-level benchmarks; not a substitute for a local query set.
- **Chunking evaluation code** — <https://github.com/casparil/chunking-eval>
  - Multi-objective comparison of chunkers, retrieval quality and throughput.

Implications adopted:

- `alkali eval` reports recall@1/5/10, MRR and latency.
- The development query set is private to the corpus; the repo ships the format,
  not the user's queries.
- Changes should be paired with a held-out query set and one variable at a time.
- The test suite asserts invariants and wire formats, not corpus-dependent
  thresholds; fuzzing covers parser/chunker edge cases.

## PDF parsing

- **Docling/Marker/MinerU/PyMuPDF4LLM comparison (2026)** —
  <https://docling.org/compare> and
  <https://andrew.ooo/answers/best-open-source-pdf-parsers-for-rag-2026/>
  - Text-layer readers are ~0.03–0.7 s/page; Docling default ~1.8–6.6 s/page on
    CPU; Marker ~90 s/page on CPU but much faster on GPU; MinerU CPU ~6 s/page.
  - Docling is MIT and layout/table aware; Marker has strong GPU throughput but
    weight-licence terms; MinerU is strongest for formulas/complex layouts.
- **olmOCR-bench / parser evaluations** — <https://github.com/allenai/olmocr>
  - Tables, reading order and scans are where text-layer extraction loses.
  - Every parser that only reads the text layer lands around 29–44% on the
    full benchmark; a local layout parser is justified for hard PDFs, not for
    clean born-digital ones.
- **Measured locally**: `pdftotext -layout` on a 371-page book took ~2.2 s; on a
  60-page form ~0.3 s. The 371-page book's text layer is glyph-garbage, which is
  why Alkali now detects unusable text and routes that page to raster+OCR.

Implication: keep Poppler for speed and born-digital PDFs; add OCR fallback for
scans/garbled pages; make a layout parser (Docling) an optional engine for
table/multi-column documents rather than a default dependency.

## Chunking evidence

- **Chroma evaluation** — <https://research.trychroma.com/evaluating-chunking>
  - 200–400-token chunks were competitive; large overlap rarely helps.
- **Multi-objective chunking 2026** — <https://arxiv.org/html/2608.16586>
  - Expensive/semantic chunkers rarely produce robust gains; chunking is a
    multi-objective tradeoff (recall, context, index size, throughput).
- **256-token / 25%-overlap study** — <https://journal.50sea.com/index.php/IJIST/article/download/2053/3620/26439>
  - 256/64 gave the best recall/F1 balance in that setup; no-overlap was lower.
- **Chunk size surveys** — <https://broadrouter.com/blog/rag-chunk-size-overlap>
  - 256–512 tokens for factoid retrieval; 1,024 or page-level for analytical
    questions; no universal best size.

Alkali's 1,200 characters is roughly 300 tokens for English prose, with 200
characters (~17%) overlap: inside the published range, but deliberately a
starting point, not a proven optimum for this corpus. Treat it as a tunable
hyperparameter and validate with `alkali eval` before changing.

## Model capabilities used by the design

- Interleaved text + image/audio/video in one embedding:
  <https://gemma.ai/models/embeddinggemma/multimodal>
- Image soft-token budget 70–1120; video 140 tokens/frame; audio 25 tokens/s:
  <https://gemma.ai/models/embeddinggemma/model-card-v2>
- MRL 768/512/256/128; 256 retains most quality but multimodal loss is larger:
  <https://9io.ai/blog/embeddinggemma-2-multimodal-search>

Not yet used: interleaved page-image + OCR embeddings, multi-frame video clip
embeddings, and a 256-d index profile. They are plausible next improvements,
but need an eval comparison before becoming defaults.

## Serving

- llama.cpp `llama-server` is used because EmbeddingGemma 2 multimodal support
  landed upstream and was verified locally.
- Strata can serve the same model through an OpenAI-compatible endpoint, but the
  multimodal content-part behaviour must be verified for the installed version.
  Alkali's client is provider-agnostic at the HTTP level.

## Firecrawl extraction engines (examined 2026)

- **pdf-inspector** — <https://github.com/firecrawl/pdf-inspector>
  - Rust, MIT, local. Classifies text/scanned/image/mixed in ~10–50 ms, returns
    per-page OCR routing, extracts positioned text, multi-column order, tables
    and Markdown, optional local PP-OCRv6.
  - Local tests: ECE 12 pages 114 ms; 86-page financial report 3.87 s; 60-page
    tax form 686 ms; Trefethen 371-page glyph-broken book correctly identified
    as `image_based` in 244 ms; handwritten Math 521 scan as `scanned`.
- **anydoc** — <https://github.com/firecrawl/anydoc>
  - Rust, MIT, local. Converts doc/docx/ppt/pptx/xls/xlsx/odt/ods/odp/rtf/epub/
    csv/pdf to GitHub-flavored Markdown; tables, notes, equations, assets.
  - Local tests: DOCX 13 ms, XLSX 15 ms, CSV 6 ms; ECE PDF 78 ms; financial PDF
    3.6 s; scanned PDF returns `NeedsOcr`.
  - No local OCR; its hosted OCR sends files to Firecrawl. Alkali uses it only
    for text/office extraction and keeps scans local.
- **Default policy**: `extract.office_engine=auto` uses anydoc; `pdf_engine=auto`
  uses pdf2md/detect-pdf when there are no OCR pages, otherwise Poppler + raster
  + Tesseract. Native readers are always the fallback.
