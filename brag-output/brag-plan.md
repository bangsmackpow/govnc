# Brag Plan: GoVNC

## What is this app?
GoVNC is a tiny, portable Windows VNC viewer: one 134,656-byte EXE, no installer, no admin rights, no UAC prompt, with ZRLE compression, VeNCrypt/TLS, bidirectional clipboard sync, auto-reconnect and view-only mode.

## The angle
**A full VNC viewer that is smaller than one of its own screenshots.** Everything a remote-desktop utility needs — ZRLE, VeNCrypt/TLS, clipboard, reconnect — crammed into 135 KB. No installer, no Electron bundle, no ceremony. One EXE you copy to a machine and double-click.

## Hook (first 2-3 seconds)
A full VNC viewer. **134,656 bytes.** Then the real punchline: the app's 205 KB screenshot card sits next to the 135 KB file card — *smaller than one of its own screenshots.*

## Key moments (the middle)
- The real GoVNC window appears over VeNCrypt/TLS + ZRLE with **"One EXE. No installer. No admin. No UAC."** — each claim ticking in on the beat.
- **ZRLE + VeNCrypt/TLS 1.2** with the real untrusted-certificate dialog, X509Vnc/X509Plain/X509None and the line **"Inspect the certificate. Pin the fingerprint."**
- The actual view-only screenshot beside three features: **Bidirectional clipboard**, **Auto-reconnect**, **View only** — small does not mean bare-bones.

## Outro / punchline
The app icon and **GoVNC** land, followed by **"One EXE. 135 KB. Zero installers."** and the repo URL on the strongest final cue: `github.com/bangsmackpow/govnc`. Small version line: `v1.1.0 · MIT License`.

## User flow worth showing
Entry → connect → use: launch the single EXE, connect to a VNC host over VeNCrypt/TLS + ZRLE, then use the working session (clipboard sync, auto-reconnect, view-only, live telemetry). The video shows the real GoVNC window and dialog screenshots from the project's test artifacts.

## Tone
- Preset: `default`
- Creative direction: "Tiny-utility flex — Windows tool craftsmanship with a dead-simple numbers gag"
- Interpretation: Playful and clean, not winking or chaotic. The 135 KB fact does the comedy; crisp typography, real screenshots and confident pacing carry it.

## Format: landscape — 1920x1080
## Duration: 22.6 seconds

## Visual identity (from the project)
- Background: `#18181A` (app dark ground)
- Surface: `#252526` (toolbar), `#1B1B1E` (status panel)
- Accent: `#4FC1FF` (GoVNC cyan brand), `#0E639C` (primary button blue)
- Secondary accent: `#FFC464` (view-only amber)
- Text: `#EBEBF0`
- Muted text: `#969FAC`
- Display font: Inter (closest bundled family to the app's Segoe UI; 700/900)
- Body font: Inter (400/600)
- Mono font: JetBrains Mono (file sizes, protocol/security labels, URL)
- Strongest visual element: real GoVNC window screenshots, the 256 px app icon, the 134,656-byte versus 205 KB screenshot comparison

## Share copy (draft)
A full VNC viewer in 135 KB — smaller than one of its own screenshots. One EXE, no installer, no admin, no UAC. ZRLE, VeNCrypt/TLS, clipboard sync, auto-reconnect and view-only, built on the .NET Framework that's already in Windows: https://github.com/bangsmackpow/govnc

## Audio direction
- Role: warm bed with sparse, precise UI accents
- Music: `happy-beats-business-moves-vol-9-by-ende-dot-app.mp3` (114.84 BPM, upbeat/laid-back, default tone)
- Music treatment: starts at 0.00s at 0.35 volume, light fade-out over the final 0.8s; beat grid used for entrances, strong cues for 1.07s / 10.54s / 20.53s
- Music cue guidance: bundled preset `assets/music/cues/happy-beats-business-moves-vol-9-by-ende-dot-app.music-cues.json`. Strong-cue locks: 1.07s (134,656 bytes), 10.54s (TLS dialog lands), 20.53s (repo URL lands). Beat-grid windows: 5.80/6.34/6.86s for the three "No ..." lines; 13.70/14.22/14.76s for the three feature rows.
- Audio-reactive treatment: subtle; extract per-frame audio data with the media-use helper and let a soft cyan halo behind the hero UI breathe with RMS/bass. No waveform bars, equalizers or heavy pulsing.
- SFX posture: sparse/moderate; low-risk soft impacts, drops, clicks, one warm bong for the logo and one bell for the final payoff.
- Audio-coupled moments: 134,656-byte number reveal, screenshot card landing, UI reveal, TLS dialog reveal, three feature rows arriving, final URL landing.
- Restraint rule: SFX must never overlap into a clatter; sits under the music, no bright repeated ticks.

## Storyboard

### Scene 1 — Smaller than a screenshot — 4.75s (0.00-4.75)
Real file card for `GoVNC.exe` (icon + 134,656 bytes / ~135 KB) beside the real `ui-11-vencrypt.png` screenshot card labelled 206 KB. Headline "A full VNC viewer." settles top; at 1.07s the 134,656-byte file card and giant number slam in; at 2.12s the real screenshot card slides in and the caption "Smaller than one of its own screenshots." lands word by word. Hold the full comparison until 4.75s.
Sequential/interaction: yes — file card at 1.07s, screenshot card at 2.12s, caption words overlapping the move.
Audio intent: playful reveal, a soft thump on the byte count and a light card drop on the screenshot.
Audio-coupled idea: number pop at 1.07s with `impactSoft_medium_001`; screenshot card slide at 2.12s with `interface/drop_002`.
Music: steady upbeat bed, first strong beat lands exactly under the byte count.
Transition mood: clean blur-out / slide-up → Scene 2.

### Scene 2 — One EXE, zero ceremony — 4.21s (4.75-8.96)
Real GoVNC window (ui-11-vencrypt.png) slides in on the right with a soft cyan halo. Left: kicker "INTRODUCING", huge "One EXE.", then "No installer." (5.80s), "No admin." (6.34s), "No UAC." (6.86s) popping in on consecutive beats and holding as a readable stack. Small pill: "Runs on built-in .NET Framework 4.8".
Sequential/interaction: yes — three short claim lines reveal in beat-grid order, then all hold.
Audio intent: clean entrance with three quiet taps synced to the claims.
Audio-coupled idea: UI drop at 4.75s; light clicks at 5.80s / 6.34s / 6.86s.
Music: same bed, grooving under the claim stack.
Transition mood: clean slide/wipe → Scene 3.

### Scene 3 — ZRLE + VeNCrypt/TLS — 4.22s (8.96-13.18)
Left: kicker "SPEED + SECURITY", giant "ZRLE." at 9.50s, "VeNCrypt/TLS 1.2" at 10.01s. Right: real untrusted-certificate dialog (`ui-13-tls-certificate.png`) lands at 10.54s on the strong cue with a crisp halo. At 11.06s the line "Inspect the certificate. Pin the fingerprint." enters; the three real subtype chips (`X509Vnc`, `X509Plain`, `X509None`) appear together below it. Hold to exit.
Sequential/interaction: yes — TLS dialog lands, then copy and subtype chips settle; no rapid-fire readable text.
Audio intent: confident reveal on the dialog landing, restrained after.
Audio-coupled idea: `impactSoft_medium_002` at 10.54s; no sound on every chip.
Music: beat supports the dialog landing; bed keeps moving.
Transition mood: clean wipe/slide → Scene 4.

### Scene 4 — Small. Not bare-bones. — 4.73s (13.18-17.91)
Top-left title "Small. Not bare-bones." Real `ui-18-view-only.png` screenshot (amber VIEW ONLY status) sits large on the left. Right: three feature rows arrive on beats — "Bidirectional clipboard / Plain text, both ways." (13.70s), "Auto-reconnect / Retries after unexpected drops." (14.22s), "View only / Blocks keyboard, mouse and wheel." (14.76s) — then all hold for more than three seconds.
Sequential/interaction: yes — three feature rows arrive one by one on the beat grid, then hold as a full stack.
Audio intent: soft, precise UI drops, one per row, leaving the music in front.
Audio-coupled idea: `interface/drop_001/002/003` at 13.70s / 14.22s / 14.76s.
Music: steady groove while the feature stack settles.
Transition mood: clean slide-up/blur-out → Scene 5.

### Scene 5 — Outro — 4.69s (17.91-22.60)
Centered app icon (256 px extracted from `assets/govnc.ico`) beside "GoVNC", entering at 17.91s. Tagline "One EXE. 135 KB. Zero installers." and tiny version line "v1.1.0 · MIT License" enter at 18.44s. At 20.53s, on the strong final cue, the repo URL `github.com/bangsmackpow/govnc` lands with a cyan glow and holds for more than 2 seconds. Everything stays settled for the thumbnail frame.
Sequential/interaction: none — a clean logo and URL hold.
Audio intent: warm logo accent, then a final bell on the URL; music fades out under the hold.
Audio-coupled idea: `interface/bong_001` at 18.44s; `impactBell_heavy_000` at 20.53s; music fades out over the final 0.8s.
Music: resolves under the final lockup and fades.
Transition mood: none — end on the lockup.

**Music mood for this video:** upbeat, clean, confident business-pop with a playful edge.
**Audio summary:** one warm, steady track carries the whole 22.6s; sparse soft impacts and clicks land exactly on the byte count, TLS dialog, feature rows and final URL, then the music fades under the GoVNC lockup.
