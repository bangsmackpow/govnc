# Changelog

All notable changes to GoVNC are documented here.

## [Unreleased]

### Added

- Browser viewer transport for `govnc-server`: optional `GOVNC_BROWSER_KEY` (base64url 32-byte session key) and `GOVNC_CAPABILITIES_FILE` enable an AES-256-GCM application-layer protocol on the existing relay stream. The RFB 3.8 prelude advertises vendor-specific security type `129` alongside VeNCrypt (`19`), so native viewers keep the unchanged VeNCrypt/TLS path while browser viewers select `129`, send the browser preamble, and switch to encrypted frames. Supports Raw/ZRLE frame updates, cursor shapes, clipboard both ways, pointer/keysym input, ping/pong, full-frame refresh, and advertises `browser-v1` capabilities for the agent/portal. Added `internal/browserwire` framing tests and in-process RFB/browser protocol integration tests.
- Release workflow dry runs accept a version input and upload a flat `govnc-release-<version>` download bundle (manifest, `SHA256SUMS`, and all platform artifacts) without publishing a GitHub Release; `SHA256SUMS` now uses flat release asset filenames.
- Windows backend opts into per-monitor DPI awareness before screen metrics, GDI capture, and `SendInput` so scaled displays use physical-pixel capture/input coordinates; verified through the full OpenRMM Windows E2E remote-session path.
- Go 2.0 protocol core: `internal/zrle` (incremental DEFLATE + ZRLE tiles), `internal/relayws` (OpenRMM relay WebSocket stream), and `internal/rfb` (RFB client/server, VeNCrypt/TLS pinning, VNC auth, cursor/clipboard/input, Raw/CopyRect/RRE/Hextile/ZRLE).

### Fixed

- GoVNC 2.0 viewer input routing and keyboard handling: the canvas input region is now clipped below the toolbar so toolbar/menu clicks are no longer swallowed, key filters accept modifier combinations and Tab, the canvas keeps keyboard focus while connected, and key names are translated with correct Shift/case and OEM keysym mapping (including `=`/`+`). Enter now submits the toolbar and prompt editors.
- Windows server key injection now sends extended-key flags and scan codes, tracks held keys for matching releases, supports Unicode keysyms, and maps Ctrl/Alt/Super shortcuts through the active keyboard layout (matching the legacy C# server).
- GoVNC 2.0 viewer toolbar redesigned to match the legacy 1.3.8 single compact dark bar (Host/Port/Password, accent Connect, Disconnect, View: Fit, Full screen, Tools menu with dark dropdown/submenu), restored the 27 px status bar with `VIEW ONLY`/dimensions/telemetry, platform UI font (Segoe UI on Windows), About dialog, and toast notifications.
- Windows viewer and headless server release builds now use the GUI subsystem (`-H=windowsgui`) so launching GoVNC no longer leaves a console/command window open for the duration of the session; CI/release verify the PE subsystem, matching legacy 1.3.8's `winexe` behavior.
- Windows desktop capture now BitBlts into a top-down 32-bpp `CreateDIBSection` and flushes GDI before copying pixels instead of calling `GetDIBits` on a bitmap still selected into its DC. The previous path is unsupported and failed on some Windows builds with `capture unavailable: GetDIBits failed: The operation completed successfully.`
- RFB server now treats the incremental flag as authoritative on every `FramebufferUpdateRequest` and always sends the initial full frame even if an incremental request supersedes it while pseudo-updates (cursor/UTF-8 ack) are being delivered. Previously a pending full flag could cause a full-frame update storm and report stale pixels; added a regression test plus 500-run stress verification.
- Windows backend pins the goroutine to its OS thread around desktop selection/capture/input so `SetThreadDesktop` follows UAC/Winlogon desktops reliably, and serializes clipboard access between polling and remote writes.
- macOS helper posts pointer move/drag after button transitions (fixing stray drags and click positioning), fixes the US-layout `&` key mapping, and strips transient wheel bits consistently; Linux clipboard commands now time out after 3 seconds instead of blocking a session.
- `govnc-server` accepts `--session-env <file>` (restricted `GOVNC_*`/session keys) and `GOVNC_PID_FILE` so the macOS agent can launch `OpenRMMRemote.app` through LaunchServices (`open -W -n -a`) instead of inheriting the root agent LaunchDaemon's TCC identity; permission errors now direct grants to `/Applications/OpenRMMRemote.app` rather than OpenRMM Agent.
- In-process TLS integration tests covering client/server handshake, ZRLE framebuffer updates, cursor, incremental damage, input events, clipboard, and fingerprint mismatch handling.
- Gio viewer (`internal/viewer`, `cmd/govnc`) wired to the Go RFB client and relay transport, with protocol registration on Windows/Linux/macOS.
- Headless server command wired to the relay, TLS fingerprint file, clipboard polling, session lifetime, and platform backend; pure-Go Windows GDI/SendInput/clipboard backend and Linux X11 backend (`xgb` + XTEST) implemented. Linux remote support targets X11 only and rejects Wayland/no-DISPLAY.
- Gio viewer parity: interactive VNC password, VeNCrypt credentials and TLS trust prompts; automatic reconnect with transient-error classification and backoff; full-screen toggle; automatic clipboard synchronization with baseline/echo protection; remote cursor shape rendering; unit tests.
- Windows server parity: cursor shape capture (color and monochrome with hotspot), active/secure input desktop tracking with clipboard pause, and Ctrl+Alt+Del SAS event signaling with modifier release.
- Linux X11: tighter shifted-key handling, Xvfb integration test for capture/input/buttons/shift/clipboard, and native arm64 viewer/server packaging via `ubuntu-24.04-arm`.
- macOS native backend: bundled Swift ScreenCaptureKit/CGEvent/NSPasteboard helper over stdin/stdout with permission preflight, Go backend wiring, `OpenRMMRemote.app` universal bundle packaging, and macOS CI helper compilation.
- Legacy compatibility tests: Go RFB client against the legacy C# mock server across None/VNC/VeNCrypt modes, and opt-in legacy C# viewer against the Go server.
- Linux X11 Xvfb integration tests and release manifest entries for linux-arm64 and macOS `OpenRMMRemote.app` artifacts.
- `ROADMAP.md` with Milestone 1 manual exit checks and the Milestone 2–5 plan; expanded README coverage of Go 2.0 usage, server environment, platform support, security notes, and limitations.

### Verification

- Local Windows: `go vet ./...`, `go test ./...`, live Windows capture/cursor/clipboard smoke (`GOVNC_WINDOWS_DESKTOP_TEST=1`), legacy C# mock-server compatibility for None/VNC/VeNCrypt modes, and legacy C# viewer against the Go server over pinned TLS.
- Local WSL Ubuntu: `go vet ./...`, `go test ./...`, native Gio viewer/server builds, and the Xvfb integration test passed 20 consecutive runs.
- CI on `0775804`: Ubuntu, Windows, macOS (`macos-15`), native `ubuntu-24.04-arm`, and legacy Windows jobs passed; macOS compiled the universal Swift helper and verified universal Go binary builds.
- Release workflow dry run (`workflow_dispatch`, run `50909938091`): Windows EXE/MSI, Linux amd64/arm64 binaries and `.deb`/`.rpm`, macOS universal `GoVNC.app`/`OpenRMMRemote.app` zips/pkgs, and release manifest/checksums built successfully (no release published).
- Versioned release workflow dry run (`workflow_dispatch`, run `51106031207`, `version=2.0.0-dev`, `macos-15-intel` runner): flat `govnc-release-2.0.0-dev` bundle built with all five platform entries and verified through OpenRMM staging/`verify:release` (17 artifacts, 7 viewer downloads).

### Known limitations (Milestone 1)

- macOS ScreenCaptureKit/CGEvent/NSPasteboard runtime behavior and TCC permission grants still require manual validation on real hardware; macOS captures the main display only.
- Windows secure-desktop/UAC/lock-screen/SAS parity still requires agent-driven validation against the real OpenRMM agent.
- Linux remote desktop is X11-only; Wayland is refused with an error. Linux X11 sends cursor shapes via XFIXES (falling back to frame-embedded cursor); macOS captures the cursor embedded in the frame.
- Artifacts are unsigned (Authenticode/Developer ID/notarization pending). The Gio viewer parity items (screenshots, Send keys menu, full-screen auto-hide toolbar, fps/byte telemetry, persisted settings) are implemented; non-US keyboard layouts still need real-host validation.
- Unsigned GoVNC 2.0.0-dev is promoted in OpenRMM production; the legacy C# 1.3.8 pin remains the rollback snapshot until signed releases replace it and the manual macOS TCC / Windows UAC-lock-screen-SAS checks complete.

## [1.3.8] - 2026-12-21

OpenRMM remote-support extensions for the Windows C# implementation.

### Added

- WebSocket relay transport (`WsStream.cs`) and `govnc://` per-user URL/protocol registration, including
  fragment-encoded relay/ticket/fingerprint links for OpenRMM remote sessions.
- On-demand headless `GoVNCServer.exe` (RFB 3.8, GDI capture, ZRLE/Raw, input injection, clipboard sync,
  outbound WebSocket relay, VeNCrypt X509None TLS with ephemeral per-session certificate and fingerprint file).
- Server-side support in `build.ps1`, plus secure-desktop/SAS bridge integration for logon/lock-screen support.
- Cross-platform Go rewrite scaffold (`cmd/govnc`, `cmd/govnc-server`, `internal/relayuri`, `internal/session`)
  and GitHub Actions CI/release workflows for Windows, Linux and macOS artifacts.

### Changed

- Viewer 1.3.8 reuses ZRLE/frame buffers, avoids per-tile allocations and full-frame copies, fixes per-session
  output-buffer growth, and uses larger relay chunks with a reusable receive buffer.
- GoVNC 1.3.7 added stable self-install/registration and compatibility fixes for old protocol handlers.

## [1.1.0] - 2026-12-17

First public release.

### Added

- Single portable Windows executable (`dist/GoVNC.exe`, .NET Framework 4.8) with an `asInvoker` manifest:
  no installer, no admin rights, no UAC elevation.
- Classic RFB 3.3 / 3.7 / 3.8 client support for unauthenticated and VNC-password servers (TightVNC, TigerVNC,
  UltraVNC style).
- **ZRLE** framebuffer encoding (advertised first) with a self-contained incremental RFC 1951 DEFLATE decoder,
  alongside Hextile, CopyRect, RRE and Raw, plus DesktopSize and Cursor pseudo-encodings.
- **VeNCrypt 0.2 over TLS 1.2** (X509Vnc, X509Plain, X509None), certificate details prompt, SHA-256 fingerprint
  pinning (`--tls-fingerprint`), session trust cache, and one-time fallback to classic auth when no usable
  VeNCrypt subtype is offered.
- Bidirectional plain-text clipboard sync with echo-loop protection, send/receive toggles, and **Send clipboard
  now** (`--clipboard both|send|receive|off`).
- **Auto-reconnect** with 1/2/4/8/15/30 s backoff, transient-error classification, in-memory credential reuse,
  and Cancel support (`--reconnect` / `--no-reconnect`).
- **View only** mode that blocks keyboard, mouse and wheel input (`--view-only`).
- **Tools** menu consolidating screenshots, clipboard controls, view-only, auto-reconnect, the **Send keys**
  submenu, screenshots folder shortcut, and **About GoVNC**.
- Native-resolution PNG screenshots saved to `Pictures\GoVNC` (override with `GOVNC_SCREENSHOT_DIR`).
- Status-bar telemetry (resolution, last encoding, TLS, fps, KB/s) and dynamic window title.
- Monitor-aware borderless full screen (F11) with auto-hiding toolbar.
- About dialog, `--version`, and console-aware `--help`.
- MIT License and changelog.

### Security

- Credentials, trusted certificates and preferences exist in memory only for the current process; nothing is
  written to disk.
- Unsupported security types (anonymous TLS VeNCrypt subtypes, SASL, RealVNC RA2/account auth, Apple DH,
  UltraVNC MS Logon) fail with clear messages.
- The test suite's throwaway TLS certificate is generated locally by `tools\make-test-cert.ps1` and is
  git-ignored (`tests\TestCert.cs`); no private key is stored in the repository.

### Known limitations

- Tight, TRLE, Zlib and JPEG encodings are not implemented; servers fall back to ZRLE/Hextile/Raw.
- VeNCrypt anonymous-TLS subtypes (257-259) and SASL are not supported; TLS 1.2 only, no client certificates.
- Clipboard sync is plain text, ISO-8859-1 on the wire, outgoing limit 1 MiB.
- Saved connections/profiles and remembered preferences are not implemented yet.

[1.1.0]: https://github.com/bangsmackpow/govnc/releases/tag/v1.1.0
