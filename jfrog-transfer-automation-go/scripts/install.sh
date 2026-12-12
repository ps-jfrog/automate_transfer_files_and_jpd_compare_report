#!/bin/sh
# install.sh - install the jfrog-transfer-automation binary (Linux / macOS).
#
#   sh install.sh [--version vX.Y.Z] [--user] [--prefix DIR]
#   sh install.sh --from-file ./jfrog-transfer-automation_vX.Y.Z_linux_amd64.tar.gz [--checksums FILE]
#
# Online mode downloads from $JTA_BASE_URL, whose layout is the Artifactory generic-repo
# tree produced by build-release.sh:
#   $JTA_BASE_URL/<version>/<platform>/<archive>      platform = linux-amd64, mac-arm64, ...
#   $JTA_BASE_URL/<version>/checksums.txt
#   $JTA_BASE_URL/latest/VERSION                      (name of the newest GA version)
# Set JTA_TOKEN to send "Authorization: Bearer <token>" (e.g. a read-only Artifactory token).
set -eu

# OPEN DECISION: the customer download location is not decided yet. This is a deliberate
# placeholder that will fail loudly; set JTA_BASE_URL (or edit this constant at release time).
DEFAULT_BASE_URL="https://CHANGE-ME.invalid/artifactory/CHANGE-ME-repo/jfrog-transfer-automation"
BASE_URL="${JTA_BASE_URL:-$DEFAULT_BASE_URL}"
NAME="jfrog-transfer-automation"

VERSION="latest"
USER_INSTALL=0
PREFIX=""
FROM_FILE=""
CHECKSUMS=""
SKIP_VERIFY=0

usage() {
  cat <<'USAGE'
Usage: install.sh [options]
  --version vX.Y.Z    Version to install (default: latest GA release)
  --user              Install for the current user into ~/.local/bin (no sudo)
  --prefix DIR        Install under DIR/bin (default: /usr/local, or ~/.local with --user)
  --from-file FILE    Install from a local archive instead of downloading (air-gapped)
  --checksums FILE    checksums.txt to verify FILE against (default: checksums.txt next to FILE)
  --skip-verify       Do not verify the SHA-256 (not recommended)
  -h, --help          Show this help
Environment: JTA_BASE_URL (download location), JTA_TOKEN (bearer token for downloads).
USAGE
}

die() { echo "error: $*" >&2; exit 1; }
need_arg() { [ "$#" -ge 2 ] || die "option $1 needs a value"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --version)     need_arg "$@"; VERSION="$2"; shift 2 ;;
    --user)        USER_INSTALL=1; shift ;;
    --prefix)      need_arg "$@"; PREFIX="$2"; shift 2 ;;
    --from-file)   need_arg "$@"; FROM_FILE="$2"; shift 2 ;;
    --checksums)   need_arg "$@"; CHECKSUMS="$2"; shift 2 ;;
    --skip-verify) SKIP_VERIFY=1; shift ;;
    -h|--help)     usage; exit 0 ;;
    *) usage >&2; die "unknown option: $1" ;;
  esac
done

if [ -z "$PREFIX" ]; then
  if [ "$USER_INSTALL" -eq 1 ]; then PREFIX="$HOME/.local"; else PREFIX="/usr/local"; fi
fi
BIN_DIR="$PREFIX/bin"
SHARE_DIR="$PREFIX/share/$NAME"

# ---- platform ---------------------------------------------------------------
case "$(uname -s)" in
  Linux)  GOOS=linux;  PLAT_OS=linux ;;
  Darwin) GOOS=darwin; PLAT_OS=mac ;;
  *) die "unsupported OS '$(uname -s)' (use install.ps1 on Windows)" ;;
esac
case "$(uname -m)" in
  x86_64|amd64)  GOARCH=amd64 ;;
  aarch64|arm64) GOARCH=arm64 ;;
  *) die "unsupported CPU architecture '$(uname -m)'" ;;
esac
PLATFORM="$PLAT_OS-$GOARCH"

# ---- helpers ----------------------------------------------------------------
sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | awk '{print $1}'
  else die "need sha256sum or shasum to verify the download (or pass --skip-verify)"; fi
}

fetch() { # <url> <dest>
  if command -v curl >/dev/null 2>&1; then
    if [ -n "${JTA_TOKEN:-}" ]; then
      curl -fsSL -H "Authorization: Bearer $JTA_TOKEN" -o "$2" "$1" || die "download failed: $1"
    else
      curl -fsSL -o "$2" "$1" || die "download failed: $1"
    fi
  elif command -v wget >/dev/null 2>&1; then
    if [ -n "${JTA_TOKEN:-}" ]; then
      wget -q --header="Authorization: Bearer $JTA_TOKEN" -O "$2" "$1" || die "download failed: $1"
    else
      wget -q -O "$2" "$1" || die "download failed: $1"
    fi
  else
    die "need curl or wget"
  fi
}

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT INT TERM

# ---- obtain archive + checksums ------------------------------------------------
if [ -n "$FROM_FILE" ]; then
  [ -f "$FROM_FILE" ] || die "file not found: $FROM_FILE"
  ARCHIVE_PATH="$FROM_FILE"
  ARCHIVE="$(basename "$FROM_FILE")"
  if [ -z "$CHECKSUMS" ]; then CHECKSUMS="$(dirname "$FROM_FILE")/checksums.txt"; fi
else
  case "$BASE_URL" in *CHANGE-ME*) die "no download location configured: set JTA_BASE_URL (see the release notes), or use --from-file" ;; esac
  BASE_URL="${BASE_URL%/}"
  if [ "$VERSION" = "latest" ]; then
    fetch "$BASE_URL/latest/VERSION" "$TMP/VERSION"
    VERSION="$(tr -d ' \r\n' <"$TMP/VERSION")"
    [ -n "$VERSION" ] || die "could not determine the latest version"
  fi
  case "$VERSION" in v[0-9]*) ;; *) die "version must look like vX.Y.Z (got '$VERSION')" ;; esac
  ARCHIVE="${NAME}_${VERSION}_${GOOS}_${GOARCH}.tar.gz"
  echo "Downloading $NAME $VERSION for $PLATFORM ..."
  fetch "$BASE_URL/$VERSION/$PLATFORM/$ARCHIVE" "$TMP/$ARCHIVE"
  ARCHIVE_PATH="$TMP/$ARCHIVE"
  CHECKSUMS="$TMP/checksums.txt"
  [ "$SKIP_VERIFY" -eq 1 ] || fetch "$BASE_URL/$VERSION/checksums.txt" "$CHECKSUMS"
fi

# ---- verify --------------------------------------------------------------------
if [ "$SKIP_VERIFY" -eq 1 ]; then
  echo "warning: skipping checksum verification" >&2
else
  [ -f "$CHECKSUMS" ] || die "checksums file not found: $CHECKSUMS (pass --checksums FILE or --skip-verify)"
  EXPECTED="$(awk -v f="$ARCHIVE" '$2 == f || $2 == "*" f {print $1; exit}' "$CHECKSUMS")"
  [ -n "$EXPECTED" ] || die "$ARCHIVE is not listed in $CHECKSUMS"
  ACTUAL="$(sha256_of "$ARCHIVE_PATH")"
  [ "$EXPECTED" = "$ACTUAL" ] || die "SHA-256 mismatch for $ARCHIVE (expected $EXPECTED, got $ACTUAL)"
  echo "Checksum OK ($ARCHIVE)"
fi

# ---- install -------------------------------------------------------------------
mkdir -p "$TMP/x"
tar -xzf "$ARCHIVE_PATH" -C "$TMP/x" || die "could not extract $ARCHIVE"
[ -f "$TMP/x/$NAME" ] || die "archive does not contain $NAME"

SUDO=""
nearest_existing() { d="$1"; while [ ! -d "$d" ]; do d="$(dirname "$d")"; done; echo "$d"; }
if [ ! -w "$(nearest_existing "$BIN_DIR")" ]; then
  command -v sudo >/dev/null 2>&1 || die "$BIN_DIR is not writable and sudo is unavailable; use --user or --prefix"
  echo "Elevating with sudo to write to $BIN_DIR ..."
  SUDO="sudo"
fi
$SUDO mkdir -p "$BIN_DIR" "$SHARE_DIR"
$SUDO install -m 0755 "$TMP/x/$NAME" "$BIN_DIR/$NAME"
$SUDO cp -R "$TMP/x/config.sample.yaml" "$TMP/x/README.md" "$TMP/x/examples" "$SHARE_DIR/"
[ "$GOOS" = darwin ] && $SUDO xattr -d com.apple.quarantine "$BIN_DIR/$NAME" 2>/dev/null || true

echo "Installed $BIN_DIR/$NAME"
"$BIN_DIR/$NAME" version || echo "warning: installed binary did not run" >&2

# ---- next steps ----------------------------------------------------------------
echo
case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *) echo "NOTE: $BIN_DIR is not on your PATH. Add it, e.g.:  export PATH=\"$BIN_DIR:\$PATH\"" ;;
esac
if command -v jf >/dev/null 2>&1; then
  echo "JFrog CLI found: $(command -v jf)"
else
  echo "WARNING: the JFrog CLI (jf) was not found on PATH. It is required. Install it from https://jfrog.com/getcli/"
fi
cat <<NEXT

Next steps:
  1. cp $SHARE_DIR/config.sample.yaml config.yaml   # then edit it
  2. $NAME validate --config config.yaml
  3. $NAME run-once --config config.yaml --dry-run
  Service examples (systemd, Windows): $SHARE_DIR/examples/
NEXT
