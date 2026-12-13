# Evaluation and tuning

Retrieval quality is measured, not asserted. `alkali eval` takes a JSON query
set:

```json
[
  {"query": "last year tax return", "expect": ["2025-Form1NPR"]},
  {"query": "screenshot of find and replace", "expect": ["2026-12-07_21-59-14"]},
  {"query": "openmp tasking lecture", "expect": ["openmp-tasking"]}
]
```

It reports recall@1/5/10, MRR, and p50/p95 latency.

A generated testbed is available for an end-to-end check:

```sh
scripts/make-testbed.sh
bin/alkali -c testdata/testbed.config.toml index --full
bin/alkali -c testdata/testbed.config.toml eval \
  --queries testdata/testbed.queries.json --failures
```

## Development set

Ten real queries against 502 real files / 7,434 chunks:

| Metric | Result |
|---|---|
| recall@1 | 0.80 |
| recall@5 | 1.00 |
| recall@10 | 1.00 |
| MRR | 0.87 |
| p50 latency | 34–77 ms |
| indexing throughput | 4–6 files/s (text/PDF), 0.4 files/s with OCR |

The one recall@1 miss was a visual ER diagram; it ranked #2 behind a SQL notes
file. That is a reranker or visual-document problem, not a chunker problem.

See [`BENCHMARKS.md`](BENCHMARKS.md) for hardware, vector scan numbers and
storage measurements.

## What to tune

Published 2026 chunking studies found that simple structure-aware or
fixed-window chunking matches or beats semantic/LLM chunking on corpus
retrieval; chunk size and parsing quality matter more than the splitter.
Alkali uses:

- structure-aware boundaries (paragraphs, pages, slides, sheets, functions),
- 1,200-character chunks with 200-character overlap,
- title and path context in the document prefix,
- and evaluation before changing those numbers.

Recommended process for a new corpus:

1. Label 20–30 real queries with the path that should answer them.
2. Run `alkali eval` and keep the misses.
3. Change one variable at a time (chunk size, overlap, semantic string handling,
   dimension, fusion weights).
4. Keep the change only if recall/MRR improves on held-out queries.

Tests cover invariants (UTF-8 validity, chunk bounds, query parsing, storage,
wire formats, end-to-end indexing with a fake embedder) and fuzz the chunker,
structured sampler and parser. They do not encode arbitrary thresholds as
expectations.
