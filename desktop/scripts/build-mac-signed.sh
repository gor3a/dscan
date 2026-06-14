#!/usr/bin/env bash
# Build a Developer ID-signed + notarized macOS dscan (arm64 + x64 dmg/zip),
# then verify the signature, notarization, and staple.
#
# Credentials come from the environment (APPLE_API_KEY path/ID/ISSUER). Locally
# they're loaded from desktop/.env.signing (gitignored; copy .env.signing.example).
# In CI the workflow exports them directly, so .env.signing is optional. The
# Developer ID identity is read from electron-builder.yml (mac.identity): locally
# it must be in the login keychain; in CI electron-builder imports it from
# CSC_LINK + CSC_KEY_PASSWORD.
set -euo pipefail
DESKTOP="$(cd "$(dirname "$0")/.." && pwd)"
cd "$DESKTOP"

[ "$(uname -s)" = "Darwin" ] || { echo "macOS only" >&2; exit 1; }

ENV_FILE="$DESKTOP/.env.signing"
if [ -f "$ENV_FILE" ]; then
  set -a
  # shellcheck source=/dev/null
  . "$ENV_FILE"
  set +a
fi

: "${APPLE_API_KEY:?APPLE_API_KEY not set (desktop/.env.signing locally, or CI env)}"
: "${APPLE_API_KEY_ID:?APPLE_API_KEY_ID not set}"
: "${APPLE_API_ISSUER:?APPLE_API_ISSUER not set}"

# Expand a leading ~ in the key path and confirm the .p8 exists.
APPLE_API_KEY="${APPLE_API_KEY/#\~/$HOME}"
export APPLE_API_KEY
[ -f "$APPLE_API_KEY" ] || { echo "API key not found: $APPLE_API_KEY" >&2; exit 1; }

export DSCAN_SIGN=1   # afterPack.cjs: Developer ID-sign the Go sidecar

echo "==> building universal Go sidecar"
./scripts/build-sidecar.sh

echo "==> building renderer"
npm run build

echo "==> packaging + signing + notarizing the app (arm64 + x64) — can take a few minutes"
npx electron-builder --mac --arm64 --x64 --publish never

VERSION="$(node -p 'require("./package.json").version')"
DMGS=("release/dscan-$VERSION-arm64.dmg" "release/dscan-$VERSION-x64.dmg")

# electron-builder notarizes + staples the .app, then wraps it in the dmg, but it
# does NOT notarize the dmg wrapper. Notarize + staple each dmg so a downloaded
# dmg validates offline (no Gatekeeper prompt on the dmg itself). The submission
# is quick since the contained app is already notarized.
for dmg in "${DMGS[@]}"; do
  echo "==> notarizing + stapling $dmg"
  xcrun notarytool submit "$dmg" \
    --key "$APPLE_API_KEY" --key-id "$APPLE_API_KEY_ID" --issuer "$APPLE_API_ISSUER" --wait
  xcrun stapler staple "$dmg"
done

echo "==> verifying (version $VERSION)"
fail=0
for app in release/mac/dscan.app release/mac-arm64/dscan.app; do
  echo "--- $app"
  codesign --verify --deep --strict --verbose=2 "$app" || fail=1
  spctl -a -vvv "$app" || fail=1
  xcrun stapler validate "$app" || fail=1
done
for dmg in "${DMGS[@]}"; do
  echo "--- $dmg"
  xcrun stapler validate "$dmg" || fail=1
done
[ "$fail" -eq 0 ] || { echo "VERIFICATION FAILED — do not ship" >&2; exit 1; }
echo "==> OK: signed, notarized, stapled. Artifacts in release/"
