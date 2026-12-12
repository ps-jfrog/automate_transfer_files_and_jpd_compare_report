#!/usr/bin/env bash
# build-release.sh - offline cross-compile + packaging for jfrog-transfer-automation.
#
# Needs only: bash, go, git, tar, gzip, zip, and sha256sum or shasum.
# It is the offline-verifiable equivalent of .goreleaser.yaml and produces:
#
#   dist/jfrog-transfer-automation_<version>_<os>_<arch>.tar.gz   (.zip on windows)
#   dist/install.sh, dist/install.ps1   customer installers (also in checksums.txt)
#   dist/checksums.txt                  SHA-256, "<hash>  <file>"
#   dist/BUILD_INFO.txt                 ps-utils-style manifest
#   dist/artifactory/jfrog-transfer-automation/<version>/<platform>/<files>
#                                       generic-repo tree for publish-to-artifactory.sh
#
# Platform names used in the Artifactory tree (defined ONCE, here):
#   linux-amd64 linux-arm64 mac-amd64 mac-arm64 windows-amd64 windows-arm64
# (ps-utils used "mac-arm64" in its script but "macos-arm64" in its README;
#  we standardise on "mac-*".)
set -euo pipefail

NAME="jfrog-transfer-automation"
# <goos>/<goarch>|<platform name in the Artifactory tree>
ALL_TARGETS=(
  "linux/amd64|linux-amd64"
  "linux/arm64|linux-arm64"
  "darwin/amd64|mac-amd64"
  "darwin/arm64|mac-arm64"
  "windows/amd64|windows-amd64"
  "windows/arm64|windows-arm64"
)

usage() {
  cat <<'USAGE'
Usage: scripts/build-release.sh [options]

  --version vX.Y.Z   Version to build (default: tag on HEAD, else git describe)
  --snapshot         Allow a dirty tree / non-semver / untagged version (never publish these)
  --only <os/arch>   Build one platform only, e.g. linux/amd64 (fast local check)
  --out <dir>        Output directory (default: dist, relative to the module dir)
  -h, --help         Show this help

Without --snapshot the script refuses a dirty git tree and any version that is
not vMAJOR.MINOR.PATCH[-prerelease]. SOURCE_DATE_EPOCH (if set) overrides the
build date, otherwise the last commit time is used, so builds are reproducible.
USAGE
}

VERSION="" SNAPSHOT=0 ONLY="" OUT="dist"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)  VERSION="${2:?--version needs a value}"; shift 2 ;;
    --snapshot) SNAPSHOT=1; shift ;;
    --only)     ONLY="${2:?--only needs os/arch}"; shift 2 ;;
    --out)      OUT="${2:?--out needs a dir}"; shift 2 ;;
    -h|--help)  usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

die() { echo "error: $*" >&2; exit 1; }

MODDIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$MODDIR"
command -v go  >/dev/null || die "go not found"
command -v git >/dev/null || die "git not found"
command -v zip >/dev/null || die "zip not found"
command -v tar >/dev/null || die "tar not found"
if command -v sha256sum >/dev/null; then SHA=(sha256sum)
elif command -v shasum >/dev/null; then SHA=(shasum -a 256)
else die "need sha256sum or shasum"; fi

REPO_ROOT="$(git rev-parse --show-toplevel)"
MODPATH="$(go list -m)"
VPKG="$MODPATH/internal/version"

# ---- version ---------------------------------------------------------------
if [[ -z "$VERSION" ]]; then
  if ! VERSION="$(git describe --tags --exact-match 2>/dev/null)"; then
    VERSION="$(git describe --tags --always --dirty)"
    [[ $SNAPSHOT -eq 1 ]] || die "HEAD is not on a tag (describe: $VERSION); use --version vX.Y.Z or --snapshot"
    VERSION="snapshot-$VERSION"
  fi
fi
SEMVER_RE='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$'
if [[ $SNAPSHOT -eq 0 ]]; then
  [[ "$VERSION" =~ $SEMVER_RE ]] || die "version '$VERSION' is not vMAJOR.MINOR.PATCH[-pre]; use --snapshot for dev builds"
  [[ -z "$(git status --porcelain)" ]] || die "git tree is dirty (commit or stash, or use --snapshot)"
fi
# The version becomes part of file and directory names: keep it path-safe.
[[ "$VERSION" =~ ^[0-9A-Za-z._-]+$ ]] || die "version '$VERSION' contains characters unsafe for file names"

COMMIT="$(git rev-parse --short=12 HEAD)"
[[ -z "$(git status --porcelain)" ]] || COMMIT="$COMMIT-dirty"
EPOCH="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}"
fmt_epoch() { date -u -d "@$EPOCH" "$1" 2>/dev/null || date -u -r "$EPOCH" "$1"; }
DATE="$(fmt_epoch +%Y-%m-%dT%H:%M:%SZ)"
TOUCH_STAMP="$(fmt_epoch +%Y%m%d%H%M.%S)"
LDFLAGS="-s -w -X $VPKG.Version=$VERSION -X $VPKG.Commit=$COMMIT -X $VPKG.Date=$DATE"

# ---- target selection --------------------------------------------------------
TARGETS=()
for t in "${ALL_TARGETS[@]}"; do
  if [[ -z "$ONLY" || "${t%%|*}" == "$ONLY" ]]; then TARGETS+=("$t"); fi
done
[[ ${#TARGETS[@]} -gt 0 ]] || die "--only '$ONLY' matches no supported target (os/arch from: linux darwin windows x amd64 arm64)"

echo "==> $NAME $VERSION  commit=$COMMIT  date=$DATE  targets=${#TARGETS[@]}"

DIST="$MODDIR/$OUT"
[[ "$DIST" != "/" && "$DIST" != "$MODDIR" ]] || die "refusing to use '$OUT' as output dir"
rm -rf "$DIST"
STAGE="$DIST/.stage"
ART="$DIST/artifactory/$NAME/$VERSION"
mkdir -p "$STAGE" "$ART"

tar_is_gnu=0; [[ "$(tar --version 2>/dev/null || true)" == *GNU* ]] && tar_is_gnu=1
make_tar() { # <archive> <dir-with-files>
  local owner=(--uid 0 --gid 0 --uname root --gname root)
  [[ $tar_is_gnu -eq 1 ]] && owner=(--owner=0 --group=0 --numeric-owner --sort=name)
  tar "${owner[@]}" -cf - -C "$2" . | gzip -n -9 >"$1"
}

PLATFORMS=() ARCHIVES=()
for t in "${TARGETS[@]}"; do
  osarch="${t%%|*}"; platform="${t##*|}"
  goos="${osarch%/*}"; goarch="${osarch#*/}"
  bin="$NAME"; [[ $goos == windows ]] && bin="$NAME.exe"
  base="${NAME}_${VERSION}_${goos}_${goarch}"
  echo "==> building $osarch ($platform)"

  pkg="$STAGE/$base"
  mkdir -p "$pkg/examples"
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
    go build -trimpath -ldflags "$LDFLAGS" -o "$pkg/$bin" ./cmd/$NAME

  cp "$MODDIR/../jfrog-transfer-automation/config.sample.yaml" "$pkg/config.sample.yaml"
  cp "$MODDIR/README.md" "$pkg/README.md"
  cp "$MODDIR"/examples/* "$pkg/examples/"
  [[ -f "$REPO_ROOT/LICENSE" ]] && cp "$REPO_ROOT/LICENSE" "$pkg/LICENSE"
  find "$pkg" -exec touch -t "$TOUCH_STAMP" {} +

  if [[ $goos == windows ]]; then
    archive="$base.zip"
    (cd "$pkg" && zip -X -q -r "$DIST/$archive" .)
  else
    archive="$base.tar.gz"
    make_tar "$DIST/$archive" "$pkg"
  fi

  # Artifactory tree: archive + bare binary + per-file checksum
  pdir="$ART/$platform"
  mkdir -p "$pdir"
  cp "$DIST/$archive" "$pdir/$archive"
  cp "$pkg/$bin" "$pdir/$bin"
  PLATFORMS+=("$platform"); ARCHIVES+=("$archive")

  # Smoke-test the binary when it can run on this host.
  if [[ "$goos" == "$(go env GOOS)" && "$goarch" == "$(go env GOARCH)" ]]; then
    echo "    smoke test: $("$pkg/$bin" version | head -1)"
  fi
done
rm -rf "$STAGE"

# ---- installers (published next to the archives) -------------------------------
for f in install.sh install.ps1; do cp "$MODDIR/scripts/$f" "$DIST/$f"; ARCHIVES+=("$f"); done

# ---- checksums + manifest ----------------------------------------------------
( cd "$DIST" && "${SHA[@]}" "${ARCHIVES[@]}" >checksums.txt )
[[ -s "$DIST/checksums.txt" ]] || die "no checksums produced"
cp "$DIST/checksums.txt" "$ART/checksums.txt"
cp "$DIST/install.sh" "$DIST/install.ps1" "$ART/"
for p in "${PLATFORMS[@]}"; do
  ( cd "$ART/$p" && "${SHA[@]}" -- * >../"$p.sha256.tmp" ) && mv "$ART/$p.sha256.tmp" "$ART/$p/SHA256SUMS"
done
echo "$VERSION" >"$ART/VERSION"

join_by() { local IFS="$1"; shift; echo "$*"; }
cat >"$DIST/BUILD_INFO.txt" <<INFO
name=$NAME
version=$VERSION
commit=$COMMIT
built_at_utc=$DATE
platforms=$(join_by , "${PLATFORMS[@]}")
INFO
cp "$DIST/BUILD_INFO.txt" "$ART/BUILD_INFO.txt"

echo
echo "==> done. Artifacts in $DIST:"
printf '    %s\n' "${ARCHIVES[@]}"
echo "    checksums.txt  BUILD_INFO.txt  artifactory/$NAME/$VERSION/"
echo "    verify: (cd $OUT && ${SHA[*]} -c checksums.txt)"
