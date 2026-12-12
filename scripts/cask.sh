#!/usr/bin/env bash
# Print the Homebrew cask for a PUBLISHED dscan release. The two sha256 values
# are the digests GitHub reports for the release's .dmg assets, so they are the
# hashes of exactly what users download.
#
# Usage: scripts/cask.sh [vX.Y.Z] > /path/to/homebrew-tap/Casks/dscan.rb
#        (defaults to the latest version tag)
set -euo pipefail
cd "$(dirname "$0")/.."
# shellcheck source=scripts/release_lib.sh
. "$(dirname "$0")/release_lib.sh"

TAG="${1:-}"
if [ -z "$TAG" ]; then
  TAG=$(git tag --sort=-v:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -1)
fi
[ -n "$TAG" ] || die "no version tag found; pass one explicitly (e.g. scripts/cask.sh v0.10.0)"
case "$TAG" in v*) ;; *) TAG="v$TAG" ;; esac
VERSION="${TAG#v}"

command -v gh >/dev/null 2>&1 || die "missing tool: gh"
gh auth status >/dev/null 2>&1 || die "gh is not authenticated"

draft=$(gh release view "$TAG" --json isDraft --jq .isDraft 2>/dev/null) \
  || die "no GitHub release for $TAG"
[ "$draft" = false ] || die "$TAG is still a draft; publish it first (scripts/publish.sh $TAG)"

# asset_sha NAME -> the asset's sha256 (GitHub reports it as "sha256:<hex>").
asset_sha() {
  local d
  d=$(gh release view "$TAG" --json assets --jq ".assets[] | select(.name == \"$1\") | .digest")
  printf '%s\n' "${d#sha256:}"
}

ARM=$(asset_sha "dscan-$VERSION-arm64.dmg")
INTEL=$(asset_sha "dscan-$VERSION-x64.dmg")
is_sha256 "$ARM" || die "no sha256 digest for dscan-$VERSION-arm64.dmg on $TAG"
is_sha256 "$INTEL" || die "no sha256 digest for dscan-$VERSION-x64.dmg on $TAG"

render_cask "$VERSION" "$ARM" "$INTEL"
