#!/usr/bin/env bash
# Prefer an existing global llama build. Only build a local copy with --build.
set -euo pipefail

if command -v llama >/dev/null 2>&1; then
  echo "Using global llama: $(command -v llama)"
  echo "Set [model].binary to that path (alkali auto-adds 'serve')."
  exit 0
fi
if command -v llama-server >/dev/null 2>&1; then
  echo "Using global llama-server: $(command -v llama-server)"
  exit 0
fi
if [ "${1:-}" != "--build" ]; then
  echo "No global llama/llama-server found."
  echo "Install a recent llama.cpp build, or run: scripts/setup-llama.sh --build"
  exit 1
fi

DATA_DIR="${ALKALI_DATA_DIR:-$HOME/.local/share/alkali}"
SRC="${LLAMA_SRC:-$DATA_DIR/src/llama.cpp}"
REF="${LLAMA_REF:-master}"
JOBS="${JOBS:-$(nproc)}"

need() {
  command -v "$1" >/dev/null 2>&1 || { echo "missing dependency: $1" >&2; exit 1; }
}
need git
need cmake

if [ ! -d "$SRC/.git" ]; then
  mkdir -p "$(dirname "$SRC")"
  git clone --depth 1 https://github.com/ggml-org/llama.cpp.git "$SRC"
fi
cd "$SRC"
git fetch --depth 1 origin "$REF" 2>/dev/null || true
git checkout "$REF" 2>/dev/null || true

ARGS=(-DCMAKE_BUILD_TYPE=Release -DGGML_NATIVE=ON -DLLAMA_CURL=ON)
if command -v nvcc >/dev/null 2>&1; then
  echo "CUDA detected; building with GPU offload"
  ARGS+=(-DGGML_CUDA=ON)
  # "native" is supported by recent CMake/CUDA; fall back to default if not.
  ARGS+=(-DCMAKE_CUDA_ARCHITECTURES=native)
else
  echo "No nvcc found; building CPU-only (still works, slower)"
fi

cmake -B build "${ARGS[@]}"
cmake --build build --config Release -j "$JOBS" --target llama-server

BIN="$SRC/build/bin/llama-server"
echo
echo "Built: $BIN"
echo "Point Alkali at it with:"
echo "  alkali init --llama \"$BIN\""
echo "or set [model].binary in ~/.config/alkali/config.toml"
"$BIN" --version 2>/dev/null | head -2 || true
