#!/usr/bin/env node
/**
 * Builds govnc-release-manifest.json and SHA256SUMS from the release artifact
 * directory. OpenRMM's pinned-import script consumes this manifest after
 * downloading a GoVNC GitHub Release.
 *
 * Usage: node scripts/release-manifest.mjs <dist-dir> <version> <output-file>
 */
import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";

const [distDir = "dist", version = "0.0.0-dev", outputFile = "dist/govnc-release-manifest.json"] = process.argv.slice(2);

function artifact(relativePath) {
  const full = path.join(distDir, relativePath);
  if (!fs.existsSync(full)) {
    throw new Error(`Missing release artifact: ${full}`);
  }
  const bytes = fs.readFileSync(full);
  return {
    file: path.basename(relativePath),
    sha256: createHash("sha256").update(bytes).digest("hex"),
    size: bytes.length,
  };
}

const manifest = {
  schema: 1,
  version,
  artifacts: {
    "windows-amd64": {
      client: artifact("windows/GoVNC.exe"),
      server: artifact("windows/GoVNCServer.exe"),
      package: artifact(`windows/GoVNC-${version}-x64.msi`),
    },
    "linux-amd64": {
      client: artifact("linux/govnc-linux-amd64"),
      server: artifact("linux/govnc-server-linux-amd64"),
      package: artifact(`linux/govnc-${version}-amd64.deb`),
      rpm: artifact(`linux/govnc-${version}-amd64.rpm`),
    },
    "linux-arm64": {
      client: artifact("linux/govnc-linux-arm64"),
      server: artifact("linux/govnc-server-linux-arm64"),
      package: artifact(`linux/govnc-${version}-arm64.deb`),
      rpm: artifact(`linux/govnc-${version}-arm64.rpm`),
    },
    "darwin-amd64": {
      client: artifact("darwin/govnc-darwin-universal"),
      server: artifact("darwin/govnc-server-darwin-universal"),
      package: artifact(`darwin/GoVNC-${version}-universal.pkg`),
      viewerApp: artifact(`darwin/GoVNC-${version}-universal.zip`),
      serverApp: artifact(`darwin/OpenRMMRemote-${version}-universal.zip`),
      serverPackage: artifact(`darwin/OpenRMMRemote-${version}-universal.pkg`),
    },
    "darwin-arm64": {
      client: artifact("darwin/govnc-darwin-universal"),
      server: artifact("darwin/govnc-server-darwin-universal"),
      package: artifact(`darwin/GoVNC-${version}-universal.pkg`),
      viewerApp: artifact(`darwin/GoVNC-${version}-universal.zip`),
      serverApp: artifact(`darwin/OpenRMMRemote-${version}-universal.zip`),
      serverPackage: artifact(`darwin/OpenRMMRemote-${version}-universal.pkg`),
    },
  },
};

fs.mkdirSync(path.dirname(outputFile), { recursive: true });
fs.writeFileSync(outputFile, `${JSON.stringify(manifest, null, 2)}\n`, "utf8");

const lines = [];
for (const entry of fs.readdirSync(distDir, { withFileTypes: true })) {
  if (!entry.isDirectory()) continue;
  for (const child of fs.readdirSync(path.join(distDir, entry.name), { withFileTypes: true })) {
    if (!child.isFile()) continue;
    const bytes = fs.readFileSync(path.join(distDir, entry.name, child.name));
    // Release assets and the dry-run download bundle are published flat, so
    // checksum entries use the same flat basenames.
    lines.push(`${createHash("sha256").update(bytes).digest("hex")}  ${child.name}`);
  }
}
lines.sort();
fs.writeFileSync(path.join(distDir, "SHA256SUMS"), `${lines.join("\n")}\n`, "utf8");
console.log(`Wrote ${outputFile} for GoVNC ${version} (${lines.length} artifacts)`);
