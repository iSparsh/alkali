#!/usr/bin/env bash
# Remove the Alkali source install created by install.sh.
#
# Reads ~/.local/share/alkali/install.tsv when available, so it only removes
# what the installer created. System packages are shared and are not removed.

if [ -z "${BASH_VERSION:-}" ]; then
  case "$0" in
    */*|*.sh)
      if [ -f "$0" ]; then exec bash "$0" "$@"; fi
      ;;
  esac
  tmp="$(mktemp "${TMPDIR:-/tmp}/alkali-uninstall.XXXXXX")" || exit 1
  cat >"$tmp"
  ALKALI_BOOTSTRAP_TMP="$tmp" exec bash "$tmp" "$@"
fi

set -Eeuo pipefail

PREFIX="${ALKALI_PREFIX:-$HOME/.local}"
BIN_DIR="$PREFIX/bin"
CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/alkali"
DATA_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/alkali"
STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/alkali"
RUNTIME_DIR="${XDG_RUNTIME_DIR:-$DATA_DIR/run}/alkali"
CONFIG_FILE="$CONFIG_DIR/config.toml"
MANIFEST="$DATA_DIR/install.tsv"

ASSUME_YES=0
DRY_RUN=0
KEEP_DATA=0
REMOVE_LLAMA=0

TTY_FD=0
if [ -c /dev/tty ] && ( : </dev/tty ) 2>/dev/null; then
  exec 3</dev/tty
  TTY_FD=3
fi

while [ $# -gt 0 ]; do
  case "$1" in
    --yes|-y) ASSUME_YES=1 ;;
    --dry-run) DRY_RUN=1 ;;
    --keep-data) KEEP_DATA=1 ;;
    --remove-llama) REMOVE_LLAMA=1 ;;
    --prefix) PREFIX="${2:?missing value for --prefix}"; shift; BIN_DIR="$PREFIX/bin" ;;
    -h|--help)
      cat <<'EOF'
Alkali uninstaller

Options:
  --yes             Do not prompt
  --dry-run         Print actions without removing anything
  --keep-data       Keep the index, models and other data
  --remove-llama    Remove a llama.cpp source/build owned by the install
  --prefix DIR      Install prefix (default: ~/.local)
EOF
      exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_RESET=$'\033[0m'; C_BOLD=$'\033[1m'; C_CYAN=$'\033[36m'
  C_GREEN=$'\033[32m'; C_YELLOW=$'\033[33m'; C_RED=$'\033[31m'
else
  C_RESET=""; C_BOLD=""; C_CYAN=""; C_GREEN=""; C_YELLOW=""; C_RED=""
fi
say() { printf '%s\n' "$*"; }
info() { printf '%b%s%b\n' "$C_CYAN" "$*" "$C_RESET"; }
ok() { printf '%b✓%b %s\n' "$C_GREEN" "$C_RESET" "$*"; }
warn() { printf '%b!%b %s\n' "$C_YELLOW" "$C_RESET" "$*" >&2; }
die() { printf '%b✗%b %s\n' "$C_RED" "$C_RESET" "$*" >&2; exit 1; }

confirm() {
  local prompt="$1" default="${2:-n}" ans suffix
  if [ "$ASSUME_YES" = 1 ]; then
    [ "$default" = "y" ]
    return
  fi
  if [ "$TTY_FD" = 0 ]; then
    [ "$default" = "y" ]
    return
  fi
  if [ "$default" = "y" ]; then suffix="[Y/n]"; else suffix="[y/N]"; fi
  printf '%s %s ' "$prompt" "$suffix" >&2
  IFS= read -r ans <&"$TTY_FD" || ans=""
  case "$ans" in
    y|Y|yes|YES) return 0 ;;
    n|N|no|NO) return 1 ;;
    *) [ "$default" = "y" ] ;;
  esac
}

run() {
  if [ "$DRY_RUN" = 1 ]; then
    printf '  + %s\n' "$*"
  else
    "$@"
  fi
}

safe_rm() {
  local path="$1"
  [ -n "$path" ] || return 0
  case "$path" in
    /|"$HOME"|"$HOME/"|"."|"..") die "refusing to remove unsafe path: $path" ;;
  esac
  case "$path" in
    "$HOME"/*|"$PREFIX"/*|/run/user/*|/tmp/*|"$DATA_DIR"|"$STATE_DIR") ;;
    *) die "refusing to remove path outside install roots: $path" ;;
  esac
  [ -e "$path" ] || return 0
  run rm -rf -- "$path"
}

# Load what install.sh recorded. Missing values keep the defaults above.
if [ -f "$MANIFEST" ]; then
  while IFS=$'\t' read -r key value; do
    case "$key" in
      bin) BIN_FILE="$value" ;;
      config) CONFIG_FILE="$value" ;;
      data) DATA_DIR="$value" ;;
      state) STATE_DIR="$value" ;;
      runtime) RUNTIME_DIR="$value" ;;
      backup) BACKUP_BIN="$value" ;;
      llama) LLAMA_BIN="$value" ;;
      llama_src) LLAMA_SRC="$value" ;;
      keybind) KEYBIND="$value" ;;
      keybind_set) KEYBIND_SET="$value" ;;
      gum) GUM_INSTALLED="$value" ;;
    esac
  done <"$MANIFEST"
else
  warn "No install manifest found at $MANIFEST; using default paths."
fi

BIN_FILE="${BIN_FILE:-$BIN_DIR/alkali}"
KEYBIND="${KEYBIND:-ALT+SHIFT+L}"
KEYBIND_SET="${KEYBIND_SET:-0}"
GUM_INSTALLED="${GUM_INSTALLED:-0}"
BACKUP_BIN="${BACKUP_BIN:-}"
LLAMA_SRC="${LLAMA_SRC:-}"
LLAMA_BIN="${LLAMA_BIN:-}"

if [ "$ASSUME_YES" != 1 ] && [ "$TTY_FD" = 0 ] && [ ! -t 0 ]; then
  die "no interactive terminal; rerun with --yes"
fi

say ""
say "${C_BOLD}Alkali uninstall${C_RESET}"
say "  binary: $BIN_FILE"
say "  config: $CONFIG_FILE"
say "  data:   $DATA_DIR"
if [ "$KEEP_DATA" = 1 ]; then say "  data will be kept"; fi
say ""
if [ "$ASSUME_YES" != 1 ] && ! confirm "Remove Alkali from this machine?" n; then
  say "Cancelled."
  exit 0
fi

if [ "$KEYBIND_SET" = "1" ] && command -v dms >/dev/null 2>&1; then
  info "Removing DMS keybind $KEYBIND"
  run dms keybinds remove hyprland "$KEYBIND" --json >/dev/null 2>&1 || warn "Could not remove DMS keybind $KEYBIND"
fi

if [ -x "$BIN_FILE" ]; then
  info "Stopping the embedding server"
  run "$BIN_FILE" server stop >/dev/null 2>&1 || true
fi

if [ -n "$BACKUP_BIN" ] && [ -x "$BACKUP_BIN" ]; then
  info "Restoring previous binary from $BACKUP_BIN"
  run mv "$BACKUP_BIN" "$BIN_FILE"
else
  safe_rm "$BIN_FILE"
fi

if [ "$GUM_INSTALLED" = "1" ]; then
  safe_rm "$BIN_DIR/gum"
fi

safe_rm "$CONFIG_FILE"
rmdir "$CONFIG_DIR" 2>/dev/null || true
safe_rm "$STATE_DIR"
safe_rm "$RUNTIME_DIR"

if [ "$KEEP_DATA" = 1 ]; then
  if [ "$REMOVE_LLAMA" = 1 ] && [ -n "$LLAMA_SRC" ]; then safe_rm "$LLAMA_SRC"; fi
else
  safe_rm "$DATA_DIR"
fi

ok "Alkali removed."
say ""
say "System packages were left installed because they are shared:"
say "  git curl ca-certificates poppler ffmpeg tesseract cmake go quickshell dsearch llama.cpp"
say "Remove them with your package manager only if you are sure nothing else needs them."
say "If an embedding server is still running, stop it with: alkali server stop"
