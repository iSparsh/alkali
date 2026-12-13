#!/usr/bin/env bash
# Install the optional Firecrawl extraction engines. Both are MIT.
# anydoc: office documents + PDF text via pdf-inspector.
# pdf-inspector: PDF classification/Markdown, including selective OCR.
set -euo pipefail

if command -v npm >/dev/null 2>&1; then
  echo "Installing anydoc..."
  timeout 300s npm install -g @firecrawl/anydoc
else
  echo "npm not found; skipping anydoc" >&2
fi

if command -v cargo >/dev/null 2>&1; then
  echo "Installing pdf-inspector (pdf2md, detect-pdf)..."
  timeout 900s cargo install pdf-inspector --locked
else
  echo "cargo not found; skipping pdf-inspector" >&2
fi

echo
echo "Alkali auto-detects anydoc and pdf2md. Check with:"
echo "  alkali doctor"
echo "  alkali index --dry-run --json"
