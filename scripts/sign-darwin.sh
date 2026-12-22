#!/usr/bin/env bash
set -euo pipefail

version="${1:?usage: sign-darwin.sh <version>}"
if [ -z "${APPLE_DEVELOPER_ID_P12_BASE64:-}" ]; then
  echo "APPLE_DEVELOPER_ID_P12_BASE64 is not configured; skipping macOS signing/notarization."
  exit 0
fi
if [ -z "${APPLE_DEVELOPER_ID_P12_PASSWORD:-}" ]; then
  echo "APPLE_DEVELOPER_ID_P12_PASSWORD is required when signing macOS artifacts." >&2
  exit 1
fi

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

tmp_dir="${RUNNER_TEMP:-/tmp}"
keychain="$tmp_dir/openrmm-signing-$$.keychain-db"
p12="$tmp_dir/openrmm-signing-$$.p12"
keychain_password="$(openssl rand -hex 24)"

cleanup() {
  security delete-keychain "$keychain" >/dev/null 2>&1 || true
  rm -f "$p12"
}
trap cleanup EXIT

printf '%s' "$APPLE_DEVELOPER_ID_P12_BASE64" | base64 -D > "$p12"
security create-keychain -p "$keychain_password" "$keychain"
security set-keychain-settings -lut 21600 "$keychain"
security unlock-keychain -p "$keychain_password" "$keychain"
security import "$p12" -P "$APPLE_DEVELOPER_ID_P12_PASSWORD" -A -k "$keychain"
security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$keychain_password" "$keychain" >/dev/null
security list-keychains -d user -s "$keychain" $(security list-keychains -d user | tr -d '"')

app_identity="${APPLE_DEVELOPER_ID_APPLICATION_IDENTITY:-}"
if [ -z "$app_identity" ]; then
  app_identity="$(security find-identity -v -p codesigning "$keychain" |
    sed -n 's/.*"\(Developer ID Application:.*\)"/\1/p' | head -n 1)"
fi
if [ -z "$app_identity" ]; then
  echo "No Developer ID Application identity found in the imported certificate." >&2
  exit 1
fi

installer_identity="${APPLE_DEVELOPER_ID_INSTALLER_IDENTITY:-}"
if [ -z "$installer_identity" ]; then
  installer_identity="$(security find-identity -v -p basic "$keychain" |
    sed -n 's/.*"\(Developer ID Installer:.*\)"/\1/p' | head -n 1 || true)"
fi

sign_binary() {
  codesign --force --timestamp --options runtime --sign "$app_identity" "$1"
  codesign --verify --strict --verbose=2 "$1"
}

sign_app() {
  local app="$1"
  if [ -d "$app/Contents/MacOS" ]; then
    local executable
    for executable in "$app"/Contents/MacOS/*; do
      [ -f "$executable" ] || continue
      sign_binary "$executable"
    done
  fi
  codesign --force --timestamp --options runtime --sign "$app_identity" "$app"
  codesign --verify --deep --strict --verbose=2 "$app"
  echo "Signed and verified $app"
}

for binary in \
  "dist/darwin/govnc-darwin-universal" \
  "dist/darwin/govnc-server-darwin-universal" \
  "dist/darwin/govnc-helper-darwin-universal"; do
  if [ -f "$binary" ]; then
    sign_binary "$binary"
    echo "Signed and verified $binary"
  fi
done

sign_app "dist/darwin/GoVNC.app"
sign_app "dist/darwin/OpenRMMRemote.app"

# Rebuild packages from the signed app bundles.
rm -rf build/darwin/pkgroot build/darwin/remotepkgroot
mkdir -p build/darwin/pkgroot/Applications build/darwin/remotepkgroot/Applications
cp -R dist/darwin/GoVNC.app build/darwin/pkgroot/Applications/
cp -R dist/darwin/OpenRMMRemote.app build/darwin/remotepkgroot/Applications/

build_pkg() {
  local pkg_root="$1"
  local identifier="$2"
  local output="$3"
  if [ -n "$installer_identity" ]; then
    pkgbuild \
      --root "$pkg_root" \
      --identifier "$identifier" \
      --version "$version" \
      --install-location / \
      --sign "$installer_identity" \
      "$output"
  else
    pkgbuild \
      --root "$pkg_root" \
      --identifier "$identifier" \
      --version "$version" \
      --install-location / \
      "$output"
  fi
}

build_pkg "build/darwin/pkgroot" "com.builtnetwork.govnc.viewer" "dist/darwin/GoVNC-${version}-universal.pkg"
build_pkg "build/darwin/remotepkgroot" "com.builtnetwork.openrmm.remote" "dist/darwin/OpenRMMRemote-${version}-universal.pkg"

make_zip() {
  local app_name="$1"
  local zip_name="$2"
  (
    cd dist/darwin
    rm -f "$zip_name"
    zip -qry "$zip_name" "$app_name"
  )
}

if [ -n "${APPLE_NOTARY_APPLE_ID:-}" ] && [ -n "${APPLE_NOTARY_PASSWORD:-}" ] && [ -n "${APPLE_TEAM_ID:-}" ]; then
  submit_args=(--apple-id "$APPLE_NOTARY_APPLE_ID" --team-id "$APPLE_TEAM_ID" --password "$APPLE_NOTARY_PASSWORD" --wait)
  for entry in \
    "GoVNC.app:GoVNC-${version}-universal.zip" \
    "OpenRMMRemote.app:OpenRMMRemote-${version}-universal.zip"; do
    app_name="${entry%%:*}"
    zip_name="${entry#*:}"
    make_zip "$app_name" "$zip_name"
    xcrun notarytool submit "dist/darwin/$zip_name" "${submit_args[@]}"
    xcrun stapler staple "dist/darwin/$app_name"
    xcrun stapler validate "dist/darwin/$app_name"
    # Recreate the archive after stapling so it contains the notarization ticket.
    make_zip "$app_name" "$zip_name"
  done

  if [ -n "$installer_identity" ]; then
    for pkg_name in "GoVNC-${version}-universal.pkg" "OpenRMMRemote-${version}-universal.pkg"; do
      xcrun notarytool submit "dist/darwin/$pkg_name" "${submit_args[@]}"
      xcrun stapler staple "dist/darwin/$pkg_name"
      xcrun stapler validate "dist/darwin/$pkg_name"
    done
  else
    echo "No Developer ID Installer identity found; pkg files were built unsigned and not notarized."
  fi
else
  make_zip "GoVNC.app" "GoVNC-${version}-universal.zip"
  make_zip "OpenRMMRemote.app" "OpenRMMRemote-${version}-universal.zip"
  echo "Apple notarization credentials are not configured; leaving zips signed but un-notarized."
fi

echo "macOS signing complete for GoVNC ${version}."
