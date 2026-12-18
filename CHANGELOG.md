# Changelog

All notable changes to GoVNC are documented here.

## [1.3.5] - 2026-12-18

### Added

- **On-demand GoVNC server (`GoVNCServer.exe`, `server/`)**: headless RFB 3.8 server for active Windows interactive sessions, launched per remote session with no listening TCP port and an outbound WebSocket relay connection (`GOVNC_RELAY_URL` / `GOVNC_RELAY_AUTH`).
  - GDI virtual-screen capture on a dedicated MTA thread that follows the active input desktop (`Default` / `Winlogon`), with preflight capture and diagnostics before the relay connects.
  - ZRLE framebuffer encoding (64x64 TRLE tiles plus connection-wide DEFLATE stream with sync flush; Raw fallback), RFB Cursor (`-239`) shape updates, and event-driven dirty-tile updates.
  - UTF-8 clipboard negotiation via the `-31001` pseudo-encoding with ISO-8859-1 fallback, 1 MiB byte limit, clipboard contention retry, and clipboard sync paused on secure/locked desktops.
  - Dedicated input thread that attaches to the active input desktop and injects input with `SendInput`, including `KEYEVENTF_UNICODE` for plain/Unicode text, a lock-screen-safe mouse path, and Ctrl+Alt+Del forwarding to an optional SYSTEM/Session-0 SAS bridge event (`GOVNC_SAS_EVENT`, default `Global\OpenRMM-GoVNC-SAS`) or direct `SendSAS(FALSE)` fallback.
  - Session stats and diagnostics written to `GOVNC_LOG`; printable key values are never logged.
- **Viewer relay transport**: `--relay <ws|wss-url>` connects through a WebSocket binary stream (`src/WsStream.cs`) instead of TCP, with clear retryable/non-retryable relay errors and client logging to `%TEMP%\OpenRMM-GoVNC.log` (or `GOVNC_CLIENT_LOG`).
- **`govnc://` URL handler**: the viewer expands `govnc://connect?relay=...` URIs and registers the per-user handler in HKCU (convenience; no admin rights), with `--register-protocol` for explicit registration.
- **UTF-8 clipboard**: viewer advertises the `-31001` UTF-8 clipboard capability alongside the existing encodings and negotiates it with 1.3+ servers, falling back to ISO-8859-1 for classic servers.

### Changed

- `build.ps1` now builds both `dist\GoVNC.exe` and `dist\GoVNCServer.exe`.
- Protocol tests updated for the advertised `-31001` clipboard capability.
- Clipboard size checks count UTF-8 bytes when negotiated.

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
