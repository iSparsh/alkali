#!/usr/bin/env bash
# Build a small testbed with one example of every supported modality.
# Requires: ffmpeg, ImageMagick (convert/magick), groff + ps2pdf (or ghostscript).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/testdata/testbed"
LLAMA_BIN="$(command -v llama-server || true)"
if [ -z "$LLAMA_BIN" ]; then
  for candidate in \
    "$HOME/.local/share/alkali/src/llama.cpp/build/bin/llama-server" \
    "$HOME/.unsloth/llama.cpp/build/bin/llama-server" \
    "$ROOT/.work/llama.cpp/build/bin/llama-server"; do
    if [ -x "$candidate" ]; then LLAMA_BIN="$candidate"; break; fi
  done
fi
if [ -z "$LLAMA_BIN" ]; then
  echo "warning: llama-server not found; set [model].binary in testdata/testbed.config.toml" >&2
  LLAMA_BIN="llama-server"
fi
rm -rf "$OUT"
mkdir -p "$OUT"/{tax,work/diffusion,recipes,finance,images,media}

cat > "$OUT/tax/2025-tax-return.txt" <<'EOF'
State of Wisconsin income tax return for tax year 2025.
This is the payment confirmation for the 2025 state tax return.
Filing status: single. Adjusted gross income: redacted.
EOF

cat > "$OUT/work/diffusion/final-report.md" <<'EOF'
# Diffusion Models: Final Report

This report evaluates denoising diffusion probabilistic models for image
generation. We compare DDPM, DDIM and a distilled sampler on FID and CLIP score.
The final report concludes that the distilled sampler is 8x faster at a small
quality cost.
EOF

cat > "$OUT/recipes/pasta.md" <<'EOF'
# Pasta with tomato and basil

Boil 200 g of pasta in salted water. Meanwhile, warm olive oil, garlic and
tomato, then finish with basil and parmesan. Serves two.
EOF

{
  echo "id,program,deadline,status,amount"
  for i in $(seq 1 1200); do
    echo "$i,Program $i,2026-12-$(printf '%02d' $((i % 28 + 1))),submitted,$((i * 7))"
  done
} > "$OUT/finance/budget.csv"

if command -v groff >/dev/null 2>&1 && command -v ps2pdf >/dev/null 2>&1; then
  cat > "$OUT/lease.ms" <<'EOF'
.TL
Residential Lease Agreement
.PP
The tenant may keep one cat and one small dog in the apartment. Pets must be
registered with the landlord. A refundable pet deposit of two hundred dollars
applies. No other animals are permitted without written consent.
.PP
Rent is due on the first day of each month. Late rent incurs a five percent fee.
EOF
  (cd "$OUT" && groff -Tps -ms lease.ms > lease.ps && ps2pdf lease.ps lease.pdf && rm lease.ms lease.ps)
else
  echo "warning: groff/ps2pdf missing; skipping PDF" >&2
fi

if command -v convert >/dev/null 2>&1 || command -v magick >/dev/null 2>&1; then
  IMG="convert"
  command -v convert >/dev/null 2>&1 || IMG="magick"
  "$IMG" -size 1000x700 xc:white \
    -fill '#0b3d91' -pointsize 44 -annotate +60+110 'Quarterly Budget Review' \
    -fill '#d62828' -draw 'rectangle 60,220 300,430' \
    -fill '#2a9d8f' -draw 'rectangle 360,220 600,430' \
    -fill '#e9c46a' -draw 'rectangle 660,220 900,430' \
    -fill black -pointsize 28 -annotate +60+520 'Revenue, costs and forecast' \
    "$OUT/images/budget-review.png"
else
  echo "warning: ImageMagick missing; skipping image" >&2
fi

if command -v ffmpeg >/dev/null 2>&1; then
  ffmpeg -v error -y -f lavfi -i "sine=frequency=440:duration=8" -ac 1 -ar 16000 "$OUT/media/tone.wav"
  ffmpeg -v error -y -f lavfi -i "testsrc2=size=640x360:rate=15:duration=8" -f lavfi -i "sine=frequency=660:duration=8" -shortest "$OUT/media/pattern.mp4"
else
  echo "warning: ffmpeg missing; skipping audio/video" >&2
fi

cat > "$ROOT/testdata/testbed.queries.json" <<'EOF'
[
  {"query": "tax return 2025", "expect": ["2025-tax-return"]},
  {"query": "diffusion final report", "expect": ["final-report"]},
  {"query": "pasta recipe with basil", "expect": ["pasta"]},
  {"query": "lease clause about pets", "expect": ["lease.pdf"]},
  {"query": "budget spreadsheet", "expect": ["budget.csv"]},
  {"query": "quarterly budget review image", "expect": ["budget-review"]},
  {"query": "a beep tone", "expect": ["tone.wav"]},
  {"query": "video with a test pattern", "expect": ["pattern.mp4"]}
]
EOF

cat > "$ROOT/testdata/testbed.config.toml" <<EOF
[index]
  roots = ["$OUT"]
  data_dir = "$OUT/.alkali"
  max_depth = 10
  skip_hidden = true
  workers = 4
  ocr = true
  ocr_languages = "eng"
[candidate]
  source = "walk"
[model]
  binary = "$LLAMA_BIN"
  text_model = "$HOME/.local/share/alkali/models/embeddinggemma-2-Q8_0.gguf"
  mmproj = "$HOME/.local/share/alkali/models/mmproj-embeddinggemma-2-Q8_0.gguf"
  host = "127.0.0.1"
  port = 18080
  dim = 768
  auto_start = true
[search]
  lexical_enabled = false
EOF

echo "Testbed: $OUT"
echo "Model/config: $ROOT/testdata/testbed.config.toml"
echo
echo "Next:"
echo "  bin/alkali -c testdata/testbed.config.toml model install"
echo "  bin/alkali -c testdata/testbed.config.toml index --full"
echo "  bin/alkali -c testdata/testbed.config.toml eval --queries testdata/testbed.queries.json --failures"
