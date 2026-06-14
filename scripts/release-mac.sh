#!/usr/bin/env bash
# Build the signed + notarized macOS artifacts locally and attach them to the
# CI-drafted GitHub release for a tag. CI (desktop.yml) builds Linux only; this
# script owns the macOS half of a release.
#
# Usage: scripts/release-mac.sh [vX.Y.Z]   (defaults to the latest version tag)
# Run AFTER CI has drafted the release, BEFORE scripts/publish.sh.
set -euo pipefail
cd "$(dirname "$0")/.."

[ "$(uname -s)" = "Darwin" ] || { echo "macOS only" >&2; exit 1; }
command -v gh >/dev/null 2>&1 || { echo "missing tool: gh" >&2; exit 1; }
gh auth status >/dev/null 2>&1 || { echo "gh is not authenticated" >&2; exit 1; }

TAG="${1:-}"
if [ -z "$TAG" ]; then
  TAG=$(git tag --sort=-v:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -1)
fi
[ -n "$TAG" ] || { echo "no version tag found; pass one (e.g. scripts/release-mac.sh v0.9.0)" >&2; exit 1; }
case "$TAG" in v*) ;; *) TAG="v$TAG" ;; esac
VERSION="${TAG#v}"

# The release must already exist (drafted by CI) before we upload mac assets.
gh release view "$TAG" >/dev/null 2>&1 || { echo "no GitHub release for $TAG yet (has CI finished?)" >&2; exit 1; }

echo "==> building signed + notarized macOS artifacts for $TAG"
./desktop/scripts/build-mac-signed.sh

REL="desktop/release"
assets=(
  "$REL/dscan-$VERSION-arm64.dmg"
  "$REL/dscan-$VERSION-x64.dmg"
  "$REL/dscan-$VERSION-arm64-mac.zip"
  "$REL/dscan-$VERSION-mac.zip"
  "$REL/dscan-$VERSION-arm64-mac.zip.blockmap"
  "$REL/dscan-$VERSION-mac.zip.blockmap"
  "$REL/latest-mac.yml"
)
missing=""
for a in "${assets[@]}"; do [ -f "$a" ] || missing="$missing $a"; done
[ -z "$missing" ] || { echo "build did not produce expected assets:$missing" >&2; exit 1; }

echo "==> uploading macOS assets to $TAG (--clobber)"
gh release upload "$TAG" "${assets[@]}" --clobber

echo "==> done. macOS assets attached to $TAG. Next: scripts/publish.sh $TAG"
