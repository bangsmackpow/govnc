# Hyperframes Composition Brief: GoVNC

## Objective
Create a short launch-style brag video for GoVNC: a tiny portable Windows VNC viewer whose whole 134,656-byte EXE is smaller than one of its own screenshots.

## Output
- Composition directory: `govnc/brag-output/composition/`
- Rendered video: `govnc/brag-output/brag.mp4`
- Format: landscape — 1920x1080 at 30 fps
- Duration: 22.6 seconds

## Source Material
- Project root: `C:\Users\curtis.lamasters\dev\govnc`
- Primary files read: `README.md`, `CHANGELOG.md`, `artifacts/ui-*.png`, `src/MainForm.cs`, `src/AboutDialog.cs`, `src/CredentialsDialog.cs`, `assets/govnc.ico`
- Product name: GoVNC
- Tagline / strongest claim: "one EXE, no installer, no admin rights, no UAC prompt" — 134,656 bytes (v1.1.0.0), built on .NET Framework 4.8
- Key UI or visual moment to recreate: real GoVNC window (`ui-11-vencrypt.png`), real untrusted TLS certificate dialog (`ui-13-tls-certificate.png`), real view-only session (`ui-18-view-only.png`), app icon from `govnc.ico`, and the 134,656-byte file vs 205,688-byte screenshot comparison
- Copy that must appear verbatim:
  - "A full VNC viewer."
  - "134,656 bytes."
  - "Smaller than one of its own screenshots."
  - "One EXE."
  - "No installer." / "No admin." / "No UAC."
  - "Runs on built-in .NET Framework 4.8"
  - "ZRLE."
  - "VeNCrypt/TLS 1.2"
  - "Inspect the certificate. Pin the fingerprint."
  - "X509Vnc" / "X509Plain" / "X509None"
  - "Small. Not bare-bones."
  - "Bidirectional clipboard" / "Auto-reconnect" / "View only"
  - "One EXE. 135 KB. Zero installers."
  - "github.com/bangsmackpow/govnc"
  - "v1.1.0 · MIT License"

## Creative Direction
- Tone preset: `default`
- Creative direction: "Tiny-utility flex — Windows tool craftsmanship with a dead-simple numbers gag"
- Interpretation: Playful, clean, postable. The joke is the real 135 KB number, not winking copy; crisp desktop-utility typography, real screenshots, confident beat-driven reveals and restrained motion.
- Angle: A full VNC viewer — ZRLE, VeNCrypt/TLS, clipboard sync, auto-reconnect, view-only — in one EXE that is smaller than a single one of its screenshots. No installer, no admin, no UAC.
- Hook: "A full VNC viewer. 134,656 bytes. Smaller than one of its own screenshots." (0.00–4.75s)
- Outro / punchline: "GoVNC — One EXE. 135 KB. Zero installers." + repo URL on the final strong cue (17.91–22.60s)
- Avoid:
  - Generic SaaS language or invented product claims
  - Abstract filler visuals
  - Unrelated visual redesign; stay in GoVNC's dark charcoal + cyan palette
  - Cartoon/chaotic energy

## Visual Identity
- Background: `#18181A`
- Surface: `#252526`, `#1B1B1E`, card `#202024`
- Text: `#EBEBF0`
- Muted text: `#969FAC`
- Accent: `#4FC1FF` (brand cyan), `#0E639C` (button blue), `#FFC464` (view-only amber)
- Border/hairline: `#484850`
- Display font: Inter (700/900) — closest bundled family to the app's Segoe UI
- Body font: Inter (400/600)
- Mono font: JetBrains Mono (file sizes, protocol/security labels, URL)
- Visual references from the project: app icon (`assets/icon.png`), real UI screenshots, dark title/status bars, cyan GoVNC wordmark, amber view-only status.

## Storyboard
Use the storyboard in `brag-plan.md` as the creative contract.

Scene summary:
1. Hook — 4.75s (0.00–4.75) — "A full VNC viewer." Giant **134,656 bytes** file card vs real 206 KB screenshot; caption "Smaller than one of its own screenshots."
2. Reveal — 4.21s (4.75–8.96) — Real GoVNC window + "One EXE." and "No installer. / No admin. / No UAC." + .NET 4.8 pill.
3. Security — 4.22s (8.96–13.18) — "ZRLE." + "VeNCrypt/TLS 1.2" + real TLS certificate dialog + "Inspect the certificate. Pin the fingerprint." + X509 subtype chips.
4. Tools — 4.73s (13.18–17.91) — "Small. Not bare-bones." + real view-only screenshot + three feature rows (clipboard, auto-reconnect, view only).
5. Outro — 4.69s (17.91–22.60) — App icon + GoVNC + "One EXE. 135 KB. Zero installers." + repo URL on final strong cue + version/MIT line.

## Audio
- Audio role: warm upbeat bed with sparse precise UI accents
- Audio arc: steady groove from 0s; impacts at byte count / TLS dialog / final URL; soft transitions on UI cards; fade out under the final URL hold
- Music: `happy-beats-business-moves-vol-9-by-ende-dot-app.mp3` (Sascha Ende, CC BY 4.0)
- Music treatment: 0.35 volume, starts at 0, fade out over final 0.8s
- Music cue guidance: bundled preset `happy-beats-business-moves-vol-9-by-ende-dot-app.music-cues.json`; strong locks planned at 1.07s, 10.54s, 20.53s; beat grid at 5.80/6.34/6.86s and 13.70/14.22/14.76s
- Audio-reactive treatment: subtle; per-frame audio data modulates a soft cyan halo behind the hero content (opacity/scale only, 3-6% variation). No waveform/equalizer visuals.
- Audio-coupled moments:
  - Scene 1 134,656-byte reveal — `impactSoft_medium_001` at 1.07s
  - Scene 1 screenshot card — `interface/drop_002` at 2.12s
  - Scene 2 UI reveal — `interface/drop_001` at 4.75s
  - Scene 2 claim ticks — `ui/click2` at 5.80/6.34/6.86s (quiet)
  - Scene 3 TLS dialog — `impactSoft_medium_002` at 10.54s
  - Scene 4 feature rows — `interface/drop_001/002/003` at 13.70/14.22/14.76s
  - Scene 5 logo — `interface/bong_001` at 18.44s
  - Scene 5 URL — `impactBell_heavy_000` at 20.53s
- SFX selection guidance: use low-risk files from `sfx-analysis.md`; keep volumes 0.5-0.7; one SFX lane (track 11) since effects do not overlap.
- SFX analysis guidance: `brag-skill/assets/sfx/sfx-analysis.md`
- Exact SFX choice: already copied into `composition/assets/sfx/`; timestamps above are the intended triggers.
- Audio files: present under `composition/assets/music/` and `composition/assets/sfx/`; audio-reactive data at `composition/assets/audio-data.json`.

## Hyperframes Instructions
Load/follow the Hyperframes composition contract: one paused timeline per scene, `window.__timelines[id]` registered after tweens, deterministic seek-safe animation only, no timers/random/fetch, no animating `display`/`visibility`/`autoAlpha` on `.clip`, relative `assets/...` paths, bundled fonts (Inter, JetBrains Mono), local GSAP runtime.

Requirements:
- Show real UI from the source project (`ui-11-vencrypt.png`, `ui-13-tls-certificate.png`, `ui-18-view-only.png`, app icon).
- Keep every line readable and inside the action-safe area; no text below 28px settled for 0.5s+.
- Keep total duration at 22.6s.
- Include the planned music/SFX layer.
- Mark beat locks in scene scripts with `// beat-locked: <global time>s` and sequential reveals with `// beat-grid: ...` comments.
- Include subtle audio-reactive halo modulation using `assets/audio-data.json` (or inline derived envelope) in each scene.
- Run `npx hyperframes check --json` and resolve all errors and warnings/craft issues that hurt quality.
- Capture snapshots and inspect key frames before render.
- Render `brag.mp4`, extract best settled frame to `brag.jpg`, bake poster as frame 0, write `share-copy.txt`.
