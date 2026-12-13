#!/usr/bin/env bash
# Alkali installer. Supports: curl -fsSL .../install.sh | sh -s -- [options]
#
# This script bootstraps a source install, installs required system packages,
# optionally installs dsearch, Quickshell and llama.cpp, downloads the
# EmbeddingGemma 2 model, and can build the first index.

if [ -z "${BASH_VERSION:-}" ]; then
  case "$0" in
    */*|*.sh)
      if [ -f "$0" ]; then exec bash "$0" "$@"; fi
      ;;
  esac
  tmp="$(mktemp "${TMPDIR:-/tmp}/alkali-bootstrap.XXXXXX")" || {
    echo "alkali: bash is required" >&2
    exit 1
  }
  cat >"$tmp"
  ALKALI_BOOTSTRAP_TMP="$tmp" exec bash "$tmp" "$@"
fi

set -Eeuo pipefail

REPO_URL="${ALKALI_REPO_URL:-https://github.com/iSparsh/alkali.git}"
REF="${ALKALI_REF:-main}"
PREFIX="${ALKALI_PREFIX:-$HOME/.local}"
BIN_DIR="$PREFIX/bin"
CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/alkali"
DATA_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/alkali"
STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/alkali"
RUNTIME_DIR="${XDG_RUNTIME_DIR:-$DATA_DIR/run}/alkali"
MODEL_DIR="$DATA_DIR/models"
CONFIG_FILE="$CONFIG_DIR/config.toml"

ASSUME_YES=0
DRY_RUN=0
NO_GUM=0
INSTALL_GUM=0
NO_GUI=0
NO_KEYBIND=0
NO_INDEX=0
NO_DSEARCH=0
KEEP_TMP=0

TMP_DIR=""
GUM_BIN=""
GUM_INSTALLED=0
GUM_TEMP_DIR=""
CURL=""
WGET=""
SUDO=()
PM=""
PM_INSTALL=()
AUR_HELPER=""
LLAMA_BIN=""
LLAMA_SRC=""
BACKUP_BIN=""
KEYBIND="ALT+SHIFT+L"
KEYBIND_SET=0
KEYBIND_ERROR=""
FAILED=0
INDEXED=0
MODEL_MISSING=0
LLAMA_MISSING=0
CONFIG_CREATED=0
BINARY_INSTALLED=0
ROLLED_BACK=0

TTY_FD=0
if [ -c /dev/tty ] && ( : </dev/tty ) 2>/dev/null; then
  exec 3</dev/tty
  TTY_FD=3
fi

usage() {
  cat <<'EOF'
Alkali installer

Usage:
  install.sh [options]

Options:
  --yes                 Accept defaults (non-interactive)
  --dry-run             Print actions without changing the system
  --prefix DIR          Install prefix (default: ~/.local)
  --repo URL            Git source repository
  --ref REF             Git branch/tag (default: main)
  --no-gum              Do not download gum; use plain prompts
  --install-gum         Install gum permanently if downloaded
  --no-gui              Do not install or configure the Quickshell GUI
  --no-keybind          Do not offer a DMS keybind
  --no-dsearch          Do not offer dsearch
  --no-index            Do not offer to build the index now
  --keep-tmp            Keep temporary download/build files
  -h, --help            Show this help

After install, run: alkali gui
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --yes|-y) ASSUME_YES=1 ;;
    --dry-run) DRY_RUN=1 ;;
    --prefix) PREFIX="${2:?missing value for --prefix}"; shift ;;
    --repo) REPO_URL="${2:?missing value for --repo}"; shift ;;
    --ref) REF="${2:?missing value for --ref}"; shift ;;
    --no-gum) NO_GUM=1 ;;
    --install-gum) INSTALL_GUM=1 ;;
    --no-gui) NO_GUI=1 ;;
    --no-keybind) NO_KEYBIND=1 ;;
    --no-dsearch) NO_DSEARCH=1 ;;
    --no-index) NO_INDEX=1 ;;
    --keep-tmp) KEEP_TMP=1 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

BIN_DIR="$PREFIX/bin"

if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_RESET=$'\033[0m'; C_BOLD=$'\033[1m'
  C_CYAN=$'\033[36m'; C_GREEN=$'\033[32m'; C_YELLOW=$'\033[33m'
  C_RED=$'\033[31m'; C_MAGENTA=$'\033[35m'
else
  C_RESET=""; C_BOLD=""; C_CYAN=""; C_GREEN=""; C_YELLOW=""; C_RED=""; C_MAGENTA=""
fi

say() { printf '%s\n' "$*"; }
info() { printf '%b%s%b\n' "$C_CYAN" "$*" "$C_RESET"; }
ok() { printf '%b✓%b %s\n' "$C_GREEN" "$C_RESET" "$*"; }
warn() { printf '%b!%b %s\n' "$C_YELLOW" "$C_RESET" "$*" >&2; }
err() { printf '%b✗%b %s\n' "$C_RED" "$C_RESET" "$*" >&2; }
die() { err "$*"; exit 1; }

cleanup() {
  local status=$?
  if [ "$KEEP_TMP" != 1 ] && [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
  if [ -n "${ALKALI_BOOTSTRAP_TMP:-}" ] && [ -f "$ALKALI_BOOTSTRAP_TMP" ]; then
    rm -f "$ALKALI_BOOTSTRAP_TMP"
  fi
  exit "$status"
}
trap cleanup EXIT INT TERM

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/alkali-install.XXXXXX")"
chmod 700 "$TMP_DIR"

confirm() {
  local prompt="$1" default="${2:-y}" ans suffix
  if [ "$ASSUME_YES" = 1 ]; then
    [ "$default" = "y" ]
    return
  fi
  if [ -n "$GUM_BIN" ]; then
    if [ "$default" = "y" ]; then
      "$GUM_BIN" confirm "$prompt" --default=true <&"$TTY_FD"
    else
      "$GUM_BIN" confirm "$prompt" --default=false <&"$TTY_FD"
    fi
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

header() {
  if [ -n "$GUM_BIN" ]; then
    "$GUM_BIN" style --border rounded --border-foreground 240 --padding "0 1" --foreground 252 --bold "$*" <&"$TTY_FD"
  else
    say ""
    say "${C_BOLD}${C_MAGENTA}━━ $* ━━${C_RESET}"
  fi
}

run() {
  if [ "$DRY_RUN" = 1 ]; then
    printf '  + %s\n' "$*"
  else
    "$@"
  fi
}

run_root() {
  if [ "$DRY_RUN" = 1 ]; then
    printf '  + %s%s\n' "${SUDO[*]:+${SUDO[*]} }" "$*"
    return 0
  fi
  if [ ${#SUDO[@]} -gt 0 ]; then
    "${SUDO[@]}" "$@"
  else
    "$@"
  fi
}

download() {
  local url="$1" dest="$2" progress="${3:-yes}"
  if [ -n "$CURL" ]; then
    if [ "$progress" = "yes" ]; then
      "$CURL" -fL --retry 3 --connect-timeout 20 --progress-bar -o "$dest" "$url"
    else
      "$CURL" -fsSL --retry 3 --connect-timeout 20 -o "$dest" "$url"
    fi
  elif [ -n "$WGET" ]; then
    if [ "$progress" = "yes" ]; then
      "$WGET" --show-progress -O "$dest" "$url"
    else
      "$WGET" -q -O "$dest" "$url"
    fi
  else
    return 1
  fi
}

pkg_available() {
  local pkg="$1"
  case "$PM" in
    pacman) pacman -Si "$pkg" >/dev/null 2>&1 ;;
    apt) apt-cache show "$pkg" >/dev/null 2>&1 ;;
    dnf) dnf info "$pkg" >/dev/null 2>&1 ;;
    zypper) zypper info "$pkg" >/dev/null 2>&1 ;;
    apk) apk info -e "$pkg" >/dev/null 2>&1 || apk search -x "$pkg" >/dev/null 2>&1 ;;
    *) return 1 ;;
  esac
}

pkg_installed() {
  case "$PM" in
    pacman) pacman -Q "$1" >/dev/null 2>&1 || pacman -Qg "$1" >/dev/null 2>&1 ;;
    apt) dpkg-query -W -f='${Status}' "$1" 2>/dev/null | grep -q 'install ok installed' ;;
    dnf|zypper) rpm -q "$1" >/dev/null 2>&1 ;;
    apk) apk info -e "$1" >/dev/null 2>&1 ;;
    *) return 1 ;;
  esac
}

pkg_install() {
  [ $# -gt 0 ] || return 0
  local wanted=() p
  for p in "$@"; do
    [ -n "$p" ] || continue
    pkg_installed "$p" && continue
    wanted+=("$p")
  done
  if [ ${#wanted[@]} -eq 0 ]; then
    ok "Required packages are already installed"
    return 0
  fi
  if [ "$DRY_RUN" = 1 ]; then
    printf '  + %s\n' "${PM_INSTALL[*]} ${wanted[*]}"
    return 0
  fi
  ensure_sudo
  info "Installing packages: ${wanted[*]}"
  case "$PM" in
    apt)
      run_root env DEBIAN_FRONTEND=noninteractive apt-get update -qq
      run_root env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends "${wanted[@]}"
      ;;
    pacman)
      run_root pacman -S --needed --noconfirm "${wanted[@]}"
      ;;
    dnf)
      run_root dnf install -y "${wanted[@]}"
      ;;
    zypper)
      run_root zypper --non-interactive install "${wanted[@]}"
      ;;
    apk)
      run_root apk add --no-cache "${wanted[@]}"
      ;;
    *)
      die "no supported package manager found"
      ;;
  esac
}

detect_os() {
  if [ -r /etc/os-release ]; then
    # shellcheck disable=SC1091
    . /etc/os-release
  fi
  local id="${ID:-unknown}" like="${ID_LIKE:-}"
  case " $id $like " in
    *arch*|*manjaro*|*endeavouros*|*cachyos*)
      PM=pacman; PM_INSTALL=(pacman -S --needed --noconfirm) ;;
    *debian*|*ubuntu*|*linuxmint*|*pop*)
      PM=apt; PM_INSTALL=(apt-get install -y) ;;
    *fedora*|*rhel*|*centos*|*rocky*)
      PM=dnf; PM_INSTALL=(dnf install -y) ;;
    *opensuse*|*suse*)
      PM=zypper; PM_INSTALL=(zypper --non-interactive install) ;;
    *alpine*)
      PM=apk; PM_INSTALL=(apk add --no-cache) ;;
    *)
      PM=""; PM_INSTALL=() ;;
  esac
  if [ -n "$PM" ]; then
    ok "Detected $id ($PM)"
  else
    warn "Unsupported distribution: ${PRETTY_NAME:-$id}"
    warn "Install git, Go 1.26+, curl, poppler, ffmpeg and llama.cpp manually."
  fi
}

pkg_name() {
  local key="$1"
  case "$key" in
    base)
      case "$PM" in
        pacman) echo "base-devel" ;;
        apt) echo "build-essential" ;;
        dnf|zypper) echo "gcc gcc-c++ make" ;;
        apk) echo "build-base" ;;
        *) echo "build-essential" ;;
      esac ;;
    curl) echo "curl" ;;
    wget) echo "wget" ;;
    git) echo "git" ;;
    tar) echo "tar" ;;
    ca) echo "ca-certificates" ;;
    poppler)
      case "$PM" in pacman) echo "poppler" ;; *) echo "poppler-utils" ;; esac ;;
    ffmpeg)
      case "$PM" in dnf) echo "ffmpeg-free" ;; *) echo "ffmpeg" ;; esac ;;
    tesseract)
      case "$PM" in
        pacman) echo "tesseract tesseract-data-eng" ;;
        apt) echo "tesseract-ocr tesseract-ocr-eng" ;;
        dnf) echo "tesseract tesseract-langpack-eng" ;;
        zypper) echo "tesseract-ocr tesseract-ocr-eng" ;;
        apk) echo "tesseract-ocr tesseract-ocr-data-eng" ;;
        *) echo "tesseract" ;;
      esac ;;
    go)
      case "$PM" in
        pacman) echo "go" ;;
        apt) echo "golang-go" ;;
        dnf) echo "golang" ;;
        zypper) echo "go" ;;
        apk) echo "go" ;;
        *) echo "go" ;;
      esac ;;
    cmake) echo "cmake" ;;
    pkgconfig)
      case "$PM" in
        pacman) echo "pkgconf" ;;
        dnf) echo "pkgconf-pkg-config" ;;
        *) echo "pkg-config" ;;
      esac ;;
    curl-dev)
      case "$PM" in
        pacman) echo "curl" ;;
        apt) echo "libcurl4-openssl-dev" ;;
        dnf) echo "libcurl-devel" ;;
        zypper) echo "libcurl-devel" ;;
        apk) echo "curl-dev" ;;
        *) echo "libcurl-dev" ;;
      esac ;;
    quickshell)
      case "$PM" in pacman) echo "quickshell" ;; *) echo "" ;; esac ;;
    dsearch)
      case "$PM" in pacman) echo "dux-search-bin" ;; *) echo "" ;; esac ;;
    *) echo "$key" ;;
  esac
}

ensure_sudo() {
  if [ "$(id -u)" -eq 0 ]; then
    SUDO=()
    return
  fi
  command -v sudo >/dev/null 2>&1 || die "sudo is required to install packages; run as root or install sudo"
  SUDO=(sudo)
  if [ "$DRY_RUN" = 1 ]; then
    return
  fi
  if ! sudo -n true 2>/dev/null; then
    info "sudo will prompt for your password once"
    sudo -v || die "sudo is not usable; cannot install system packages"
  fi
  ok "sudo is available"
}

ensure_dir() {
  local d="$1" label="$2"
  if [ "$DRY_RUN" = 1 ]; then
    say "  + mkdir -p $d"
    return
  fi
  mkdir -p "$d" 2>/dev/null || die "$label is not creatable: $d"
  [ -w "$d" ] || die "$label is not writable: $d (use --prefix or fix ownership)"
}

setup_gum() {
  if [ "$DRY_RUN" = 1 ]; then return 0; fi
  [ "$NO_GUM" = 1 ] && return
  if command -v gum >/dev/null 2>&1; then
    GUM_BIN="$(command -v gum)"
    ok "Using gum: $GUM_BIN"
    return
  fi
  [ "$ASSUME_YES" = 1 ] && [ "$INSTALL_GUM" != 1 ] && return
  [ -z "$CURL$WGET" ] && return

  local arch api url
  case "$(uname -m)" in
    x86_64|amd64) arch="x86_64" ;;
    aarch64|arm64) arch="arm64" ;;
    *) warn "No gum build mapped for $(uname -m); using plain prompts"; return ;;
  esac
  info "Fetching temporary gum for interactive prompts"
  GUM_TEMP_DIR="$TMP_DIR/gum"
  mkdir -p "$GUM_TEMP_DIR"
  api="$(mktemp "$TMP_DIR/gum-api.XXXXXX")"
  if ! download "https://api.github.com/repos/charmbracelet/gum/releases/latest" "$api" no; then
    warn "Could not query gum releases; using plain prompts"
    return
  fi
  url="$(grep -o "https://[^\"]*Linux_${arch}\.tar\.gz" "$api" | head -1 || true)"
  if [ -z "$url" ]; then
    warn "No gum Linux_${arch} asset found; using plain prompts"
    return
  fi
  if ! download "$url" "$TMP_DIR/gum.tar.gz" yes; then
    warn "Could not download gum; using plain prompts"
    return
  fi
  tar -xzf "$TMP_DIR/gum.tar.gz" -C "$GUM_TEMP_DIR" 2>/dev/null || {
    warn "Could not unpack gum; using plain prompts"; return;
  }
  GUM_BIN="$(find "$GUM_TEMP_DIR" -type f -name gum -perm -u+x | head -1 || true)"
  if [ -z "$GUM_BIN" ]; then
    warn "gum binary not found after unpack; using plain prompts"
    return
  fi
  ok "Using temporary gum"
  if [ "$INSTALL_GUM" = 1 ] || confirm "Install gum to $BIN_DIR for future use?" n; then
    ensure_dir "$BIN_DIR" "bin directory"
    run install -Dm755 "$GUM_BIN" "$BIN_DIR/gum"
    GUM_BIN="$BIN_DIR/gum"
    GUM_INSTALLED=1
    ok "Installed gum"
  fi
}

install_essentials() {
  local pkgs=() p
  command -v git >/dev/null 2>&1 || pkgs+=("$(pkg_name git)")
  command -v tar >/dev/null 2>&1 || pkgs+=("$(pkg_name tar)")
  { command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1; } || pkgs+=("$(pkg_name curl)")
  command -v pdftotext >/dev/null 2>&1 || pkgs+=("$(pkg_name poppler)")
  command -v pdftoppm >/dev/null 2>&1 || pkgs+=("$(pkg_name poppler)")
  command -v ffmpeg >/dev/null 2>&1 || pkgs+=("$(pkg_name ffmpeg)")
  command -v ffprobe >/dev/null 2>&1 || pkgs+=("$(pkg_name ffmpeg)")
  if ! command -v tesseract >/dev/null 2>&1; then
    # shellcheck disable=SC2206
    read -r -a tess <<<"$(pkg_name tesseract)"
    pkgs+=("${tess[@]}")
  fi
  command -v go >/dev/null 2>&1 || pkgs+=("$(pkg_name go)")
  pkgs+=("$(pkg_name ca)")
  # Deduplicate while preserving order.
  local seen=" " out=()
  for p in "${pkgs[@]}"; do
    [ -n "$p" ] || continue
    case "$seen" in *" $p "*) continue ;; esac
    seen="$seen$p "
    out+=("$p")
  done
  pkg_install "${out[@]}"
}

find_llama() {
  LLAMA_BIN=""
  if command -v llama >/dev/null 2>&1; then LLAMA_BIN="$(command -v llama)"; fi
  if [ -z "$LLAMA_BIN" ] && command -v llama-server >/dev/null 2>&1; then LLAMA_BIN="$(command -v llama-server)"; fi
}

install_llama() {
  find_llama
  if [ -n "$LLAMA_BIN" ]; then
    ok "Using llama.cpp: $LLAMA_BIN"
    return 0
  fi
  if ! confirm "llama.cpp is required for embeddings. Install it now?" y; then
    warn "llama.cpp is required; install it and set [model].binary before indexing."
    LLAMA_MISSING=1
    return 1
  fi
  # Prefer a distribution package when it actually provides a server.
  if [ "$PM" = pacman ] && pkg_available llama-cpp; then
    pkg_install llama-cpp || true
    find_llama
    [ -n "$LLAMA_BIN" ] && return 0
  fi
  info "No usable llama package found; building llama.cpp from source"
  local build_pkgs=()
  read -r -a build_pkgs <<<"$(pkg_name base) $(pkg_name cmake) $(pkg_name pkgconfig) $(pkg_name curl-dev) $(pkg_name git)"
  pkg_install "${build_pkgs[@]}"
  if [ "$DRY_RUN" = 1 ]; then
    say "  + $SRC_DIR/scripts/setup-llama.sh --build"
    LLAMA_BIN="$DATA_DIR/src/llama.cpp/build/bin/llama-server"
    return 0
  fi
  local script="$SRC_DIR/scripts/setup-llama.sh"
  [ -x "$script" ] || die "missing $script"
  LLAMA_SRC="${LLAMA_SRC:-$DATA_DIR/src/llama.cpp}"
  if ! LLAMA_SRC="$LLAMA_SRC" JOBS="${JOBS:-$(nproc 2>/dev/null || echo 4)}" "$script" --build; then
    warn "llama.cpp build failed"
    LLAMA_MISSING=1
    return 1
  fi
  LLAMA_BIN="$DATA_DIR/src/llama.cpp/build/bin/llama-server"
  [ -x "$LLAMA_BIN" ] || die "llama.cpp build did not produce $LLAMA_BIN"
  ok "Built llama.cpp: $LLAMA_BIN"
}

install_dsearch() {
  if command -v dsearch >/dev/null 2>&1; then
    ok "dsearch found: $(command -v dsearch)"
    return 0
  fi
  [ "$NO_DSEARCH" = 1 ] && return 0
  if ! confirm "dsearch provides exact-word search and candidate paths. Install it?" y; then
    warn "Continuing without dsearch; exact-word search and its metastore will be unavailable."
    return 0
  fi
  case "$PM" in
    pacman)
      if command -v paru >/dev/null 2>&1; then AUR_HELPER=paru
      elif command -v yay >/dev/null 2>&1; then AUR_HELPER=yay; fi
      if [ -n "$AUR_HELPER" ]; then
        info "Installing dux-search-bin via $AUR_HELPER"
        run "$AUR_HELPER" -S --needed --noconfirm dux-search-bin || warn "dsearch install failed"
      elif pkg_available dux-search-bin; then
        pkg_install dux-search-bin || warn "dsearch install failed"
      else
        warn "dsearch is not in the configured repos; install it from https://github.com/duxlabs-dev/dux-search"
      fi
      ;;
    *)
      warn "dsearch has no package for this distro; install it from https://github.com/duxlabs-dev/dux-search"
      ;;
  esac
}

install_quickshell() {
  [ "$NO_GUI" = 1 ] && return 0
  if command -v quickshell >/dev/null 2>&1; then
    ok "Quickshell found: $(command -v quickshell)"
    return 0
  fi
  if ! confirm "Install the optional Quickshell GUI?" y; then
    warn "GUI skipped. Install quickshell later to use 'alkali gui'."
    return 0
  fi
  local pkg
  pkg="$(pkg_name quickshell)"
  if [ -n "$pkg" ] && pkg_available "$pkg"; then
    pkg_install "$pkg" || warn "Quickshell install failed"
  else
    warn "Quickshell is not packaged for this distro; see https://quickshell.org"
  fi
}

go_version_ok() {
  local v major minor
  v="$("$1" env GOVERSION 2>/dev/null | sed 's/^go//')"
  major="${v%%.*}"; minor="${v#*.}"; minor="${minor%%.*}"
  if [ "${major:-0}" -gt 1 ]; then return 0; fi
  [ "${major:-0}" -eq 1 ] && [ "${minor:-0}" -ge 26 ]
}

build_alkali() {
  local go_bin src
  if [ "$DRY_RUN" = 1 ]; then
    if [ -f "$PWD/go.mod" ] && [ -f "$PWD/cmd/alkali/main.go" ]; then
      SRC_DIR="$PWD"
    else
      SRC_DIR="$TMP_DIR/src/alkali"
    fi
    say "  + CGO_ENABLED=0 go build -trimpath -o $TMP_DIR/alkali ./cmd/alkali"
    return 0
  fi
  go_bin="$(command -v go 2>/dev/null || true)"
  if [ -z "$go_bin" ]; then die "Go 1.26+ is required"; fi
  if ! go_version_ok "$go_bin"; then
    warn "Go $("$go_bin" env GOVERSION 2>/dev/null) is older than 1.26"
    local arch
    case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; *) arch=amd64 ;; esac
    download "https://go.dev/dl/go1.26.0.linux-${arch}.tar.gz" "$TMP_DIR/go.tar.gz" yes || die "could not download Go"
    tar -C "$TMP_DIR" -xzf "$TMP_DIR/go.tar.gz"
    go_bin="$TMP_DIR/go/bin/go"
  fi
  if [ -f "$PWD/go.mod" ] && [ -f "$PWD/cmd/alkali/main.go" ]; then
    src="$PWD"
  else
    info "Cloning $REPO_URL ($REF)"
    ensure_dir "$TMP_DIR/src" "temp directory"
    if [ "$DRY_RUN" = 1 ]; then
      say "  + git clone --depth 1 --branch $REF $REPO_URL $TMP_DIR/src/alkali"
      src="$TMP_DIR/src/alkali"
    else
      git clone --depth 1 --branch "$REF" "$REPO_URL" "$TMP_DIR/src/alkali" >/dev/null
      src="$TMP_DIR/src/alkali"
    fi
  fi
  SRC_DIR="$src"
  info "Building alkali"
  if [ "$DRY_RUN" = 1 ]; then
    say "  + CGO_ENABLED=0 go build -trimpath -o $TMP_DIR/alkali ./cmd/alkali"
    return 0
  fi
  ( cd "$src" && CGO_ENABLED=0 "$go_bin" build -trimpath -ldflags="-s -w" -o "$TMP_DIR/alkali" ./cmd/alkali )
  ok "Built alkali"
}

is_alkali_binary() {
  [ -x "$1" ] || return 1
  "$1" --help 2>&1 | grep -q "Alkali indexes the files"
}

install_alkali() {
  ensure_dir "$BIN_DIR" "bin directory"
  ensure_dir "$CONFIG_DIR" "config directory"
  ensure_dir "$DATA_DIR" "data directory"
  ensure_dir "$STATE_DIR" "state directory"
  local existing="$BIN_DIR/alkali"
  if [ -e "$existing" ] && ! is_alkali_binary "$existing"; then
    warn "An unrelated $existing already exists."
    confirm "Back it up and install Alkali there?" y || die "install cancelled to avoid overwriting $existing"
    BACKUP_BIN="$existing.alkali-backup-$(date +%s)"
    run mv "$existing" "$BACKUP_BIN"
    ok "Backed up existing binary to $BACKUP_BIN"
  fi
  run install -Dm755 "$TMP_DIR/alkali" "$existing"
  if [ "$DRY_RUN" = 1 ]; then return 0; fi
  BINARY_INSTALLED=1
  ok "Installed $existing"
  case ":$PATH:" in
    *":$BIN_DIR:"*) ;;
    *) warn "$BIN_DIR is not in PATH; add: export PATH=\"$BIN_DIR:\$PATH\"" ;;
  esac
}

install_ui() {
  local src="$SRC_DIR/ui"
  [ -f "$src/shell.qml" ] || die "missing $src/shell.qml"
  ensure_dir "$DATA_DIR/ui" "UI directory"
  run install -Dm644 "$src/shell.qml" "$DATA_DIR/ui/shell.qml"
  if [ "$DRY_RUN" = 1 ]; then return 0; fi
  ok "Installed UI: $DATA_DIR/ui"
}

configure_llama() {
  if [ -z "$LLAMA_BIN" ]; then return 0; fi
  if [ -f "$CONFIG_FILE" ]; then
    info "Keeping existing config: $CONFIG_FILE"
    say "  Set [model].binary = \"$LLAMA_BIN\" if it is not already set."
    return 0
  fi
  run "$BIN_DIR/alkali" init --llama "$LLAMA_BIN" --root "$HOME"
  CONFIG_CREATED=1
}

model_ready() {
  [ -f "$1" ] && [ "$(head -c 4 "$1" 2>/dev/null)" = "GGUF" ] && [ "$(wc -c <"$1" 2>/dev/null || echo 0)" -gt 100000000 ]
}

model_paths() {
  TEXT_MODEL="$MODEL_DIR/embeddinggemma-2-Q8_0.gguf"
  MMPROJ_MODEL="$MODEL_DIR/mmproj-embeddinggemma-2-Q8_0.gguf"
  if [ -f "$CONFIG_FILE" ]; then
    local t m d
    d="$(awk -F= '/^[[:space:]]*data_dir[[:space:]]*=/{gsub(/[ "\047]/, "", $2); print $2; exit}' "$CONFIG_FILE")"
    if [ -n "$d" ]; then
      d="${d/#\~/$HOME}"
      MODEL_DIR="$d/models"
      TEXT_MODEL="$MODEL_DIR/embeddinggemma-2-Q8_0.gguf"
      MMPROJ_MODEL="$MODEL_DIR/mmproj-embeddinggemma-2-Q8_0.gguf"
    fi
    t="$(awk -F= '/^[[:space:]]*text_model[[:space:]]*=/{gsub(/[ "\047]/, "", $2); print $2; exit}' "$CONFIG_FILE")"
    m="$(awk -F= '/^[[:space:]]*mmproj[[:space:]]*=/{gsub(/[ "\047]/, "", $2); print $2; exit}' "$CONFIG_FILE")"
    [ -n "$t" ] && TEXT_MODEL="$t"
    [ -n "$m" ] && MMPROJ_MODEL="$m"
  fi
}

install_models() {
  model_paths
  local base="https://huggingface.co/ggml-org/embeddinggemma-2-GGUF/resolve/main"
  local url_text="$base/embeddinggemma-2-Q8_0.gguf?download=true"
  local url_mm="$base/mmproj-embeddinggemma-2-Q8_0.gguf?download=true"
  local tmp_text="$TMP_DIR/embeddinggemma-2-Q8_0.gguf"
  local tmp_mm="$TMP_DIR/mmproj-embeddinggemma-2-Q8_0.gguf"
  local need_text=1 need_mm=1

  TEXT_MODEL="${TEXT_MODEL/#\~/$HOME}"
  MMPROJ_MODEL="${MMPROJ_MODEL/#\~/$HOME}"
  if model_ready "$TEXT_MODEL"; then need_text=0; ok "Text model already present: $TEXT_MODEL"; fi
  if model_ready "$MMPROJ_MODEL"; then need_mm=0; ok "Multimodal projector already present: $MMPROJ_MODEL"; fi
  if [ "$need_text" = 0 ] && [ "$need_mm" = 0 ]; then return 0; fi

  say ""
  say "EmbeddingGemma 2 needs:"
  say "  • text model        ~296 MiB"
  say "  • multimodal model  ~529 MiB"
  say "  total               ~825 MiB"
  if ! confirm "Download the embedding model now?" y; then
    FAILED=1
    MODEL_MISSING=1
    warn "The embedding model is required. Install it later with: alkali model install"
    return 1
  fi
  ensure_dir "$(dirname "$TEXT_MODEL")" "model directory"
  ensure_dir "$(dirname "$MMPROJ_MODEL")" "model directory"
  if [ "$DRY_RUN" = 1 ]; then
    say "  + download $url_text -> $TEXT_MODEL"
    say "  + download $url_mm -> $MMPROJ_MODEL"
    return 0
  fi
  if [ "$need_text" = 1 ] && [ "$need_mm" = 1 ] && [ -n "$CURL" ] && "$CURL" --help all 2>/dev/null | grep -q -- '--parallel'; then
    info "Downloading both model files in parallel"
    if ! "$CURL" -fL --retry 3 --connect-timeout 20 --parallel --parallel-max 2 --progress-bar \
      -o "$tmp_text" "$url_text" -o "$tmp_mm" "$url_mm"; then
      err "model download failed"
      MODEL_MISSING=1
      return 1
    fi
  elif [ "$need_text" = 1 ] && [ "$need_mm" = 1 ] && [ -n "$WGET" ]; then
    info "Downloading both model files in parallel"
    "$WGET" --show-progress -O "$tmp_text" "$url_text" & local p1=$!
    "$WGET" --show-progress -O "$tmp_mm" "$url_mm" & local p2=$!
    local r1=0 r2=0
    wait "$p1" || r1=$?
    wait "$p2" || r2=$?
    if [ "$r1" -ne 0 ] || [ "$r2" -ne 0 ]; then
      err "model download failed"
      MODEL_MISSING=1
      return 1
    fi
  else
    if [ "$need_text" = 1 ]; then
      info "Downloading text model"
      download "$url_text" "$tmp_text" yes || return 1
    fi
    if [ "$need_mm" = 1 ]; then
      info "Downloading multimodal projector"
      download "$url_mm" "$tmp_mm" yes || return 1
    fi
  fi
  if [ "$need_text" = 1 ]; then
    model_ready "$tmp_text" || { err "text model failed validation"; return 1; }
    mv "$tmp_text" "$TEXT_MODEL"
  fi
  if [ "$need_mm" = 1 ]; then
    model_ready "$tmp_mm" || { err "multimodal projector failed validation"; return 1; }
    mv "$tmp_mm" "$MMPROJ_MODEL"
  fi
  ok "Embedding model installed"
}

maybe_index() {
  [ "$NO_INDEX" = 1 ] && return 0
  [ "$FAILED" = 1 ] && return 0
  if ! confirm "Build the search index now? This may take a while." y; then
    say "Skipped. Build it later with:"
    say "  $BIN_DIR/alkali index"
    return 0
  fi
  info "Building index (Ctrl-C is safe; the next run resumes)"
  if [ "$DRY_RUN" = 1 ]; then
    say "  + $BIN_DIR/alkali index"
    return 0
  fi
  local rc=0
  if [ -f "$CONFIG_FILE" ] && grep -q '^onboarded = true' "$CONFIG_FILE"; then
    "$BIN_DIR/alkali" index || rc=$?
  else
    ALKALI_ROOTS="$HOME" "$BIN_DIR/alkali" </dev/null || rc=$?
  fi
  if [ "$rc" = 0 ]; then
    INDEXED=1
    ok "Index built"
  else
    warn "Index build did not finish; run '$BIN_DIR/alkali index' to resume"
  fi
}

configure_keybind() {
  [ "$NO_KEYBIND" = 1 ] && return 0
  [ "$NO_GUI" = 1 ] && return 0
  command -v dms >/dev/null 2>&1 || return 0
  pgrep -x dms >/dev/null 2>&1 || return 0
  command -v quickshell >/dev/null 2>&1 || return 0
  dms keybinds show hyprland >/dev/null 2>&1 || return 0
  if ! confirm "Set $KEYBIND to launch Alkali in DMS?" y; then
    say "Set it later with:"
    say "  dms keybinds set hyprland \"$KEYBIND\" \"exec $BIN_DIR/alkali gui\" --desc \"Alkali search\""
    return 0
  fi
  if dms keybinds show hyprland 2>/dev/null | grep -Fq "\"key\": \"$KEYBIND\""; then
    KEYBIND_ERROR="$KEYBIND is already bound; choose another key or set the Alkali bind manually."
    warn "$KEYBIND_ERROR"
    return 0
  fi
  if [ "$DRY_RUN" = 1 ]; then
    say "  + dms keybinds set hyprland \"$KEYBIND\" \"exec $BIN_DIR/alkali gui\" --desc \"Alkali search\""
    return 0
  fi
  if dms keybinds set hyprland "$KEYBIND" "exec $BIN_DIR/alkali gui" --desc "Alkali search" --json >/dev/null; then
    KEYBIND_SET=1
    ok "DMS keybind set: $KEYBIND"
  else
    KEYBIND_ERROR="Could not set $KEYBIND in DMS."
    warn "$KEYBIND_ERROR"
  fi
}

write_manifest() {
  if [ "$DRY_RUN" = 1 ]; then return 0; fi
  ensure_dir "$DATA_DIR" "data directory"
  {
    printf 'version\t%s\n' "1"
    printf 'installed_at\t%s\n' "$(date -Iseconds 2>/dev/null || date)"
    printf 'bin\t%s\n' "$BIN_DIR/alkali"
    printf 'config\t%s\n' "$CONFIG_FILE"
    printf 'data\t%s\n' "$DATA_DIR"
    printf 'state\t%s\n' "$STATE_DIR"
    printf 'runtime\t%s\n' "$RUNTIME_DIR"
    printf 'ui\t%s\n' "$DATA_DIR/ui"
    printf 'backup\t%s\n' "$BACKUP_BIN"
    printf 'llama\t%s\n' "$LLAMA_BIN"
    printf 'llama_src\t%s\n' "$LLAMA_SRC"
    printf 'keybind\t%s\n' "$KEYBIND"
    printf 'keybind_set\t%s\n' "$KEYBIND_SET"
    printf 'gum\t%s\n' "$GUM_INSTALLED"
  } >"$DATA_DIR/install.tsv"
  ok "Wrote install manifest: $DATA_DIR/install.tsv"
}

rollback_install() {
  [ "$BINARY_INSTALLED" = 1 ] || return 0
  warn "Rolling back the partial install"
  if [ -n "$BACKUP_BIN" ] && [ -x "$BACKUP_BIN" ]; then
    run mv "$BACKUP_BIN" "$BIN_DIR/alkali"
  else
    run rm -f "$BIN_DIR/alkali"
  fi
  if [ "$CONFIG_CREATED" = 1 ]; then
    run rm -f "$CONFIG_FILE"
    rmdir "$CONFIG_DIR" 2>/dev/null || true
  fi
  ROLLED_BACK=1
}

summary() {
  header "Summary"
  say "  Binary:   $BIN_DIR/alkali"
  say "  Config:   $CONFIG_FILE"
  say "  Data:     $DATA_DIR"
  [ -n "$LLAMA_BIN" ] && say "  llama.cpp: $LLAMA_BIN"
  [ -n "$BACKUP_BIN" ] && say "  Backup:   $BACKUP_BIN"
  if [ "$KEYBIND_SET" = 1 ]; then say "  Keybind:  $KEYBIND -> Alkali"; fi
  if [ "$INDEXED" = 1 ]; then
    say "  Index:    built"
  elif [ "$FAILED" = 0 ]; then
    say "  Index:    not built yet"
  fi
  if [ "$GUM_INSTALLED" = 1 ]; then say "  gum:      $BIN_DIR/gum"; fi
  say ""
  if [ "$ROLLED_BACK" = 1 ]; then
    say "  ${C_YELLOW}Installation rolled back; no Alkali binary/config was left behind.${C_RESET}"
    say "  Re-run the installer after resolving the missing step."
  fi
  if [ "$FAILED" = 1 ]; then
    say "  ${C_YELLOW}Required step missing:${C_RESET}"
    if [ "$LLAMA_MISSING" = 1 ]; then
      say "  • Install llama.cpp and set [model].binary."
    fi
    if [ "$MODEL_MISSING" = 1 ]; then
      say "  • Download the embedding model: $BIN_DIR/alkali model install"
    fi
    say "  Then: $BIN_DIR/alkali index"
  else
    say "  Try: $BIN_DIR/alkali gui"
    say "  Or:  $BIN_DIR/alkali search \"last year tax return\""
  fi
  if [ -n "$KEYBIND_ERROR" ]; then say "  ${C_YELLOW}Keybind:${C_RESET} $KEYBIND_ERROR"; fi
  if [ "$FAILED" = 0 ] && [ "$INDEXED" = 0 ]; then
    say "  Index later: $BIN_DIR/alkali index"
  fi
  say ""
}

main() {
  if [ "$ASSUME_YES" != 1 ] && [ "$TTY_FD" = 0 ] && [ ! -t 0 ]; then
    die "no interactive terminal; rerun with --yes for a non-interactive install"
  fi
  header "Alkali installer"
  detect_os
  [ -n "$PM" ] || die "unsupported distribution; install dependencies manually"
  install_essentials

  if command -v curl >/dev/null 2>&1; then CURL="$(command -v curl)"; fi
  if command -v wget >/dev/null 2>&1; then WGET="$(command -v wget)"; fi
  setup_gum

  SRC_DIR=""
  build_alkali
  install_alkali
  install_ui

  if ! install_llama; then
    FAILED=1
    rollback_install
    summary
    exit 1
  fi
  configure_llama
  install_dsearch
  install_quickshell

  if ! install_models; then
    FAILED=1
    rollback_install
    summary
    exit 1
  fi

  configure_keybind
  maybe_index
  write_manifest
  summary
}

main "$@"
