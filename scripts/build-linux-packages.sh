#!/usr/bin/env bash
set -euo pipefail

version="${1:?usage: build-linux-packages.sh <version> [arch...]}"
shift
if [ "$#" -eq 0 ]; then
  set -- amd64
fi
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

for arch in "$@"; do
  cfg="dist/linux/nfpm-${arch}.yaml"
  cat > "$cfg" <<EOF
name: govnc
arch: ${arch}
platform: linux
version: ${version}
release: "1"
section: net
priority: optional
maintainer: BuiltNetwork <support@builtnetworks.com>
description: GoVNC viewer and on-demand server for OpenRMM remote sessions
contents:
  - src: dist/linux/govnc-linux-${arch}
    dst: /usr/bin/govnc
    file_info:
      mode: 0755
  - src: dist/linux/govnc-server-linux-${arch}
    dst: /usr/bin/govnc-server
    file_info:
      mode: 0755
  - src: packaging/linux/govnc.desktop
    dst: /usr/share/applications/govnc.desktop
    file_info:
      mode: 0644
overrides:
  deb:
    scripts:
      postinstall: packaging/linux/postinstall.sh
  rpm:
    scripts:
      postinstall: packaging/linux/postinstall.sh
EOF
  nfpm package --config "$cfg" --packager deb --target "dist/linux/govnc-${version}-${arch}.deb"
  nfpm package --config "$cfg" --packager rpm --target "dist/linux/govnc-${version}-${arch}.rpm"
done
