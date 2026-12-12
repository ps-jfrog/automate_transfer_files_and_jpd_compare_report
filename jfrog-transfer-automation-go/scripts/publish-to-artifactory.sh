#!/usr/bin/env bash
set -euo pipefail

# ----------------------------
# publish-to-artifactory.sh
#
# Upload the tree produced by scripts/build-release.sh (dist/artifactory/**) to an
# Artifactory generic repository, in the same layout the ps-utils scripts use:
#
#   <repo>/jfrog-transfer-automation/<version>/<platform>/<archive, binary, .sha256>
#   <repo>/jfrog-transfer-automation/<version>/{checksums.txt,BUILD_INFO.txt,VERSION,install.sh,install.ps1}
#   <repo>/jfrog-transfer-automation/latest/...      (only with --latest, GA versions only)
#
# Example:
#   scripts/build-release.sh --version v1.0.0
#   scripts/publish-to-artifactory.sh --server-id my-art --repo jta-releases --version v1.0.0 --latest --dry-run
#   scripts/publish-to-artifactory.sh --server-id my-art --repo jta-releases --version v1.0.0 --latest
# ----------------------------

NAME="jfrog-transfer-automation"

usage() {
  cat <<'EOF2'
Usage:
  publish-to-artifactory.sh [options]

Required:
  --server-id <id>     JFrog CLI server-id of the destination Artifactory
  --repo <repo>        Destination generic repository
  --version <vX.Y.Z>   Version to publish (must already be built into dist/)

Optional:
  --latest             Also refresh <repo>/jfrog-transfer-automation/latest/ (skipped for
                       pre-release versions such as v1.0.0-rc.1)
  --dry-run            Print what would be uploaded/deleted; run nothing
  --dist <dir>         Build output dir (default: dist, relative to the module dir)
  --jf-bin <path>      Path to the jf binary (default: jf)
  -h, --help           Show this help

Notes:
  - Published version folders are immutable by convention: the script refuses to overwrite
    an existing <version>/ folder (a bad release is superseded by the next patch version).
  - Platform folder names: linux-amd64 linux-arm64 mac-amd64 mac-arm64 windows-amd64 windows-arm64.
EOF2
}

SERVER_ID="" DEST_REPO="" VERSION="" LATEST=0 DRY_RUN=0 DIST="dist" JF_BIN="jf"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --server-id) SERVER_ID="${2:-}"; shift 2 ;;
    --repo)      DEST_REPO="${2:-}"; shift 2 ;;
    --version)   VERSION="${2:-}"; shift 2 ;;
    --latest)    LATEST=1; shift ;;
    --dry-run)   DRY_RUN=1; shift ;;
    --dist)      DIST="${2:-}"; shift 2 ;;
    --jf-bin)    JF_BIN="${2:-}"; shift 2 ;;
    -h|--help)   usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 1 ;;
  esac
done

: "${SERVER_ID:?Missing --server-id}"
: "${DEST_REPO:?Missing --repo}"
: "${VERSION:?Missing --version}"

SEMVER_RE='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$'
[[ "$VERSION" =~ $SEMVER_RE ]] || { echo "Error: version '$VERSION' is not vMAJOR.MINOR.PATCH[-pre]" >&2; exit 1; }
IS_PRERELEASE=0; [[ "$VERSION" == *-* ]] && IS_PRERELEASE=1

MODDIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ART_ROOT="$MODDIR/$DIST/artifactory"
SRC="$ART_ROOT/$NAME/$VERSION"
[[ -d "$SRC" ]] || { echo "Error: $SRC not found. Run scripts/build-release.sh --version $VERSION first." >&2; exit 1; }
grep -q "^version=$VERSION\$" "$SRC/BUILD_INFO.txt" || { echo "Error: $SRC/BUILD_INFO.txt does not match version $VERSION" >&2; exit 1; }
[[ -s "$SRC/checksums.txt" ]] || { echo "Error: $SRC/checksums.txt missing" >&2; exit 1; }

if [[ $DRY_RUN -eq 0 ]]; then
  command -v "$JF_BIN" >/dev/null 2>&1 || { echo "Error: jf not found at '$JF_BIN'" >&2; exit 1; }
fi

# run <cmd...>: print in dry-run, execute otherwise
run() {
  if [[ $DRY_RUN -eq 1 ]]; then printf '[dry-run]'; printf ' "%s"' "$@"; echo; else "$@"; fi
}

echo "==> Publishing $NAME $VERSION to repo '$DEST_REPO' using server-id '$SERVER_ID'"
[[ $DRY_RUN -eq 1 ]] && echo "    (dry run: nothing will be uploaded or deleted)"

# Refuse to overwrite an already published version.
if [[ $DRY_RUN -eq 0 ]]; then
  EXISTING="$("$JF_BIN" rt s "$DEST_REPO/$NAME/$VERSION/" --server-id="$SERVER_ID" --limit=1 2>/dev/null || true)"
  if [[ "$EXISTING" == *'"path"'* ]]; then
    echo "Error: $DEST_REPO/$NAME/$VERSION/ already exists; versions are immutable. Publish a new patch version." >&2
    exit 1
  fi
else
  run "$JF_BIN" rt s "$DEST_REPO/$NAME/$VERSION/" "--server-id=$SERVER_ID" --limit=1
fi

echo
echo "Files to upload:"
( cd "$ART_ROOT" && find "$NAME/$VERSION" -type f | sort | sed 's/^/    /' )

# Upload from the artifactory/ root so the <name>/<version>/... path is preserved in the repo.
echo
(
  cd "$ART_ROOT"
  run "$JF_BIN" rt u "$NAME/$VERSION/**" "$DEST_REPO/" "--server-id=$SERVER_ID"
)

if [[ $LATEST -eq 1 ]]; then
  echo
  if [[ $IS_PRERELEASE -eq 1 ]]; then
    echo "==> --latest ignored: $VERSION is a pre-release; latest/ is not touched."
  else
    echo "==> Refreshing latest/ -> $VERSION"
    STAGE="$(mktemp -d)"
    trap 'rm -rf "$STAGE"' EXIT
    mkdir -p "$STAGE/$NAME"
    cp -R "$SRC" "$STAGE/$NAME/latest"
    # Remove the previous latest/ so files of an older version do not linger.
    run "$JF_BIN" rt del "$DEST_REPO/$NAME/latest/" "--server-id=$SERVER_ID" --quiet
    (
      cd "$STAGE"
      run "$JF_BIN" rt u "$NAME/latest/**" "$DEST_REPO/" "--server-id=$SERVER_ID"
    )
  fi
fi

echo
echo "Done. Customer-facing base URL (adapt to your server):"
echo "  <artifactory-url>/artifactory/$DEST_REPO/$NAME/$VERSION/<platform>/<file>"
echo "  JTA_BASE_URL=<artifactory-url>/artifactory/$DEST_REPO/$NAME"
