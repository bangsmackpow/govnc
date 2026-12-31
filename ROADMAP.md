# GoVNC Roadmap and Next Steps

Status as of 2026-12-21. Legacy C# **1.3.8** remains the production Windows viewer/server in OpenRMM
(`scripts/govnc-release.json` pin in the `rmm` repository). Go **2.0 Milestone 1** is implemented and verified in
CI plus a release dry run; promotion is gated on two manual validation passes below.

## Milestone 1 — Go cross-platform rewrite (implemented, pending manual exit checks)

### Completed

- [x] RFB 3.3/3.7/3.8 client + headless server, None/VNC auth, VeNCrypt 0.2 X509None/X509Vnc/X509Plain over TLS 1.2
  with SHA-256 pinning, Raw/CopyRect/RRE/Hextile/ZRLE, cursor/clipboard/input.
- [x] OpenRMM WebSocket relay transport (`internal/relayws`) and `govnc://`/relay-fragment parsing.
- [x] Browser viewer transport (`internal/browserwire`, `internal/rfb/browser.go`): opt-in via `GOVNC_BROWSER_KEY`,
  advertised as RFB security type `129` alongside VeNCrypt (`19`) so native and browser viewers share the relay
  stream, AES-256-GCM framing with direction counters, JSON hello/client hello, Raw/ZRLE updates, cursor, clipboard,
  pointer/keysym input, ping/pong, capabilities file for agent/portal discovery, and Go tests covering RFB security
  negotiation, ZRLE frames, cursor, input, clipboard, ping, refresh, raw fallback, and framing tamper/replay
  rejection.
- [x] Gio viewer (`internal/viewer`): prompts, reconnect with backoff, full screen, clipboard sync modes, remote
  cursor rendering, view-only, Fit/1:1, unit tests.
- [x] Windows pure-Go backend: GDI capture, `SendInput`, Unicode clipboard, color/monochrome cursor capture,
  active/secure desktop tracking with clipboard pause, Ctrl+Alt+Del SAS event bridge.
- [x] Linux X11 backend: `xgb` + XTEST capture/input/clipboard, Wayland/no-DISPLAY refusal, Xvfb integration test.
- [x] macOS native helper (`native/darwin/main.swift`): ScreenCaptureKit capture, CGEvent input, NSPasteboard
  clipboard, permission preflight; bundled in `OpenRMMRemote.app`; Go launcher over stdin/stdout.
- [x] CI on Ubuntu, Windows, macOS (`macos-15`), native `ubuntu-24.04-arm`, legacy C# non-UI tests, and macOS
  universal viewer/server + helper build checks.
- [x] Release workflow dry run (`workflow_dispatch`) builds Windows EXE/MSI, Linux amd64/arm64 `.deb`/`.rpm`,
  macOS universal `GoVNC.app`/`OpenRMMRemote.app` zips/pkgs, release manifest and `SHA256SUMS`.
- [x] Compatibility tests: Go RFB client ↔ legacy C# mock server (None/VNC/VeNCrypt modes) and legacy C#
  `GoVNC.exe` viewer ↔ Go server over pinned TLS.

### Exit checks (manual, required before tagging 2.0)

**macOS real hardware or VM checklist:**

- [ ] Run the universal `OpenRMMRemote.app` and verify the preflight error names Screen Recording/Accessibility
  when either is missing.
- [ ] Grant Screen Recording + Accessibility in System Settings, restart, and verify capture of the main display
  at native pixel dimensions.
- [ ] Verify mouse move/drag/buttons/wheel, keyboard text/modifiers/shortcuts, and both clipboard directions.
- [ ] Verify `govnc-server` startup failure on missing permissions is logged as a `fatal:` reason and the helper
  exits cleanly; verify no listening socket exists.
- [ ] Note any TCC re-prompt behavior after replacing/rebuilding the unsigned app bundle.

**Windows agent checklist (existing OpenRMM agent harness, no production changes):**

- [ ] Stage a temporary release directory containing the Go Windows `GoVNCServer.exe`/`GoVNC.exe` and load it via
  the local agent/relay test path.
- [ ] Confirm the agent launches the Go `GoVNCServer.exe`, the legacy C# viewer connects through the relay, and a
  live frame renders.
- [ ] Verify pointer/keyboard/clipboard, cursor shape updates (including I-beam/resize and hidden cursor), and
  reconnect behavior.
- [ ] Lock the session / trigger UAC and confirm capture and input follow the active desktop, clipboard pauses on
  the secure desktop, and Ctrl+Alt+Del signals `GOVNC_SAS_EVENT` without leaving modifiers latched.
- [ ] Confirm logs/fingerprint file match the legacy agent contract (`tls-fingerprint=`, `GOVNC_LOG`,
  `GOVNC_TLS_FINGERPRINT_FILE`, exit on viewer disconnect/expiry).

### Promotion / release sequence after exit checks pass

1. Fix any defects found on the same branch; rerun local tests + CI.
2. Tag the release in `bangsmackpow/govnc` (for example `v2.0.0`) so `release.yml` publishes the GitHub Release
   with `govnc-release-manifest.json`, `SHA256SUMS`, Windows EXE/MSI, Linux amd64/arm64 binaries/packages, and
   macOS universal viewer/server bundles. Keep code signing/notarization as a follow-on unless certificates are
   ready.
3. In OpenRMM, update `scripts/govnc-release.json` to the release version, place the unpacked release under
   `.local/govnc-release/<version>/`, run `pnpm stage:govnc`, verify both legacy `manifest.json` and signed
   `manifest-v2.json`, and deploy. Keep Windows production on 1.3.8 until the Windows checklist has passed; stage
   the platform manifest for Linux/macOS only when Milestone 2 agent launch support exists.
4. Preserve legacy compatibility: older agents continue to use `/govnc/manifest.json` and `GoVNCServer.exe` paths
   for the transition window.

## Milestone 2 — Cross-platform agent foundation (OpenRMM repo)

Goal: make the Go agent installable, supervised, and self-updating on Linux and macOS, with platform-aware
downloads and capabilities. No production GoVNC pin change is needed to start this work.

1. **Platform abstraction in the agent**
   - Split Windows-specific service paths, state/ACL handling, logging, install directory, and updater behind
     `GOOS` files: Windows SCM, Linux systemd, macOS launchd.
   - State/log paths: systemd (`/var/lib/openrmm`, `/var/log/openrmm` or journald) and macOS
     (`/Library/Application Support/OpenRMM`, `/Library/Logs/OpenRMM`) with restrictive permissions.
   - Define capability reporting (`os`, `arch`, remote-desktop backend availability, clipboard/input support) in
     the agent hello/telemetry payload and persist on the device row.
2. **Native packaging**
   - Linux: `.deb` (Ubuntu 22.04/24.04+, Debian 12/13) and `.rpm` (Rocky/Alma/RHEL 9+) with systemd unit,
     postinstall/preuninstall, and uninstall cleanup.
   - macOS: universal `.pkg` installing the agent launchd plist plus `OpenRMMRemote.app` helper bundle; clear
     Screen Recording/Accessibility grant instructions.
   - Build/package matrix in CI and release workflow; keep Linux/macOS agent artifacts separate from Windows staging
     until promoted.
3. **Signed downloads and self-update**
   - Extend the existing Ed25519 manifest/signing flow to per-platform agent artifacts (`linux-amd64`,
     `linux-arm64`, `darwin-amd64`, `darwin-arm64`) and viewer/server platform entries.
   - Atomic update swap + rollback for systemd/launchd; service restart verification; startup delay/retry parity
     with Windows.
   - Enrollment tokens, device identity storage (non-DPAPI secure storage/file permissions on Linux/macOS), and
     one-line/first-boot enrollment UX.
4. **Server and console gating**
   - Platform-aware device pages and action availability (remote access, scripts/terminal per platform).
   - Server capability model so unsupported actions fail closed instead of dispatching Windows-only payloads.
   - Update `scripts/stage-govnc.mjs` to carry platform manifests and later macOS `serverApp` metadata if needed.

## Milestone 3 — Phase 1 pillars on Linux and macOS (OpenRMM repo)

Strict Phase 1 scope: enrollment/presence, remote desktop, CPU/disk/memory monitoring, and read-only OS patch
monitoring.

1. **Enrollment and presence:** agent identity, reconnect/backoff, heartbeat, OS/arch/hostname/IP inventory,
   service lifecycle events, enrollment UI parity.
2. **Monitoring:** CPU/disk/memory sampling and health thresholds on Linux (`/proc`, `/sys`) and macOS
   (`host_statistics`, `statfs`, `df`/IOKit), rollups/history/alerts through the existing telemetry pipeline.
3. **Read-only OS patch monitoring:**
   - Linux: `apt`/`dnf` installed/available update metadata without installing or changing policy.
   - macOS: `softwareupdate` / OS version/build reporting read-only.
   - Persist patch inventory and expose it in the console; no patch installation on non-Windows platforms.
4. **Tests:** unit tests for parsers/collectors plus container/VM smoke (systemd and launchd) without requiring
   Windows-only paths.

## Milestone 4 — Remote desktop integration for Linux and macOS (OpenRMM repo)

1. Agent downloads the platform `govnc-server` (macOS: `OpenRMMRemote.app` bundle/helper), verifies Ed25519 +
   SHA-256, launches it as the logged-in user/session, passes `GOVNC_RELAY_*`, `GOVNC_SESSION_ID`,
   `GOVNC_MAX_SECONDS`, `GOVNC_LOG`, `GOVNC_TLS_FINGERPRINT_FILE`, waits for fingerprint, and reports captured
   permission/backend errors to the portal.
2. Linux session launch: X11 `DISPLAY`/`XAUTHORITY` ownership, explicit Wayland refusal message in the portal, and
   package dependency checks (`xclip`/`xsel`, X11 libraries).
3. macOS launch: stable `OpenRMMRemote.app` path, TCC permission diagnostics, helper path resolution, and session
   cleanup on disconnect/expiry.
4. Portal capability gating and platform-specific viewer download links for Linux/macOS viewers; relay/session
   status parity with Windows.
5. Optional follow-on: Wayland PipeWire/portal capture backend and macOS multi-display selection.

## Milestone 5 - Signing, hardening, and rollout

Status: optional signing/notarization hooks are implemented in the release workflow (`scripts/sign-windows.ps1`,
`sign-darwin.sh`, `sign-linux.sh`); configured certificate secrets and signed-artifact validation are still
required before a signed release. Viewer parity work in progress: Linux XFixes cursor pseudo-encoding, native PNG
screenshots, Send keys shortcuts, full-screen auto-hide toolbar, fps/byte telemetry, and persisted preferences are
implemented; real-host non-US keyboard-layout validation remains.

1. **Signing/notarization:** Authenticode for Windows EXE/MSI, Apple Developer ID + notarization for `GoVNC.app`
   and `OpenRMMRemote.app`/pkg (coordinating TCC identity stability), and Linux package/repository signing.
2. **Viewer parity gaps:** native-resolution screenshot, Send keys shortcuts, full-screen auto-hide, fps/byte
   telemetry, persisted preferences, OS-layout-aware input mapping, and Linux/macOS cursor pseudo-encoding.
3. **Operational hardening:** session/relay diagnostics retention, permission troubleshooting docs, rollback path
   to legacy 1.3.8, and compatibility matrix (Ubuntu/Debian/RHEL-family/macOS current releases).
4. **Rollout:** promote GoVNC 2.0 across platforms after Milestones 2–4 acceptance, monitor, then deprecate legacy
   Windows 1.3.8 only after the compatibility window.

## Open decisions / risks

- **Wayland:** stay X11-first with explicit failure until a PipeWire/portal backend is scoped and tested.
- **macOS TCC identity:** unsigned/ad-hoc bundles and future signed bundles may be treated as different apps by
  TCC; decide whether to ship unsigned or wait for Developer ID before asking users to grant permissions.
- **macOS cursor/input parity:** helper injects US-layout keycodes with Unicode fallback; verify non-US keyboard
  layouts and decide whether on-screen cursor shape ownership remains frame-embedded or uses RFB cursor encoding.
- **Linux packages:** decide whether to ship the viewer + server in one `govnc` package (current) or split packages
  for agent-only endpoints.
- **Agent packaging scope:** determine whether systemd/launchd installation is handled by the same cross-platform
  agent binary or a thin platform launcher/package wrapper.
- **GoVNC Windows promotion:** decide whether to pin Go 2.0 Windows binaries before Linux/macOS agent launch is
  ready, or keep Windows 1.3.8 until the full Milestone 4 rollout.
