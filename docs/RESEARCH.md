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

## Serving

- llama.cpp `llama-server` is used because EmbeddingGemma 2 multimodal support
  landed upstream and was verified locally.
- Strata can serve the same model through an OpenAI-compatible endpoint, but the
  multimodal content-part behaviour must be verified for the installed version.
  Alkali's client is provider-agnostic at the HTTP level.
