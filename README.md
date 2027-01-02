# GoVNC

A small, portable VNC viewer and on-demand server.

**Current status (2026-12-21):**

- **Shipping for OpenRMM Windows:** the legacy C# / .NET Framework 4.8 implementation (**1.3.8**) remains the
  source of the production `GoVNC.exe` viewer and `GoVNCServer.exe` headless server.
- **Go 2.0 cross-platform rewrite:** Milestone 1 is implemented in this repository
  (`cmd/govnc`, `cmd/govnc-server`, Windows/Linux/macOS targets). CI passes on Ubuntu, Windows, macOS and
  Linux arm64, and a Release workflow dry run built and packaged every artifact successfully.
- **Promotion gate:** keep OpenRMM production on legacy 1.3.8 until the macOS Screen Recording/Accessibility
  flow and Windows agent UAC/Winlogon/SAS behavior are verified manually. See
  [Go cross-platform rewrite](#go-cross-platform-rewrite), [validation status](#ci-release-artifacts-and-validation-status),
  and [ROADMAP.md](ROADMAP.md).

It connects to classic VNC servers such as **TightVNC, TigerVNC and UltraVNC**, with **ZRLE** compression and
**VeNCrypt/TLS** encryption when the server offers them.

**Repository:** https://github.com/bangsmackpow/govnc

- **Legacy Windows source build:** `powershell -NoProfile -ExecutionPolicy Bypass -File build.ps1` produces
  `dist\GoVNC.exe` and `dist\GoVNCServer.exe` (version **1.3.8**, .NET Framework 4.x `csc.exe`).
- **Runtime (legacy C#):** .NET Framework 4.8, which is built into Windows 10 (1903+) and Windows 11.
- **Elevation (legacy C#):** `asInvoker` manifest for the viewer; the server is launched on demand by the
  OpenRMM agent in the active user session.
- **No external dependencies:** no DLLs, config files, or installer required for the portable viewer. (The legacy
  viewer registers its per-user `govnc://` handler on first run.)

![GoVNC connected over VeNCrypt/TLS with ZRLE](artifacts/ui-11-vencrypt.png)

## OpenRMM client/server extensions (legacy 1.3.8)

The legacy C# source in `src/` and `server/` adds the OpenRMM remote-support pieces on top of the 1.1 viewer:

- `src/WsStream.cs` adds a WebSocket binary-stream transport; `GoVNC.exe --relay <wss-url>` connects to an
  OpenRMM `RemoteSession` relay instead of a TCP host.
- Running `GoVNC.exe` normally copies it to `%LOCALAPPDATA%\OpenRMM\GoVNC.exe` and registers a per-user
  `govnc://` URL handler (HKCU, no admin required) pointing at that stable path. `GoVNC.exe --register-protocol`
  does the same without opening the UI. Supported URI (relay/ticket/fingerprint live in the fragment so they are
  never sent in an HTTP request; legacy query links are also parsed):
  `govnc://connect#relay=<urlencoded wss relay URL with #ticket=...&fingerprint=...>`.
- GoVNC 1.3.7 added stable self-install/registration and compatibility fixes for old handlers.
- GoVNC 1.3.8 reuses ZRLE/frame buffers, avoids per-tile allocations and full-frame copies, fixes per-session
  output-buffer growth, and uses larger relay chunks with a reusable receive buffer.
- `server/GoVncServer.cs` is the on-demand headless RFB 3.8 server (`GoVNCServer.exe`): GDI virtual-screen
  capture, ZRLE/Raw updates, mouse/keyboard injection, clipboard sync, outbound relay WebSocket only, and
  **VeNCrypt 0.2 X509None (TLS 1.2)** with an ephemeral self-signed certificate per session. The certificate
  SHA-256 fingerprint is written for the agent (`GOVNC_TLS_FINGERPRINT_FILE`) and logged as
  `tls-fingerprint=<hex>`; the viewer pins it from `--tls-fingerprint` or the relay URL fragment. It has no
  listening socket and is expected to be launched only by the OpenRMM agent for an approved session. It requires
  an active logged-in interactive Windows desktop session.

## Go cross-platform rewrite

The 2.0 rewrite replaces the Windows-only C# viewer/server with cross-platform Go binaries using a **Gio**
viewer and platform capture/input backends (pure Go on Windows and Linux/X11, minimal native Swift/Objective-C
helper for macOS capture/input, future PipeWire support for Wayland).

### Implemented components

- `go.mod` / `cmd/govnc` / `cmd/govnc-server`
- `internal/viewer` — Gio viewer:
  - host/port/username/password connect bar, relay auto-connect, `govnc://` links and TLS fingerprint pinning
  - framebuffer rendering with Fit / 1:1 scaling and pointer/keyboard injection (both mouse buttons, middle button, wheel)
  - interactive prompts for VNC passwords, VeNCrypt Plain credentials and untrusted TLS certificates (shows subject, issuer, validity and SHA-256 fingerprint; trust is remembered for the session)
  - automatic reconnect with 1/2/4/8/15/30 second backoff on transient failures only (authentication, protocol and certificate errors are not retried), in-memory credential/certificate reuse, and reconnect cancellation via Disconnect
  - full screen toggle via F11 or the toolbar button
  - automatic local/remote clipboard sync (`both`/`send`/`receive`/`off`) with 500 ms polling, newline normalization, 1 MiB limit, baseline snapshot on connect, echo-loop protection and explicit **Send clipboard** action
  - remote cursor shape rendering with hotspot and fit scaling; stale frame/cursor state is cleared on reconnect
  - unit tests for pointer mapping, reconnect classification/backoff, clipboard normalization/modes, fingerprint formatting, key mapping and prompt cancellation
- `internal/protocol` — per-user `govnc://` handler installation on Windows (HKCU + stable copy), Linux (`.desktop`/xdg-mime), and macOS (app bundle + LaunchServices)
- `internal/endpoint`, `internal/relayuri`, `internal/session` — address parsing, URI/fragment parsing, and the agent environment contract
- `internal/platform` — desktop capture/input/clipboard:
  - **Windows (pure Go)**: DPI-aware GDI desktop capture, `SendInput` keyboard/pointer/wheel injection, Unicode clipboard, cursor shape capture (color and monochrome cursors with hotspot), active input desktop tracking (`Default`/`Winlogon`/UAC with clipboard sync paused on secure desktops), and Ctrl+Alt+Del handling through `GOVNC_SAS_EVENT` with a `SendSAS(FALSE)` fallback. Verified locally with live capture (1536x960) and clipboard round-trip (`GOVNC_WINDOWS_DESKTOP_TEST=1`).
  - **Linux X11 (`xgb` + XTEST)**: display capture, keyboard/pointer/button/wheel injection with tighter shifted-key handling, clipboard via `xclip` or `xsel`, explicit refusal of Wayland/no-`DISPLAY` sessions. An Xvfb integration test (`internal/platform/backend_linux_test.go`) starts a temporary Xvfb display and verifies capture dimensions, pointer movement, button press/release, key press/release, synthetic Shift for uppercase keys and clipboard round-trip.
  - **macOS (Swift helper)**: `native/darwin/main.swift` is a bundled helper using ScreenCaptureKit (`SCScreenshotManager`, macOS 14+), CGEvent input injection (US layout key map plus Unicode fallback, mouse buttons/drag/wheel), and NSPasteboard clipboard. `internal/platform/backend_darwin.go` launches `govnc-helper` from the stable `OpenRMMRemote.app` bundle over stdin/stdout (no listening port) and reports Screen Recording / Accessibility permission problems with actionable instructions.
- `internal/zrle` — incremental raw DEFLATE/zlib stream decoder, ZRLE tile encoder/decoder, and cross-rectangle sync-flushed encoding
- `internal/relayws` — bounded-chunk WebSocket binary stream with ticket auth header and retry error classification
- `internal/rfb` — RFB 3.3/3.7/3.8 handshake, None/VNC Authentication/VeNCrypt X509None/X509Vnc/X509Plain over TLS with SHA-256 pinning, Raw/CopyRect/RRE/Hextile/ZRLE decoding, cursor/clipboard/input messages, and the RFB 3.8 + VeNCrypt headless server. Tests cover client/server over TLS (ZRLE, cursor, input, clipboard, damage updates, fingerprint mismatch), plus legacy C# compatibility:
  - `internal/rfb/legacy_compat_test.go` runs the Go RFB client against the legacy C# `GoVncMockServer.exe` for None, VNC auth, VeNCrypt X509Vnc/X509Plain/X509None and certificate rejection when the legacy test binary is present
  - setting `GOVNC_LEGACY_VIEWER` runs the legacy C# `GoVNC.exe` viewer against the Go server over TLS with pinned fingerprint

### Go 2.0 viewer usage

```bash
# Build/run the viewer directly
go run ./cmd/govnc 192.168.1.50:5900
go run ./cmd/govnc 192.168.1.50 --tls-fingerprint <sha256-hex> -p <password>
go run ./cmd/govnc --relay 'wss://relay.example/remote/connect#ticket=...&fingerprint=...'

# Register govnc:// for the current user (Windows HKCU, Linux .desktop/xdg-mime, macOS LaunchServices)
go run ./cmd/govnc --register-protocol
```

Go viewer options (positional address forms are the same as in [Address forms](#address-forms)):

| Option | Description |
|---|---|
| `-p`, `--password <pw>` | VNC or VeNCrypt Plain password (or `GOVNC_PASSWORD`). |
| `-u`, `--username <user>` | VeNCrypt Plain username (or `GOVNC_USERNAME`). |
| `--tls-fingerprint <sha256>` | Pin the server's TLS certificate SHA-256 fingerprint. |
| `--relay <ws|wss-url>` | Connect through the OpenRMM WebSocket relay; ticket/fingerprint may be in the URL fragment. |
| `--ticket <token>` | Relay ticket when not embedded in the relay URL. |
| `-f`, `--fullscreen` | Start in full screen. |
| `-e`, `--exclusive` | Request exclusive desktop access (default is shared). |
| `--view-only` | Disable local keyboard, mouse and wheel input. |
| `--clipboard <mode>` | Clipboard sync direction: `both` (default), `send`, `receive`, or `off`. |
| `--no-reconnect` | Disable automatic reconnect (enabled by default). |
| `--no-password-prompt` | Fail instead of showing password, credentials or certificate-trust prompts. |
| `--register-protocol` | Register the `govnc://` URL handler without opening the UI. |
| `--version` / `--help` | Print version or usage text. |

### Go 2.0 server usage

`govnc-server` is the headless on-demand server launched by the OpenRMM agent. It opens no listening port,
connects outbound to the relay, writes its per-session TLS fingerprint, and exits on viewer disconnect, SIGINT/
SIGTERM, or the session lifetime limit.

| Environment variable | Purpose |
|---|---|
| `GOVNC_RELAY_URL` | Relay WebSocket URL (`wss://...`); may include `#fingerprint=...`. Required. |
| `GOVNC_RELAY_AUTH` | Relay ticket sent in the Bearer authorization header. Required. |
| `GOVNC_SESSION_ID` | OpenRMM remote-session identifier. Required. |
| `GOVNC_MAX_SECONDS` | Session lifetime limit (default `1800`, valid `1`–`3600`). |
| `GOVNC_LOG` | Session log path (default `<temp>/OpenRMM-goVNC.log`). |
| `GOVNC_TLS_FINGERPRINT_FILE` | Path to atomically write the ephemeral TLS certificate SHA-256 fingerprint. |
| `GOVNC_SAS_EVENT` | Windows named event signaled for Ctrl+Alt+Del (default `Global\OpenRMM-GoVNC-SAS`). |
| `GOVNC_BROWSER_KEY` | Optional base64url-encoded 32-byte session key that enables the encrypted browser-viewer transport on the same relay stream. |
| `GOVNC_CAPABILITIES_FILE` | Optional path where the server atomically writes `{"capabilities":["browser-v1"]}` when browser mode is enabled, so the agent/portal can advertise it. |
| `GOVNC_DARWIN_HELPER` | macOS optional override path to `govnc-helper` (normally found in `OpenRMMRemote.app`). |

The server runs a capture preflight before connecting to the relay, so unsupported desktops (Linux Wayland,
missing X11 `DISPLAY`, or missing macOS Screen Recording/Accessibility permissions) fail with a concrete
`fatal:` reason for agent diagnostics.

### Browser viewer transport (browser mode)

When `GOVNC_BROWSER_KEY` is set, `govnc-server` accepts **both** viewer types on the same relay connection. The
standard RFB 3.8 banner and version greeting run first; the server then advertises two security types:
VeNCrypt (`19`) and the vendor-specific encrypted browser transport (`129`).

- **Native GoVNC viewer:** selects VeNCrypt (`19`) exactly as before and continues through the existing RFB 3.8 +
  VeNCrypt/TLS path. Native clients are unaffected.
- **Browser viewer:** selects security type `129`, sends the plaintext preamble `GOVNC-BROWSER 1\n`, and switches to
  length-prefixed AES-256-GCM frames keyed by the 32-byte session key (never sent to the relay). Nonces use a
  direction lane (`SERV`/`CLNT`) plus a per-direction counter, so replaying or reordering frames fails
  authentication. Because selection happens in the RFB negotiation, either viewer type can attach at any time.

Decrypted browser messages are compact binary frames:

| Direction | Type byte | Message |
|---|---|---|
| Server → browser | `0x01` | JSON hello: protocol version, framebuffer size, desktop name, capabilities (`zrle`, `raw`, `cursor`, `clipboard`, `ping`, `requestFull`, `pointer`, `key`, `multiMonitor`). |
| Server → browser | `0x10` | Frame update: rectangle count, then `x,y,w,h,encoding` rectangles with Raw RGBA or connection-wide ZRLE stream bytes. |
| Server → browser | `0x11` | Cursor shape: width/height/hotspot plus RGBA pixels (0×0 hides the cursor). |
| Server → browser | `0x12` / `0x13` / `0x15` | Clipboard UTF-8 text, end reason, pong payload. |
| Browser → server | `0x02` | JSON client hello with protocol version and accepted encodings (`["zrle","raw"]`). |
| Browser → server | `0x21` / `0x22` | Pointer (`mask,x,y`; wheel via transient mask bits 8/16) and keysym (`keysym,down`; Ctrl+Alt+Del uses `Ctrl_L`, `Alt_L`, `Delete` keysyms). |
| Browser → server | `0x23` / `0x24` / `0x25` | Clipboard UTF-8 text, full-frame refresh request, ping. |

Frame wire format: `u32be sealedLength | 12-byte nonce | ciphertext+tag`. The server sends the initial full frame
and cursor immediately after the client hello, then only changed 64 px tiles, cursor changes, and clipboard updates.
Input, cursor, clipboard, SAS, and desktop-switch behavior are identical to the native viewer because both paths
share the same platform backend and `ServerOptions` callbacks.

### Platform support matrix (Go 2.0)

| Platform | Viewer | Server | Notes |
|---|---|---|---|
| Windows 10/11 x64 | Yes (Gio) | Yes (pure Go) | GDI capture, `SendInput`, Unicode clipboard, color/monochrome cursor capture, active/secure desktop tracking, SAS event bridge. Requires an interactive desktop. |
| Linux X11 amd64 + arm64 | Yes (Gio, native package) | Yes (`xgb` + XTEST) | Capture/input/clipboard via `xclip` or `xsel`; Wayland and missing `DISPLAY` are refused with a clear error. |
| macOS 14+ universal | Yes (`GoVNC.app`, Intel + Apple Silicon) | Yes (`OpenRMMRemote.app` + Swift helper) | ScreenCaptureKit capture, CGEvent input, NSPasteboard clipboard; requires manual Screen Recording and Accessibility grants; captures the main display. |
| Relay / OpenRMM integration | Relay client implemented and tested in protocol harnesses | Agent 0.18.0 launches Linux X11 / macOS services; production remains pinned to 1.3.8 until promotion | Linux/macOS launch wiring is implemented in OpenRMM; signed release promotion and real-host validation remain. |

### Go 2.0 security notes

- Every session server generates a fresh RSA-2048 self-signed certificate, requires RFB 3.8 + VeNCrypt 0.2 with
  TLS 1.2+, and writes its SHA-256 fingerprint to `GOVNC_TLS_FINGERPRINT_FILE` and the session log. Viewers pin
  that fingerprint (`--tls-fingerprint` or relay URL fragment) or show an explicit trust prompt.
- Classic VNC Authentication (DES) and unencrypted classic RFB remain supported for compatibility; use VeNCrypt
  or a tunnel for untrusted networks. Certificate trust and prompted credentials live only in memory for the
  current viewer process.
- The macOS helper runs as a child process over stdin/stdout, opens no listening port, and injects input only
  through CGEvent/NSPasteboard. Linux and Windows servers likewise connect outbound to the relay only.
- Windows clipboard sync is paused on non-`Default` desktops; Linux and macOS clipboard sync is plain text only.
- Browser mode layers AES-256-GCM between the browser and `govnc-server` with a per-session key distributed
  through the authenticated OpenRMM control channel; the relay only forwards opaque frames. The browser transport
  does not rely on VeNCrypt/TLS inside the WebSocket stream.
- Release artifacts are not code-signed yet (see Known limitations), so verify `SHA256SUMS` and the signed
  OpenRMM manifest before deployment.

### Known limitations (Go 2.0)

- Artifacts are unsigned: Authenticode (Windows) and Developer ID/notarization (macOS) are not wired yet.
- macOS runtime capture/input/clipboard and TCC permission behavior have not been exercised on real hardware or a
  macOS VM yet; CI only compiles and packages the helper/bundles. Changing bundle signing/identity may require
  re-granting TCC permissions.
- Windows UAC/lock-screen/SAS behavior and secure-desktop clipboard pause are implemented but still need an
  end-to-end check through the real OpenRMM agent.
- Linux server support is X11-only. PipeWire/Wayland capture and portal integration are future work.
- Cursor-shape pseudo-encoding is implemented by the Windows and Linux X11 (XFixes) server backends; macOS keeps
  the cursor embedded in captured frames. X11 without the XFIXES extension also falls back to frame-embedded
  cursor pixels.
- The Go viewer now supports native-resolution PNG screenshot saving (`Screenshot`), a `Send keys` menu
  (Ctrl+Alt+Del, Alt+Tab, Ctrl+Esc, Alt+F4, Ctrl+Shift+Esc, Super), an auto-hiding full-screen toolbar
  (`Auto-hide` toggle), fps/in-out throughput telemetry in the status bar, and persisted settings
  (fit/view-only/clipboard/full-screen/auto-hide in `preferences.json` or `GOVNC_PREFS_FILE`). Screenshots default
  to `~/Pictures/GoVNC` (override with `GOVNC_SCREENSHOT_DIR`). Non-US keyboard layouts are handled via Gio key names
  mapped to keysyms plus server-side Unicode/keymap fallback; real-host non-US layout validation is still pending.
- Session diagnostics log the server PID, session config, TLS fingerprint, relay connection, and final bytes
  in/out; OpenRMM retains the latest 30 per-session logs under `<state-dir>/remote/logs`.
- Browser transport currently exposes a single captured display (`multiMonitor: false`); capture-selection and
  unattended/consent policy remain future work.
- Multi-monitor capture selection, endpoint consent, audio and file transfer are out of scope for Milestone 1.
- OpenRMM production remains on GoVNC 1.3.8 until the promotion gate above is cleared.

### Build and test

```bash
go test ./...
go vet ./...
go build ./cmd/govnc ./cmd/govnc-server
# Windows release binaries must use the GUI subsystem so no console window appears:
GOOS=windows GOARCH=amd64 go build -ldflags="-H=windowsgui" -o GoVNC.exe ./cmd/govnc
GOOS=windows GOARCH=amd64 go build -ldflags="-H=windowsgui" -o GoVNCServer.exe ./cmd/govnc-server
```

For local macOS validation against OpenRMM without certificates, run on a Mac:

```bash
scripts/build-local-macos-release.sh 2.0.0-dev
```

This builds an ad-hoc signed macOS release directory (universal viewer/server/helper, `GoVNC.app`,
`OpenRMMRemote.app`, zips/packages, Windows compatibility binaries, and `govnc-release-manifest.json`) for
staging with `pnpm stage:govnc` using `GOVNC_RELEASE_DIR`/`GOVNC_RELEASE_VERSION`. It is for local testing only.

Linux viewer builds require cgo and Gio headers:

```bash
sudo apt-get install pkg-config gcc libvulkan-dev libwayland-dev libx11-dev libx11-xcb-dev \
  libxkbcommon-dev libxkbcommon-x11-dev libxcursor-dev libxfixes-dev libegl1-mesa-dev libgles2-mesa-dev \
  xvfb xclip
CGO_ENABLED=1 go build ./cmd/govnc
CGO_ENABLED=0 go build ./cmd/govnc-server
```

The Linux X11 integration test starts `Xvfb` itself when it is installed and skips otherwise.

For OpenRMM browser-viewer end-to-end tests on headless or locked hosts, `cmd/govnc-e2e-server` is a
test-only stand-in that uses the same `rfb.Serve` browser transport and relay client with a synthetic
framebuffer and JSONL pointer/key/clipboard event log. It is not included in release artifacts:

```bash
go build -o govnc-e2e-server ./cmd/govnc-e2e-server
```

### macOS permissions and bundle

Remote desktop capture/input requires a one-time manual grant on the Mac:

1. Install `OpenRMMRemote.app` from the universal package or zip into `/Applications` (or `~/Applications`).
2. Open **System Settings → Privacy & Security → Screen Recording** and enable **OpenRMM Remote**.
3. Open **System Settings → Privacy & Security → Accessibility** and enable **OpenRMM Remote**.
4. Restart the remote session. Until both grants exist, `govnc-server` exits with an error naming the missing permission.

`OpenRMMRemote.app` bundles the universal `govnc-server` and `govnc-helper` binaries; the helper is also looked up
via `GOVNC_DARWIN_HELPER` or next to `govnc-server`. The helper captures the main display (macOS 14 or later) and
does not expose a network listener.

### Troubleshooting

- **Linux server exits with Wayland error:** GoVNC 2.0 Linux capture is X11/Xorg only. Sign in with an X11 session
  (or an Xorg session on a supported desktop) and retry; Wayland/PipeWire capture is future work.
- **Linux clipboard error:** install `xclip` or `xsel` on the endpoint. The agent checks for one of them before
  launching a session and reports an actionable error if both are missing.
- **No active X11 session / missing DISPLAY:** ensure a user is logged into a local graphical session (not just a
  TTY or SSH session) and that the agent can find its `DISPLAY`/`XAUTHORITY` through logind, `/proc`, or the X11
  socket fallback.
- **macOS permission errors:** grant both Screen Recording and Accessibility to `OpenRMMRemote.app` in System
  Settings > Privacy & Security, then start a new session. Replacing or re-signing the app bundle may require
  re-granting permissions. The server log records the specific missing permission.
- **Viewer screenshot location:** screenshots go to `~/Pictures/GoVNC` unless `GOVNC_SCREENSHOT_DIR` is set.
  Preferences are stored in the user config directory (`govnc/preferences.json`) unless `GOVNC_PREFS_FILE` is set.
- **Where logs go:** `GOVNC_LOG` selects the server log path; OpenRMM archives the latest 30 session logs under
  `<agent-state-dir>/remote/logs`. On Windows the viewer logs to `%TEMP%\OpenRMM-GoVNC.log`.

### CI, release artifacts, and validation status

GitHub Actions (`.github/workflows/ci.yml`) runs Go vet/test/build on Ubuntu, Windows (`windows-latest`) and
macOS (`macos-15-intel`, which avoids the constrained ARM64 runner queue and cross-builds universal binaries), a native
`ubuntu-24.04-arm` job for arm64 viewer/server, the legacy C# non-UI suite, and on macOS compiles the universal
Swift helper and verifies universal `lipo` builds of both Go binaries. Tagged releases
(`.github/workflows/release.yml`) publish:

- Windows: `GoVNC.exe`, `GoVNCServer.exe`, `GoVNC-<version>-x64.msi`
- Linux amd64/arm64: native Gio viewer binary, headless server binary, `.deb` and `.rpm`
- macOS universal: `GoVNC-<version>-universal.zip`/`.pkg`, `OpenRMMRemote-<version>-universal.zip`/`.pkg`
  (server + helper bundle), and universal binaries
- `govnc-release-manifest.json` and `SHA256SUMS`

The release workflow supports optional signing when repository secrets are configured; without secrets it still
builds the same unsigned artifacts. A manual `workflow_dispatch` run accepts an optional `version` input
(default `2.0.0-dev`), does not publish a GitHub Release, and uploads a flat `govnc-release-<version>` artifact
containing `govnc-release-manifest.json`, `SHA256SUMS`, and every Windows/Linux/macOS artifact ready for OpenRMM
staging. `SHA256SUMS` uses the same flat artifact filenames as the published GitHub Release assets.

- **Windows Authenticode:** `WINDOWS_CERTIFICATE_BASE64` (PFX base64) and `WINDOWS_CERTIFICATE_PASSWORD`; signs and
  verifies `GoVNC.exe`, `GoVNCServer.exe`, and the MSI with `scripts/sign-windows.ps1`.
- **macOS Developer ID/notarization:** `APPLE_DEVELOPER_ID_P12_BASE64` and `APPLE_DEVELOPER_ID_P12_PASSWORD`
  (optionally `APPLE_DEVELOPER_ID_APPLICATION_IDENTITY` / `APPLE_DEVELOPER_ID_INSTALLER_IDENTITY`), plus
  `APPLE_TEAM_ID`, `APPLE_NOTARY_APPLE_ID`, and `APPLE_NOTARY_PASSWORD` for notarization/stapling via
  `scripts/sign-darwin.sh`. The script signs universal binaries and both `.app` bundles, rebuilds signed/notarized
  zips and packages, and staples them before upload.
- **Linux GPG:** `LINUX_GPG_PRIVATE_KEY_BASE64` (optional `LINUX_GPG_KEY_ID`, `LINUX_GPG_PASSPHRASE`);
  `scripts/sign-linux.sh` creates and verifies detached `.asc` signatures for binaries and packages.

The release manifest and `SHA256SUMS` are generated after these steps, so they cover signed/stapled artifacts.
macOS TCC grants should be validated against the final signed bundle identity before broad rollout.

**Verification evidence (2026-12-22):**

- Local Windows: `go test ./...`, `go vet ./...`, live Windows desktop smoke
  (`GOVNC_WINDOWS_DESKTOP_TEST=1`: capture 1536x960, clipboard round-trip), Go-client compatibility tests against
  the legacy C# `GoVncMockServer.exe` for None/VNC/VeNCrypt X509Vnc/X509Plain/X509None and certificate rejection,
  and legacy C# `GoVNC.exe` connecting to the Go server via pinned TLS. OpenRMM `pnpm e2e` passed against a local
  GoVNC `2.0.0-dev` server through the agent and `RemoteSession` relay: ZRLE frame decode, cursor pseudo-encoding,
  UTF-8 clipboard both ways, and pointer injection (which found and fixed missing DPI awareness for scaled displays).
- Local WSL Ubuntu: `go vet ./...`, `go test ./...`, native Linux viewer and server builds, and the Xvfb
  integration test repeated 20 times without failure.
- CI run on `0775804`: Ubuntu, Windows, macOS, Linux arm64 and legacy Windows all passed, including the macOS
  helper/universal build step. Subsequent CI runs moved macOS to `macos-15-intel` to avoid the constrained ARM64
  runner queue while still cross-building universal binaries.
- Release workflow dry run (`workflow_dispatch`, run `50909938091` on `main`) and versioned dry run
  (`workflow_dispatch`, run `51106031207` on `fce2be0`, `version=2.0.0-dev`): Windows EXE/MSI, Linux amd64 and
  arm64 binaries/packages, macOS universal viewer and `OpenRMMRemote.app` zips/pkgs, release manifest/checksums,
  and the flat `govnc-release-2.0.0-dev` download bundle all built successfully. No tag or GitHub Release was
  published; OpenRMM staged and verified all five platform entries and 7 viewer downloads from that bundle.

**Verification limitations:** the Swift helper is compiled and packaged in macOS CI but ScreenCaptureKit/CGEvent/
NSPasteboard and the TCC permission flow still require a manual check on a real Mac or macOS VM; UAC/lock-screen/
SAS behavior of the Go Windows server should be checked against the existing Windows agent before promoting GoVNC
2.0. Linux remote desktop is X11-only (Wayland returns a clear error) and macOS captures the main display.

See [ROADMAP.md](ROADMAP.md) for the remaining manual exit checks and the follow-on Milestone 2–5 plan.

## Legacy Windows 1.3.8 quick start

1. Copy `dist\GoVNC.exe` to the machine and run it.
2. Enter the VNC server's **host / IP** and **port** (default `5900`).
3. Optionally enter the VNC password. If you leave it empty, GoVNC prompts only when the server asks for one.
4. Click **Connect** (or press Enter).

Or launch straight from a command line / shortcut:

```powershell
# Connect to host on the default port 5900 (password prompt appears if required)
.\GoVNC.exe 192.168.1.50

# Connect to an explicit port or VNC display
.\GoVNC.exe 192.168.1.50:5901
.\GoVNC.exe 192.168.1.50:1          # display :1 == port 5901

# Unattended start using an environment variable (keeps the password out of process arguments)
$env:GOVNC_PASSWORD = 'my-vnc-password'
.\GoVNC.exe 192.168.1.50:5901 --no-password-prompt

# Full screen and exclusive (disconnect other viewers)
.\GoVNC.exe 192.168.1.50 -p my-vnc-password -f -e

# VeNCrypt/TLS server with a self-signed certificate, pinned by its SHA-256 fingerprint
.\GoVNC.exe 192.168.1.50 --tls-fingerprint <sha256-hex> -p my-vnc-password

# VeNCrypt X509Plain (username/password inside TLS); omit -u/-p to be prompted
.\GoVNC.exe 192.168.1.50 -u alice -p my-password --tls-fingerprint <sha256-hex>

# Watch-only session with clipboard sync disabled, and no automatic reconnect
.\GoVNC.exe 192.168.1.50 --view-only --clipboard off --no-reconnect

# Print the version / full usage text
.\GoVNC.exe --version
.\GoVNC.exe --help
```

When a server offers VeNCrypt, GoVNC uses TLS automatically. A system-trusted certificate with a matching hostname
is accepted silently; a self-signed or mismatched certificate shows its details and SHA-256 fingerprint and asks
before trusting it (remembered for this GoVNC session only). X509Vnc reuses the normal VNC password prompt/box,
X509None needs no further login, and X509Plain prompts for a username and password or uses `-u`/`-p` when both
were supplied.

### Address forms

| Input | Meaning |
|---|---|
| `host` | port `5900` |
| `host:5901` | explicit port (numbers 100-65535 are treated as ports) |
| `host:1` | VNC display `:1`, i.e. port `5901` (numbers 0-99 are display numbers) |
| `host::5901` | explicit port (standard VNC notation) |
| `[fe80::1]:5900` | IPv6 address |
| `vnc://host:5900/` | scheme and trailing slash are ignored |

The host box also accepts `host:port`; the **Port** box is used when no port is embedded in the host text.

### Legacy Windows options

The Go 2.0 viewer accepts the same `host[:port]`, display, IPv6 and `vnc://` address forms as the legacy viewer.

| Option | Description |
|---|---|
| `-p`, `--password <pw>` | VNC password, or the password for VeNCrypt Plain. Also settable via `GOVNC_PASSWORD` (CLI option wins). |
| `-u`, `--username <user>` | Username for VeNCrypt TLS Plain servers. Also settable via `GOVNC_USERNAME`. |
| `--tls-fingerprint <sha256>` | Pin the server's TLS certificate: trust only this SHA-256 fingerprint (colons/spaces optional). Implies TLS is required, so no silent fallback to classic auth. |
| `-e`, `--exclusive` | Ask the server to disconnect other viewers. Default is shared. |
| `-f`, `--fullscreen` | Start in full screen on the monitor that contains the window. |
| `--view-only` | Start with local keyboard, mouse and wheel input disabled. |
| `--clipboard <mode>` | Clipboard sync direction: `both` (default), `send`, `receive`, or `off`. |
| `--reconnect` / `--no-reconnect` | Enable (default) or disable automatic reconnect after unexpected connection drops. |
| `--no-password-prompt` | Never open password, VeNCrypt-credentials, or TLS-trust dialogs; fail with a clear error instead. Useful for scripts (combine with `--tls-fingerprint` and credentials). |
| `--version` | Print `GoVNC 1.1.0.0` to a redirected/attached console, or show it in a small dialog when launched from Explorer. |
| `-h`, `--help` | Show usage (printed to the parent console when available, otherwise a dialog). |

## Legacy Windows 1.3.8 feature reference

**Protocol and authentication**

- RFB 3.3, 3.7 and 3.8 handshakes (unknown 3.x versions fall back to 3.3, per RFC 6143).
- Security type **None (1)** and **VNC Authentication (2)** (DES challenge/response with VNC bit-reversed key,
  including empty passwords and password retry).
- **VeNCrypt 0.2 (security type 19) over TLS 1.2** (Schannel via `SslStream`), with subtypes:
  - **X509Vnc (261)**: TLS + classic VNC password (works with the existing password box/prompt).
  - **X509Plain (262)**: TLS + username/password (credentials dialog, `--username`/`--password`, or
    `GOVNC_USERNAME`/`GOVNC_PASSWORD`; sent UTF-8 inside TLS).
  - **X509None (260)**: TLS only, no inner login.
- TLS certificate handling:
  - System-trusted certificate with matching hostname: accepted silently (`SslPolicyErrors.None`).
  - Otherwise an explicit SHA-256 pin (`--tls-fingerprint`) is required or, interactively, a trust dialog shows
    Subject, Issuer, validity, policy problem and SHA-256 fingerprint; Cancel is the default and Enter does not
    accept. Trusted fingerprints are cached in memory for the GoVNC session (retries/reconnects do not re-prompt).
  - A pinned fingerprint mismatch fails, naming both fingerprints. Rejecting a certificate does not downgrade.
- VeNCrypt is preferred whenever offered. Username supplied -> X509Plain first, otherwise X509Vnc first, then
  X509Plain, then X509None. If the server offers no usable subtype but also offers classic None/VncAuth (and no
  `--tls-fingerprint` was pinned), the worker falls back once to classic security. The status bar shows `TLS`
  when the session is encrypted.
- Clear errors for unsupported security types (anonymous TLS subtypes 257-259, SASL, RealVNC account auth,
  UltraVNC MS Logon, etc.), refused connections, timeouts, closed connections, invalid greetings and protocol
  violations.
- Automatic prompts on the UI thread when the server requires a VNC password, VeNCrypt username/password or TLS
  trust; wrong passwords/credentials re-prompt up to five times.
- Handshake timeout while connecting; idle incremental updates wait indefinitely after the first frame.

**Framebuffer**

- Requests a 32-bpp little-endian true-colour format (`BGRX`) so no palette is needed.
- Encodings, in preference order: **ZRLE (16)**, **Hextile (5)**, **CopyRect (1)**, **RRE (2)**, **Raw (0)**.
- **ZRLE** is fully decoded: 64x64 tiles, raw tiles, solid tiles, packed palettes (1/2/4 bits; 2-16 colours),
  plain RLE and palette RLE, partial tiles, and the connection-wide zlib/DEFLATE stream that is sync-flushed
  between rectangles (back-references can span rectangles). Since .NET Framework's `DeflateStream` cannot pause
  at flush boundaries, GoVNC includes a small incremental RFC 1951 inflater (`DeflateDecoder.cs`) that keeps its
  bit buffer and 32 KiB history window across rectangles and decodes only as many bytes as the ZRLE tiles consume.
- Pseudo-encodings: **DesktopSize (-223)** (dynamic resize preserves the top-left content and requests a full refresh)
  and **Cursor (-239)** (local cursor with correct hotspot, including hidden cursors).
- Server messages: FramebufferUpdate, SetColorMapEntries (consumed), Bell, ServerCutText.
- Client messages: SetPixelFormat, SetEncodings, FramebufferUpdateRequest, KeyEvent, PointerEvent, **ClientCutText**.

**Input and UI**

- Keyboard via X11 keysyms using the active Windows layout; navigation/function/numpad keys, auto-repeat,
  and AltGr (Ctrl+Alt) handling.
- Mouse move, left/middle/right buttons, wheel (buttons 4/5); coordinates are mapped correctly in fit and
  scrolled 1:1 modes; keys/buttons are released when focus is lost.
- **Bidirectional text clipboard sync** (RFB ClientCutText / ServerCutText):
  - Remote clipboard changes are placed on the local clipboard immediately (best effort).
  - Local clipboard changes are detected by a 250 ms poll and sent to the server; this works even while the
    GoVNC window is in the background or full screen.
  - An echo-loop guard keeps one shared baseline: text received from the server is never bounced back, and the
    local clipboard present at connect time is only used as the baseline - it is not pushed until it changes.
  - Line endings are normalized between Windows CRLF and RFB LF. Outgoing text is limited to 1 MiB (an oversized
    copy is skipped with a toast); clearing the local clipboard is ignored instead of clearing the remote one.
- **Fit** mode scales the remote desktop to the window; **View: 1:1** shows it at actual size with scrollbars
  when it is larger than the window.
- **Full screen (F11)**: borderless maximized view; the toolbar auto-hides and reappears when the mouse reaches
  the top edge. F11 or the button exits.
- **Send keys** menu for combinations that Windows normally intercepts: Ctrl+Alt+Del, Alt+Tab, Ctrl+Esc, Alt+F4,
  Ctrl+Shift+Esc, Windows key.
- Dark connection bar, status bar with server name/resolution/last encoding/TLS, clear overlay on errors.
- Multiple instances can run side by side; the connection runs on a background thread so the UI stays responsive
  while connecting or prompting for a password.

**Tools menu and v1.1 conveniences**

The toolbar's **Tools ▾** button replaces the old Send keys button and opens a compact menu:

| Item | Behavior |
|---|---|
| **Save screenshot** | Saves the current remote framebuffer at **native remote resolution** (not scaled) as PNG to `Pictures\GoVNC\GoVNC_<host>_<port>_<yyyyMMdd_HHmmss_fff>.png`. Set `GOVNC_SCREENSHOT_DIR` to override the directory (useful for locked-down systems/tests). A toast shows the saved filename. Disabled until a frame exists. |
| **Send clipboard now** | Explicitly sends the current local clipboard text once, even if automatic local sending is off. Normalizes line endings, enforces the 1 MiB limit, reports empty/too-large/errors via toast. |
| **Send local clipboard** ✓ | Toggle automatic local-to-remote clipboard sync. Turning it off stops the 250 ms poll. Re-enabling snapshots the current local clipboard as the new baseline so stale text is not immediately pushed. |
| **Receive remote clipboard** ✓ | Toggle remote-to-local clipboard sync. When off, `ServerCutText` messages are ignored and the local clipboard is untouched. |
| **View only** | Toggle that blocks local keyboard/mouse/wheel input and releases any held keys/buttons. `VIEW ONLY` appears in amber in the status bar and `[View only]` in the title. Clipboard direction is controlled separately. |
| **Auto-reconnect** ✓ | Toggle automatic reconnect (on by default). |
| **Send keys ▸** | Submenu with the previous key combinations: Ctrl+Alt+Del, Alt+Tab, Ctrl+Esc, Alt+F4, Ctrl+Shift+Esc, Windows key. Disabled while not connected. |
| **Open screenshots folder** | Opens the screenshot directory in Explorer (creates it if necessary). |
| **About GoVNC** | Shows the About dialog with version 1.1.0.0 and a feature summary. |

**Automatic reconnect** (default on; `--reconnect` / `--no-reconnect`):

- Applies only after a session was successfully established. A failed first connection (bad host, refused port,
  wrong password) still fails immediately with the existing error overlay.
- Retries only **transient failures**: connect refused/unreachable/timed out, server closed/reset, socket read/write
  errors, and TLS transport handshake failures. It never retries authentication failures, cancelled prompts,
  rejected/mismatched certificates, unsupported security types, or protocol errors.
- Backoff: **1, 2, 4, 8, 15, 30, 30… seconds**, reset to 1 s after each successful reconnect.
- While waiting, the overlay/title/status show `Reconnecting…` with the attempt, delay and last error; the
  Disconnect button becomes **Cancel**. Clicking Cancel (or turning Auto-reconnect off while waiting) stops
  retrying and returns to the disconnected error view.
- Uses the in-memory session options: host/port, username, pinned fingerprint, and prompted VNC or Plain
  credentials are reused silently. Trusted TLS fingerprints from the session cache do not re-prompt. If the server
  password changed, the normal retry prompt appears once; cancelling it stops reconnecting.
- On reconnect the old frame/clipboard baseline/telemetry are cleared and a fresh full frame is requested.

**Telemetry and title**

- Status bar right label: `1024 × 640 · ZRLE · TLS · 7 fps · 272 KB/s` (plus `VIEW ONLY · ` prefix in amber when
  active). FPS counts framebuffer updates containing pixel changes; KB/s is application bytes read per second
  (after TLS decryption) measured over the 1 s telemetry interval. Both reset on reconnect and fall to 0 when idle.
- Window title: `GoVNC — host:port (W×H)` while connected, `GoVNC — reconnecting to host:port…` while retrying,
  and `GoVNC` when idle; ` [View only]` is appended when applicable. DesktopSize changes update the title.
- Full screen targets the monitor that contains the window and restores the previous windowed bounds/maximized
  state on exit.

**Not persisted (by design for now):** window size/position, view mode, view-only/clipboard/auto-reconnect
preferences, screenshot directory overrides, trusted certificates and credentials are **in memory only** for the
current process. Saved connections/profiles are intentionally deferred to a separate design.

## Legacy Windows not supported (by design)

- Encodings **Tight (7), TRLE (15), Zlib (6) and JPEG** - servers fall back to ZRLE/Hextile/Raw because only the
  encodings above are advertised. ZRLE covers the bandwidth-saving role for the target servers; Tight would add
  extra complexity (multiple zlib streams and JPEG) for a modest further gain.
- VeNCrypt subtypes we do not implement: **Plain (256, unencrypted)**, **anonymous TLS** TLSNone/TLSVnc/TLSPlain
  (257-259; Schannel has no anonymous cipher suites), and SASL/Ident (263+). Only **X509-prefixed** subtypes
  (certificate-based TLS) are supported. TLS is **1.2** only (not TLS 1.3) and no client certificates are supported.
- Other security systems: **RealVNC RA2/account auth, Apple DH, UltraVNC MS Logon**.
- If a server only offers anonymous-TLS VeNCrypt (common when TigerVNC is configured without an X.509 certificate),
  configure the server with a certificate so it offers X509Vnc/X509Plain, or use classic auth behind a VPN.
- Clipboard formats other than plain text (images, HTML, RTF), non-Latin-1 clipboard text (RFB 3.x cut text is
  ISO-8859-1, so unsupported characters are sent as `?`), and outgoing clipboard text above 1 MiB.
- File transfer, audio, printing, chat, multi-monitor ExtendedDesktopSize, and IME composition.
- Settings/history persistence - the viewer always starts with empty fields (unless launched with an address).
  Window size/position, view mode, view-only/clipboard/auto-reconnect toggles, trusted TLS certificates and
  credentials are kept in memory only for the current GoVNC process. Saved connections/profiles are deferred to a
  separate design.

## Legacy Windows security notes

Classic VNC Authentication is weak (single DES, password effectively 8 bytes) and classic RFB traffic
**including keystrokes and clipboard text is not encrypted**. Over an untrusted network use a server that offers
VeNCrypt X509Vnc/X509Plain/X509None, or run classic VNC through a VPN / SSH tunnel. Do not expose port 5900
directly to the internet.

- **Verify the TLS fingerprint.** A self-signed certificate proves nothing until you compare the SHA-256 fingerprint
  in the trust dialog (or the `--tls-fingerprint` pin) with the server's actual certificate. GoVNC deliberately
  does not accept untrusted certificates silently and does not downgrade after a rejected certificate.
- **Check the `TLS` indicator.** If a server offers no usable VeNCrypt subtype and no fingerprint was pinned,
  GoVNC may fall back to classic unencrypted VNC when the server also offers it. The status bar shows `TLS` only
  when the session is actually encrypted; supplying `--tls-fingerprint` disables that fallback.
- TLS 1.2 with the Windows Schannel trust store is used. Certificate trust decisions are remembered only for the
  current GoVNC process and are never written to disk.
- In an encrypted session, clipboard sync is protected by TLS; in a classic session it is sent in cleartext.
  Remote clipboard updates overwrite the local clipboard automatically, and anything you copy locally while
  connected is sent to the remote server. Avoid copying secrets over an untrusted link; clipboard handling is
  best-effort (plain text only).
- `--password` is visible in process arguments and shell history. Prefer the prompts or `GOVNC_PASSWORD`
  (and `GOVNC_USERNAME`). The password box, CLI values and environment variables live only in memory; GoVNC writes
  no credentials or settings to disk.

## Legacy Windows build

Requirements: Windows 10/11 and the C# compiler that ships with .NET Framework 4.x
(`C:\Windows\Microsoft.NET\Framework64\v4.0.30319\csc.exe`). PowerShell 7 can run the scripts, but the `-Tests`
build and `tools\make-test-cert.ps1` require **Windows PowerShell 5.1** (`powershell.exe`) for the PKI module's
`New-SelfSignedCertificate`. No .NET SDK or NuGet packages are needed.

```powershell
cd govnc
powershell -NoProfile -ExecutionPolicy Bypass -File build.ps1 -Tests
```

This produces:

- `dist\GoVNC.exe` - the portable viewer
- `tests\bin\ProtocolTests.exe`, `tests\bin\CursorBuilderTests.exe`, `tests\bin\GoVncMockServer.exe`

On the first `-Tests` build, `build.ps1` calls `tools\make-test-cert.ps1` (through Windows PowerShell 5.1) to
create a throwaway self-signed localhost certificate for the TLS mock tests in the **git-ignored**
`tests\TestCert.cs`. The certificate is created in the per-user certificate store (no admin rights required),
exported, and removed from the store again; no private key is committed to the repository. Delete
`tests\TestCert.cs` or run `tools\make-test-cert.ps1 -Force` to generate a fresh one.

Run all tests (protocol, cursor, UI smoke):

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File test.ps1
# skip the UI tests on a non-interactive/headless machine:
powershell -NoProfile -ExecutionPolicy Bypass -File test.ps1 -NoUi
```

The icon is embedded from `assets\govnc.ico`; regenerate it with `tools\make-icon.ps1` if needed.
`tools\capture-window.ps1` is a test helper that captures a window with `PrintWindow` (so overlapped windows do
not interfere with screenshots in `artifacts\`).

## Legacy Windows verification

Last full run on Windows 11 (build 26300), non-elevated standard user:

| Suite | Result |
|---|---|
| Protocol tests (`ProtocolTests.exe`) | **11 / 11 passed** |
| Cursor builder tests (`CursorBuilderTests.exe`) | **1 / 1 passed** |
| UI smoke tests (`tests\ui-smoke.ps1`) | **16 / 16 passed** |

**Protocol tests cover:** known VNC DES vector (`browsers`); incremental RFC 1951 inflater against
`DeflateStream`-compressed mixed data fed in odd-sized chunks (fixed/dynamic Huffman, matches, length/distance);
ZRLE (64x64 tiles, partial tiles, raw/solid tiles, packed palettes of 2/5/16 colours using 1- and 4-bit packing,
plain RLE with runs spanning rows and lengths >255, palette RLE with single and multi-byte runs, two consecutive
rectangles sharing one sync-flushed zlib stream, non-first rectangle without a zlib header); RFB 3.8 None + Raw +
input messages; VNC authentication success/failure/prompt/cancel; 3.3/3.7/3.8 negotiation variants (including
unknown 3.x fallback); VeNCrypt/TLS (X509Vnc including input and clipboard messages over TLS; X509Plain with
supplied credentials, prompted credentials and wrong credentials carrying `VncAuthMethod.PlainCredentials`;
X509None; untrusted certificate rejection with fingerprint; certificate prompt details/accept/reject; pin mismatch;
unsupported subtypes with and without classic fallback; version-ack failure; TLS-ack failure); Hextile, RRE,
overlapping CopyRect, DesktopSize, Cursor pseudo-encoding, ServerCutText, ClientCutText (Latin-1 and oversized
rejection), Bell, SetColorMapEntries, unsupported encodings, closed connections, idle timeout handling, and
telemetry counters (`BytesRead`, `FrameUpdates`), prompted-password retention on session options, and transient
error classification (server close/refused = retryable; untrusted certificate and pin mismatch = not retryable).

**UI smoke tests drive the real `GoVNC.exe` against `GoVncMockServer.exe` (a local RFB 3.8 server that sends ZRLE
full frames, Raw incremental updates, a cursor and clipboard updates):**

1. Toolbar connect, password prompt, wrong password → retry prompt → success, keyboard events, mouse/wheel events,
   Fit ↔ 1:1, full screen toolbar auto-hide/reveal, F11 toggle, disconnect/reconnect with password box.
2. CLI auto-connect with `GOVNC_PASSWORD`; wrong password with `--no-password-prompt` shows the failure overlay
   without a retry dialog.
3. 1600×900 remote in 1:1 mode gets scrollbars; scrolling repaints the shifted framebuffer; Fit removes scrollbars.
4. Bidirectional clipboard: server `ServerCutText` appears on the Windows clipboard, is not echoed back to the
   server, local clipboard changes arrive at the server as exact Latin-1 `ClientCutText` once per change, and a
   second local copy is sent again. The test restores the original clipboard text afterwards.
5. Connection refused shows a clear error overlay.
6. VeNCrypt/TLS X509Vnc via CLI with a pinned SHA-256 fingerprint and VNC password: TLS 1.2 established, ZRLE
   advertised first and decoded for the full frame, `TLS` shown in the status bar, screenshot `ui-11-vencrypt.png`.
7. Interactive VeNCrypt/TLS X509Plain: untrusted self-signed certificate dialog → **Trust and Connect** →
   credentials dialog (username prefilled) → wrong password → server rejects → credentials retry dialog appears
   *without* asking for the certificate again (session trust cache) → correct password → connected; screenshot
   `ui-12-vencrypt-plain.png`.
8. VeNCrypt offer with only unsupported subtypes (258, 259) plus classic VncAuth falls back to classic auth and
   connects without claiming TLS.
9. Auto-reconnect: the mock drops the first connection after 1.2 s; the UI shows `Reconnecting…`, the button
   becomes **Cancel**, title/status show the retry target, and a second connection automatically restores frames
   (`ui-15-reconnected.png`).
10. Cancel during the reconnect wait stops retrying: the server stays at one connection and the UI returns to
    `Disconnected` with the title `GoVNC`.
11. `--no-reconnect`: a forced drop ends in `Connection failed` and never makes a second connection.
12. Tools → **View only**: the title gains `[View only]`, the status label is amber with `VIEW ONLY` prefix
    (`ui-18-view-only.png`), posted key/mouse-button messages produce no server events, and toggling it off restores
    input immediately.
13. `--clipboard send` ignores remote `ServerCutText` while still sending local copies; `--clipboard off` ignores
    both directions.
14. Tools clipboard controls: turning **Send local clipboard** off suppresses automatic sends; **Send clipboard
    now** still sends once; re-enabling snapshots the current clipboard (no immediate resend) and later local copies
    send again. Clipboard text is restored after each test.
15. Telemetry/title/screenshot/About: info label shows positive fps and KB/s, the title contains host and
    resolution, **Save screenshot** writes a native 1024×640 PNG named
    `GoVNC_127.0.0.1_5945_<timestamp>.png` to the overridden folder, and **About GoVNC** opens/closes showing
    version 1.1.0.0 (`ui-16-telemetry.png`, `ui-17-about.png`).
16. `--version` and `--help` write the expected text to redirected stdout and exit 0.

Screenshots from the last run are in `artifacts\` (`ui-01-empty.png` … `ui-18-view-only.png`);
`ui-13-tls-certificate.png` and `ui-14-credentials.png` show the TLS trust and credentials prompts,
`ui-16-telemetry.png` shows fps/KB/s telemetry and the dynamic title, and `ui-17-about.png` shows the About dialog.

**Testing status:** automated tests run against the in-repo RFC 6143/VeNCrypt mock server, which implements
RFB 3.8, ZRLE, classic auth and a real TLS 1.2 handshake using a throwaway self-signed localhost certificate
generated locally into the git-ignored `tests\TestCert.cs` (see Build above). The portable viewer has also been
used successfully against a live VNC server for normal desktop sessions. Live compatibility with every TightVNC /
TigerVNC / UltraVNC version and every VeNCrypt/ZRLE configuration has not been exhaustively tested; if a specific
server behaves differently, please open an issue with the overlay message and server details.

## License

GoVNC is released under the **MIT License**. See [LICENSE](LICENSE). You may use, modify and redistribute it
(including commercially) provided the copyright notice and permission notice are included; the software is
provided "as is", without warranty of any kind. Release history is in [CHANGELOG.md](CHANGELOG.md).

## File map

```text
govnc/
  CHANGELOG.md              release history
  LICENSE                   MIT License
  README.md                 this documentation
  ROADMAP.md                Milestone 1 exit checks and Milestone 2-5 next steps
  go.mod / go.sum           Go 2.0 module
  cmd\govnc\                Go 2.0 Gio viewer + govnc:// protocol handler CLI
  cmd\govnc-server\         Go 2.0 headless relay server (agent env contract, TLS fingerprint)
  internal\viewer\          Gio UI, prompts, reconnect, clipboard sync, cursor rendering
  internal\platform\        Windows GDI/SendInput, Linux X11 (xgb/XTEST), macOS helper launcher
  internal\rfb\             RFB 3.3/3.7/3.8 client/server, VeNCrypt/TLS, ZRLE, cursor/clipboard/input
  internal\zrle\            incremental DEFLATE/zlib + ZRLE encoder/decoder
  internal\relayws\         OpenRMM relay WebSocket binary stream
  internal\relayuri\        govnc:// URI / relay fragment parsing
  internal\session\         GOVNC_* agent environment contract
  internal\endpoint\        host/port/display/IPv6 parsing
  internal\protocol\        per-user govnc:// handler registration
  internal\buildinfo\       version variable for release ldflags
  native\darwin\main.swift  ScreenCaptureKit/CGEvent/NSPasteboard helper
  packaging\                Windows WiX, Linux nfpm config, macOS Info.plists
  scripts\                  build-linux-packages.sh, release-manifest.mjs, sign-windows.ps1, sign-darwin.sh, sign-linux.sh
  .github\workflows\        ci.yml and release.yml
  dist\GoVNC.exe            legacy portable single-file viewer
  app.manifest              legacy asInvoker manifest
  assets\govnc.ico          embedded application icon
  build.ps1 / test.ps1      legacy C# build and test entry points
  src\                      legacy C# viewer source
    Program.cs              entry point, --version/--help console output, exception guard
    CliOptions.cs           command-line parsing: credentials, TLS pin, view-only, clipboard, reconnect, version
    EndpointParser.cs       host[:port], host:display, host::port, [IPv6]:port
    MainForm.cs             UI, connection worker, Tools menu, reconnect state machine, prompts, clipboard
                            controls, telemetry/title, screenshots, full screen, VeNCrypt retries/fallback
    RemoteView.cs           painting, fit/1:1, view-only gating, mouse/wheel/keyboard input, PNG frame export
    PasswordDialog.cs       modal VNC password prompt with retry title
    CredentialsDialog.cs    modal VeNCrypt username + password prompt
    TlsTrustDialog.cs       untrusted TLS certificate details/fingerprint trust prompt
    AboutDialog.cs          About GoVNC dialog (version 1.1.0.0 and feature summary)
    RfbClient.cs            RFB handshake, security, ZRLE/Hextile/Raw..., framebuffer, input, cursor, cut text,
                            telemetry counters, transient error flag, prompted-password retention
    DeflateDecoder.cs       incremental RFC 1951 DEFLATE + connection-wide ZRLE zlib wrapper
    ZrleDecoder.cs          ZRLE 64x64 tile decoder (palettes, packed pixels, RLE)
    RfbReader.cs            buffered big-endian RFB stream reader with byte counter
    VncAuth.cs              classic VNC DES challenge/response
    KeyMap.cs               Windows virtual keys -> X11 keysyms
    NativeMethods.cs        cue banners, keyboard state, dark title bar
    CursorBuilder.cs        RFB cursor -> in-memory .cur (size + hotspot)
    AssemblyInfo.cs         assembly metadata
  tests\
    ProtocolTests.cs        scripted mock-server protocol/encoding/TLS tests
    CursorBuilderTests.cs   cursor size/hotspot/hidden cursor tests
    TestCert.cs             GENERATED locally by tools\make-test-cert.ps1; git-ignored, never commit
    VisualMockServer.cs     demo RFB server: GDI+ desktop, ZRLE frames, TLS modes, clipboard, input log,
                            --drop-after connection drop for reconnect tests
    ui-smoke.ps1            Win32-driven end-to-end UI tests + screenshots
  tools\
    make-icon.ps1           generates assets\govnc.ico
    make-test-cert.ps1      generates git-ignored tests\TestCert.cs (throwaway localhost TLS test certificate)
    capture-window.ps1      DPI-aware PrintWindow screenshot helper (supports dialog HWNDs)
  artifacts\                UI test screenshots (logs are git-ignored)
```

## How it works (legacy C#)

- The win32 manifest requests `asInvoker`, so Windows never shows a UAC prompt. The EXE is AnyCPU (64-bit on
  64-bit Windows) and links only to framework assemblies (`System`, `System.Drawing`, `System.Windows.Forms`).
- `MainForm` runs connections on a background thread and marshals events back with `BeginInvoke`. A generation
  counter makes stale workers, events and dialogs harmless after Disconnect/Reconnect/Close. The worker loops for
  auth retries, remembers user-trusted certificate fingerprints for the session, and can retry classic security
  when a VeNCrypt offer had no usable subtype.
- Reconnect state is driven from the UI thread: when a worker finishes with a transient failure and a session had
  already been established, `ScheduleReconnect` starts a one-shot `reconnectTimer` (1/2/4/8/15/30 s), keeps the
  in-memory `RfbClientOptions` (including credentials prompted during the session), and `BeginConnectionAttempt`
  creates a fresh generation/worker/prompt set on each try. Non-transient errors and cancelled prompts finalize to
  the normal error/disconnected state; Disconnect or turning Auto-reconnect off cancels a pending timer.
- `RemoteView.ViewOnly` gates `IsInputReady` and calls `ResetInput(true)` when enabled so held keys/buttons are
  released. `TrySaveFrame` writes the existing native-resolution `Format32bppRgb` bitmap to PNG.
- Telemetry is computed on the UI thread once per second from `RfbClient.BytesRead` (counted by `RfbReader` at the
  stream/TLS layer) and `RfbClient.FrameUpdates` (pixel-changing framebuffer updates). Window title and the right
  status label are rebuilt centrally (`UpdateTitle`, `UpdateInfoLabel`).
- `RfbClient` negotiates RFB 3.3/3.7/3.8, authenticates (None, VNC Auth, or VeNCrypt X509Vnc/X509Plain/X509None),
  requests `BGRX` 32-bpp, advertises `ZRLE, Hextile, CopyRect, RRE, Raw, DesktopSize, Cursor`, keeps the framebuffer
  in a `byte[]` guarded by a lock, and advances updates one request at a time (incremental after each frame, full
  after a desktop resize).
- VeNCrypt negotiation follows v0.2: version exchange (0.2, zero ack), U32 subtype list/choice, one-byte TLS
  confirmation (`1`), then `SslStream.AuthenticateAsClient` over the existing TCP stream with TLS 1.2. The
  certificate callback copies the raw DER bytes for post-handshake validation/pinning/prompting before any
  credentials are sent; the reader and writer switch to the TLS stream, and the inner auth + `SecurityResult` run
  inside it. `TrySetReadTimeout` targets the raw TCP stream under the TLS wrapper.
- ZRLE decoding: `HandleZrle` reads the 4-byte compressed length, feeds it to `ZlibStreamDecoder` (header only on
  the first rectangle of the connection), and decodes 64x64 tiles on demand. `DeflateDecoder` is a self-contained
  incremental RFC 1951 decoder (stored/fixed/dynamic blocks, canonical Huffman lookup tables, 32 KiB LZ77 window,
  bit buffer retained across `Feed` calls) so sync-flushed chunks can be paused and resumed between rectangles
  without threads or read-ahead deadlocks.
- `RemoteView` copies the framebuffer into a `Format32bppRgb` bitmap, paints it (fit with high-quality bilinear
  filtering or 1:1 with scrolling), and sends mouse/key events as RFB PointerEvent/KeyEvent messages.
- Clipboard sync lives in `MainForm` and `RfbClient`: a 250 ms UI timer polls the local clipboard and sends
  `ClientCutText` when the text differs from the shared baseline; `ServerCutText` updates the Windows clipboard
  and that baseline in the same UI callback, so neither direction echoes. `SendClientCutText` encodes ISO-8859-1
  and refuses payloads above 1 MiB. The two **Tools** checkboxes gate the receive callback and the poll timer;
  **Send clipboard now** bypasses the timer once; re-enabling local send resets the baseline without sending.
- The **Tools ▾** `ContextMenuStrip` replaced the Send keys button and hosts the new actions plus the Send keys
  submenu. `AboutDialog` reads the version from the assembly (1.1.0.0); `Program` writes `--version`/`--help` to a
  redirected or attached parent console, falling back to a dialog only when launched from Explorer.
- There is no keyboard hook: the view handles `WM_KEYDOWN/WM_KEYUP/WM_SYSKEYDOWN/WM_SYSKEYUP` directly so
  Tab/Enter/arrows/Alt combinations reach the remote server instead of moving focus locally. F11 is handled by
  the form before the view sees it.
