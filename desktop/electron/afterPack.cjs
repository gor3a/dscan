// electron-builder afterPack hook (macOS only).
//
// Runs after the .app is assembled but BEFORE electron-builder signs it. Two
// modes, selected by the DSCAN_SIGN env var:
//
//   DSCAN_SIGN=1  — release builds (scripts/build-mac-signed.sh). electron-builder
//     signs the bundle + Electron helpers with the Developer ID identity and then
//     notarizes, but it does NOT sign binaries copied via extraResources. The Go
//     sidecar (Contents/Resources/dscan) is exactly that, so we sign it here with
//     the Developer ID identity + hardened runtime + a secure timestamp. The
//     outer bundle signature then seals over it and notarization covers it.
//
//   unset — local dev builds (npm run dist, which sets
//     CSC_IDENTITY_AUTO_DISCOVERY=false so electron-builder skips real signing).
//     We ad-hoc sign the sidecar + bundle and strip quarantine so a locally-built
//     app keeps a stable code identity across launches, avoiding the per-launch
//     macOS permission re-prompt caused by Gatekeeper App Translocation. This is
//     a local-only stopgap; a distributed ad-hoc build is still quarantined.

const { execFileSync } = require('node:child_process')
const path = require('node:path')
const fs = require('node:fs')

/** @param {import('electron-builder').AfterPackContext} context */
module.exports = async function afterPack(context) {
  if (context.electronPlatformName !== 'darwin') return

  const appName = `${context.packager.appInfo.productFilename}.app`
  const appPath = path.join(context.appOutDir, appName)
  const sidecar = path.join(appPath, 'Contents', 'Resources', 'dscan')

  if (process.env.DSCAN_SIGN === '1') {
    let identity =
      process.env.CSC_NAME || context.packager.platformSpecificBuildOptions.identity
    if (!identity) {
      throw new Error(
        'DSCAN_SIGN=1 but no signing identity found (set mac.identity or CSC_NAME)',
      )
    }
    // electron-builder's mac.identity is the bare name (no type prefix), which
    // codesign treats as a substring — ambiguous here because the same name +
    // team exists under both "Developer ID Application:" and "Apple Distribution:".
    // Prefix it so codesign selects the Developer ID cert unambiguously.
    if (!identity.startsWith('Developer ID Application:')) {
      identity = `Developer ID Application: ${identity}`
    }
    // Sign only the sidecar; electron-builder signs the rest of the bundle next.
    if (fs.existsSync(sidecar)) {
      execFileSync(
        'codesign',
        ['--force', '--sign', identity, '--options', 'runtime', '--timestamp', sidecar],
        { stdio: 'inherit' },
      )
      console.log(`afterPack: Developer ID-signed sidecar w/ hardened runtime (${identity})`)
    }
    return
  }

  // Local dev stopgap: ad-hoc sign + de-quarantine.
  const sign = (target, deep) =>
    execFileSync(
      'codesign',
      ['--force', ...(deep ? ['--deep'] : []), '--sign', '-', '--timestamp=none', target],
      { stdio: 'inherit' },
    )

  // Sign the nested sidecar first (a Mach-O in Resources/, which --deep does not
  // cover), then deep-sign the bundle so its seal covers the Electron helpers and
  // framework. Deep ad-hoc signing is required because cross-built (x64) helpers
  // ship unsigned, and signing the outer bundle non-deep rejects unsigned nested
  // code.
  if (fs.existsSync(sidecar)) sign(sidecar, false)
  sign(appPath, true)

  // Remove quarantine so a locally-built app isn't path-randomized by Gatekeeper.
  try {
    execFileSync('xattr', ['-dr', 'com.apple.quarantine', appPath], { stdio: 'inherit' })
  } catch {
    // No quarantine attribute present (the common case for a local build) — fine.
  }

  console.log(`afterPack: ad-hoc signed + de-quarantined ${appName}`)
}
