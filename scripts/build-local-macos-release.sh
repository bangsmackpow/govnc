#!/usr/bin/env bash
# Builds a local, unsigned/ad-hoc macOS validation release for OpenRMM.
# This is NOT a production release: it only includes Windows cross-build
# placeholders required by the legacy manifest plus universal macOS artifacts.
#
# Usage: scripts/build-local-macos-release.sh [version]
# Requires: Go, Xcode command line tools (lipo/swiftc/pkgbuild), node.
set -euo pipefail

version="${1:-2.0.0-dev}"
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

if [ "$(uname -s)" != "Darwin" ]; then
  echo "This local validation build must run on macOS." >&2
  exit 1
fi
for tool in go lipo xcrun codesign pkgbuild zip node; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "Missing required tool: $tool" >&2
    exit 1
  fi
done

work="build/local-macos"
out="build/local-macos-release/$version"
rm -rf "$work" "$out"
mkdir -p "$work" "$out"
ldflags="-s -w -X github.com/bangsmackpow/govnc/internal/buildinfo.Version=$version"

echo "Building universal macOS Go binaries ($version)..."
for arch in amd64 arm64; do
  CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" go build -trimpath -ldflags "$ldflags" -o "$work/govnc-$arch" ./cmd/govnc
  CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath -ldflags "$ldflags" -o "$work/govnc-server-$arch" ./cmd/govnc-server
done
lipo -create "$work/govnc-amd64" "$work/govnc-arm64" -output "$out/govnc-darwin-universal"
lipo -create "$work/govnc-server-amd64" "$work/govnc-server-arm64" -output "$out/govnc-server-darwin-universal"
chmod +x "$out/govnc-darwin-universal" "$out/govnc-server-darwin-universal"

echo "Building universal Swift helper..."
for target in arm64 x86_64; do
  xcrun --sdk macosx swiftc -O -swift-version 5 -target "$target-apple-macos14.0" -o "$work/govnc-helper-$target" native/darwin/main.swift
done
lipo -create "$work/govnc-helper-arm64" "$work/govnc-helper-x86_64" -output "$out/govnc-helper-darwin-universal"
chmod +x "$out/govnc-helper-darwin-universal"

echo "Cross-building Windows compatibility binaries..."
windows_ldflags="$ldflags -H=windowsgui"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$windows_ldflags" -o "$out/GoVNC.exe" ./cmd/govnc
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$windows_ldflags" -o "$out/GoVNCServer.exe" ./cmd/govnc-server

echo "Assembling ad-hoc signed app bundles..."
app="$work/GoVNC.app"
remote="$work/OpenRMMRemote.app"
mkdir -p "$app/Contents/MacOS" "$remote/Contents/MacOS"
cp "$out/govnc-darwin-universal" "$app/Contents/MacOS/GoVNC"
chmod +x "$app/Contents/MacOS/GoVNC"
sed "s/@@VERSION@@/$version/g" packaging/macos/Info.plist > "$app/Contents/Info.plist"

cp "$out/govnc-server-darwin-universal" "$remote/Contents/MacOS/govnc-server"
cp "$out/govnc-helper-darwin-universal" "$remote/Contents/MacOS/govnc-helper"
chmod +x "$remote/Contents/MacOS/govnc-server" "$remote/Contents/MacOS/govnc-helper"
sed "s/@@VERSION@@/$version/g" packaging/macos/OpenRMMRemote-Info.plist > "$remote/Contents/Info.plist"
printf 'APPL????' > "$remote/Contents/PkgInfo"

for binary in \
  "$out/govnc-darwin-universal" \
  "$out/govnc-server-darwin-universal" \
  "$out/govnc-helper-darwin-universal" \
  "$app/Contents/MacOS/GoVNC" \
  "$remote/Contents/MacOS/govnc-server" \
  "$remote/Contents/MacOS/govnc-helper"; do
  codesign --force --sign - "$binary"
done
codesign --force --sign - "$app"
codesign --force --sign - "$remote"
codesign --verify --deep --strict --verbose=2 "$app"
codesign --verify --deep --strict --verbose=2 "$remote"

echo "Creating zips and packages..."
(cd "$work" && zip -qry "$out/GoVNC-$version-universal.zip" GoVNC.app)
(cd "$work" && zip -qry "$out/OpenRMMRemote-$version-universal.zip" OpenRMMRemote.app)

mkdir -p "$work/pkgroot/Applications" "$work/remotepkgroot/Applications"
cp -R "$app" "$work/pkgroot/Applications/"
cp -R "$remote" "$work/remotepkgroot/Applications/"
pkgbuild --root "$work/pkgroot" --identifier com.builtnetwork.govnc.viewer --version "$version" --install-location / "$out/GoVNC-$version-universal.pkg"
pkgbuild --root "$work/remotepkgroot" --identifier com.builtnetwork.openrmm.remote --version "$version" --install-location / "$out/OpenRMMRemote-$version-universal.pkg"

node - "$out" "$version" <<'NODE'
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const out = path.resolve(process.argv[2]);
const version = process.argv[3];
function artifact(file) {
  const bytes = fs.readFileSync(path.join(out, file));
  return { file, sha256: crypto.createHash("sha256").update(bytes).digest("hex"), size: bytes.length };
}
const mac = {
  client: artifact("govnc-darwin-universal"),
  server: artifact(`OpenRMMRemote-${version}-universal.zip`),
  package: artifact(`GoVNC-${version}-universal.pkg`),
  viewerApp: artifact(`GoVNC-${version}-universal.zip`),
  serverApp: artifact(`OpenRMMRemote-${version}-universal.zip`),
  serverPackage: artifact(`OpenRMMRemote-${version}-universal.pkg`),
};
const manifest = {
  schema: 1,
  version,
  artifacts: {
    "windows-amd64": {
      client: artifact("GoVNC.exe"),
      server: artifact("GoVNCServer.exe"),
    },
    "darwin-amd64": mac,
    "darwin-arm64": mac,
  },
};
fs.writeFileSync(path.join(out, "govnc-release-manifest.json"), `${JSON.stringify(manifest, null, 2)}\n`);
NODE

echo "Local unsigned GoVNC validation release ready: $out"
echo "Bundles are ad-hoc signed; they are NOT Developer ID signed or notarized."
echo "Stage into OpenRMM with:"
echo "  GOVNC_RELEASE_DIR=\"$root/$out\" GOVNC_RELEASE_VERSION=\"$version\" pnpm stage:govnc"
