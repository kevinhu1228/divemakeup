# Changelog

All notable changes to **Dive Makeup** are documented here. Release binaries and `SHA256SUMS.txt` are published exclusively on [GitHub Releases](https://github.com/web-casa/divemakeup/releases).

## [v0.9.2] — Faster Voice-to-Action, Zero-Anxiety Feedback, Higher CUA Reliability & Windows 11 Fixes
See [docs/releases/v0.9.2.md](docs/releases/v0.9.2.md) for full release notes.
- **Faster Voice-to-Action**: PTT explicit release bypasses the `680ms` local STT coalescer, screen capture runs concurrently with STT, `120ms` mid-silence activates fenced `SpeculativeSTT` with SHA-256 PCM prefix verification, long-utterance silence tail tuned to `640ms`, and UI task polling adapts `80ms → 180ms`.
- **Zero-Anxiety 4-Beat Feedback**: Post-`StopAndCommit` `EarconAck` (~60ms), 30fps Klein Cobalt aurora sweep on Executing Floating Island capsules, instant heard-word echo, live `planning`/`executing`/`verifying` micro-stages + Overlay verifying pulse & pre-click anticipation rings, and an optional default-OFF **Brief spoken cue before starting task** toggle in Control Center **AI & Voice** (8 locales).
- **Higher CUA Success Rate & Seamless Resume**: Set-of-Marks (48 visible non-sensitive AX controls projected onto Planner copy with zero original-frame mutation), >8-step Working Memory redacted milestone compression, pure read-only zero-approval `ActionWait` (`<=5000ms`), 3-level self-healing Reflection & oscillation pause, builtin verified Skills guidance injection, `15 → 25` dynamic step ceiling, fail-closed `0600` Checkpoint + sidecar `.meta.json` one-tap resume (`Continue (+15 steps)`) with fresh durable `runTaskID` allocation, pre-dispatch visual-drift auto re-evaluation (up to 2 retries on `OutcomeRejected`), PTT "Point & Speak" turn-1 cursor context, Windows `1500ms` UIA budget + stale `inspect_roi` zoom isolation, `http.ProxyFromEnvironment` parity, and 8-locale `ENOSPC`/`ERROR_DISK_FULL` disk-full diagnostics.
- **Windows 11 Execution & Cross-Platform Fixes (`#32`)**: Handles same-IL `LLMHF_INJECTED` scroll/mouse events with stripped `ExtraInfo` during active broker injection windows (preventing self-takeover while keeping idle/lower-IL/Esc fail-closed), caches latest non-black DXGI frame on `DXGI_ERROR_WAIT_TIMEOUT` to eliminate static-page DXGI-vs-GDI `99.67%–100%` false patch drift, normalizes `Page_Down`/`Arrow_*`/`Caps_Lock` & missing keycodes across Windows/macOS/Linux, and propagates `-classic-ui-lang` while removing hardcoded Chinese prompt examples so English UI step summaries stay in English.
- **Desktop Companion Hardening & SignPath Foundation CI**: Adds Control Center **Safety & Permissions** Local Data & Privacy Cleanup (protecting `active`/`paused`/`queued` tasks + pruning completed checkpoints + physical SQLite/WAL erase), live Hotkey test probe + one-tap fallback (`CmdOrCtrl+Alt+Space` / Floating Island-only session fallback), tiered IPC timeouts (`10s` vs `120s`) + disconnect/failed-startup orphan reaping, allowlisted Windows `ms-settings:*` deep links (`privacy-graphicscaptureprogrammatic` / `privacy-microphone` / `appsfeatures` / `startupapps`), SQLite `PRAGMA user_version` downgrade guard, IPC `os.SameFile` file-identity fallback, Windows & macOS Planner-copy Composite Cursor, non-sensitive `AXFocusedUIElement`/`AXSelectedText` (`<=512` runes, authorized-bounds & untrusted-data gated), 8-locale browser Private/Incognito privacy guard, OS sleep/wake DXGI & display auto-heal, hysteretic slow-connection Floating Island notice, 3-band VoiceSea wave dynamics, OpenAI `gpt-5*`/`gpt-6*`/`o1`/`o3`/`o4*` `max_completion_tokens` compatibility, `inspect_roi` Q90 zoom crops, voice-timeout draft restore, 5-minute Hands-Free silence auto-pause, new-speech interruption of pending Continue/Resume, and SignPath Foundation Windows Authenticode CI signing (`signpath/github-action-submit-signing-request@v2`, native `node24`).

## [v0.9.1] — Cross-Platform Capture, Wayland Portal, LAN HTTP & Personal Instructions
See [docs/releases/v0.9.1.md](docs/releases/v0.9.1.md) for full release notes.
- **Windows 10 Legacy iGPU All-Black DXGI Fallback (`#30`)**: Detects `S_OK` all-black DXGI frames (e.g., Intel HD 4400 Haswell) and falls back immediately to GDI `BitBlt` (2-frame latch + DXGI session release, `DIVE_WIN_CAPTURE_BACKEND=auto|gdi|dxgi`, SelfCheck decoded JPEG non-black verification).
- **Linux KDE Wayland Portal Persistence & First-Call Fix (`#23`)**: Runs interactive `PrepareCapture` (`45s` budget) outside `capMu` before `Displays()`, wires `PortalTokenStore` into `dive-broker`/`dive-runtime`/Diagnostics/SelfCheck, saves `restore_token` only after valid stream parsing, and recovers stale tokens on `SelectSources` & `Start`.
- **Linux KDE Wayland MCP Actions (`#28`)**: Explicitly enables controlled `wayland-desktop` pseudo-window dispatch only on Linux `linux-wayland-portal-pipewire`, keeping lockscreen/sensitive states, approval tiers, and `windowLock` fail-closed.
- **Opt-In RFC1918 LAN Plaintext HTTP (`#29`)**: Exposes default-OFF **Allow LAN HTTP (no TLS)** toggle in Control Center **Safety & Permissions** (8 locales) and completes keyless LAN HTTP across Decision, Grounding, STT/TTS, Classic primary/fallback planners, Realtime Custom, Tray/Onboarding readiness, and live-draft Test Connection.
- **Personal Instructions (`instructions.md`)**: Adds symlink/TOCTOU-hardened (`os.OpenRoot` + `os.SameFile`) user `instructions.md` with PEM/JWT/secret redaction, 2,000-char cap, prompt injection fence escaping, and an 8-locale Control Center **General** editor.
- **Dynamic Progress Step Extension, Smoother PostVerify, Closed-`stderr` Resilience & Win10 HUD Latch**: Bounded `+2` (max `+6`) Classic step extension on verified progress, `260ms` click settle & non-reversed scroll `SoftUnchanged` handling, Unix `SIGPIPE` + broken-pipe-safe `stderr` across all daemons, and deduplicated `SetContentProtection` latch.

## [v0.9.0] — Nordic Sculpted Ceramic Redesign
See [docs/releases/v0.9.0.md](docs/releases/v0.9.0.md) for full release notes.
- **Nordic Sculpted Ceramic & Klein Cobalt Design System (Light & Dark)**: Matte Danish limestone (`#ECEAE4`) / obsidian ceramic (`#12151C`) canvas, pearl-white / dark-slate ceramic surfaces (`#F8F7F4` / `#1B202B`) with cold-silver rim light, and Klein Cobalt (`#1B5CFF` / `#2563EB`) focus accent; all pairs meet WCAG AA contrast (`>= 4.5:1`).
- **3-State Compact Floating Island**: Idle calm ceramic capsule, Listening with real-time Klein Cobalt acoustic waveform & live tail preview, Executing with 2px cobalt glow border, live step badge (`Step N`), and instant Stop button.
- **Unified Expanded Task Panel (`460px`)**: Honest live step route (`In progress`, no fabricated total steps), Recent Tasks with one-click Replay & 0-LLM deterministic Undo (`SafetyBroker.UndoLastAction`), and a compact Safety Mode / Voice / All Settings footer.
- **3-Tab Control Center**: Consolidated from 7 tabs to **AI & Voice**, **Safety & Permissions**, and **General**, surfacing 1 prominent active AI platform card + Voice toggle + collapsible Advanced Settings (Role Routing, Local Engine, CLI Bridge, Key Vault).
- **3-Step Horizontal Onboarding**: Replaced the vertical gauge with a clean top horizontal route bar (`1 Permissions` → `2 Connect AI` → `3 Try one`) and 4 everyday one-tap chips across 8 locales.
- **12 Clean-Room Illustrations**: All 12 embedded illustrations redrawn in matte ceramic + Klein Cobalt (`Apache-2.0`); isolated `cmd/dive-approval` security palette preserved untouched.

## [v0.8.0] — Skylight VoiceSea, MOSS Platform & Live Cloud Model Discovery
- **VoiceSea Floating Island & Speech-to-Answer Bridge**: 3-layer RMS Bézier acoustic waves, live heard-tail echo, calm thinking sweep, and zero-jitter hold-to-talk.
- **First-Class MOSS Platform (`api.mosi.cn`)**: `Nex-N2.6` vision/planning, `MOSS-Transcribe-Diarize-Pro` STT, `MOSS-TTS-2.0-Flash-Preview` with 5 public voices and pure-Go 48kHz→24kHz PCM16 resampling.
- **Live Cloud `GET /v1/models` Discovery**: 8-locale capability badges and paste-key auto-platform detection.

## [v0.7.15] — Zero-LLM Web-App Routing, 4-in-1 Diagnostics & 8-Locale LIFO Undo
- Zero-LLM web-app URL routing (`Gmail`, `YouTube`, `GitHub`, `Notion`, `Figma`) with automatic `[open_app_not_found]` Planner recovery.
- 7-code zero-PII privacy pause reasons, honest vendor labels, 4-in-1 `Check my computer` (`Test Vision`, `Copy Summary`, `Practice Approval`), mic selector & 6s mic test, `SegmentCoalescer`, 8-locale LIFO `"Undo that"`, 2-step hover + `"Click it"`, and Windows 11 `SM_SWAPBUTTON` / `EcoQoS` / MPO hardening.

## [v0.7.14] — Linux Wayland Fractional Scaling (`#23`)
- Native pure-Go `zxdg_output_manager_v1` logical viewport discovery (`1.25x`/`1.5x`/`1.75x`), KDE/Portal `"Entire Workspace"` union stream authorization, fail-closed proportional scale fallback, and zero-queue macOS `arm64` signing & notarization.

## [v0.7.13] — Fail-Closed Config, SQLite Physical Erase & `llama.cpp` Hardening
- First-run `AI Auto` preselection on direct builds, fail-closed corrupt-config quarantine & read-only recovery, `PRAGMA secure_delete = ON` + WAL truncation physical erase, cross-platform `llama.cpp` multi-hop symlink materialization, HTTP `Range` resumable downloads, disk-space preflight, 120s startup timeout, and Classic planner transient retry.

## [v0.7.12] — 3-Layer Browser-Targeted `open_url` & Native Node 24 CI
- Explicit `Action.App` routing with foreground browser inheritance & `LastOpenedBrowser` memory, `One window only` URL scope lock, macOS `proc_pidpath` localization-immune window detection, HTTP `413` adaptive screenshot retry, and native `node24` GitHub Actions workflows.

## [v0.7.11] — Hybrid Voice Input Overhaul & Issue `#18` Reliability
- Hybrid Tap-to-Talk (`<300ms`) / Hold-to-Talk (`>=300ms`), 3-stage Preparing/Listening/Transcribing feedback, transparent idle WebSocket auto-reconnect, shared Planner alias normalization, non-locking `ErrObservationChanged` retry, macOS Stage Manager & Lockdown Mode hardening, and `220ms` click post-verification circuit-breaker.

## [v0.7.10] — Full-Duplex Voice Guard, Window Lock, MCP Observe-First & SenseVoice-Small
- Full-duplex voice 4-piece guard, 9-line directional scroll verification, `One window only` scope lock (`ipc.MsgSetWindowLock`), chunked typing physical-key yield, Windows `GetWindowBand` UAC yield, MCP `divemakeup_observe` + cooldown fallback + Cost HUD, and offline `SenseVoice-Small int8` (~166 MB) STT.

## [v0.7.9] — 4-Mode Safety, 60fps AI Cursor Companion & OpenCode Go (`#16` / `#17` / `#18`)
- 4-mode Operation Safety (`Full Auto`, `AI Auto`, `Ask First`, `Read-Only`) with inline switchers, 60fps mouse-following AI cursor companion, Windows 11 MSIX & multi-instance `--mcp-stdio` pool isolation, OpenCode Go preset with reasoning-model compatibility, and macOS post-approval focus recovery.

## [v0.7.6 – v0.7.8] — 10x Execution Engine, FluidCursor & Direct-Build Auto Defaults
- Broker-audited `open_url` / `open_app`, micro-batches (`actions[1..4]`), Top-40 AX control index, FluidCursor 2D comet motion, `<30ms` 8-locale stop-by-voice, `<250ms` 0-token micro-commands, macOS `excludingApplications` & `UCKeyTranslate`, and native pure-Go Linux Wayland/X11 execution preview.

## [v0.7.0 – v0.7.5] — Floating Island, 10-Platform Vault, Native Linux M1 Capture & Action Cursor
- Floating Island (`260×44` + `44×44` MiniOrb), 10-platform OS Keychain Vault, read-only CLI subscription bridges (`!mas && !msstore`), Windows 11 true transparency, native Linux M1 Wayland/X11 capture (`#14`), and Logo-Echoing AI Action Cursor.

## [v0.6.0] — Desktop Skills Ecosystem & Dual-Store Readiness
- 13 official Apache-2.0, read-only (`guide_only`), Ed25519-signed Desktop Skills at [`dive.makeup/skills`](https://dive.makeup/skills), `agentskills.io` `SKILL.md` compatibility, Record a Skill, cloud AI consent gate, and Mac App Store (`0-SPI`) / Microsoft Store (`WACK 24/24`) channel packaging.

## [v0.2.0 – v0.5.3] — Clean-Room Foundation & Multi-Process Architecture
- Multi-process isolation (`ADR-0001`–`0006`), Zero-MyGo core (`CGO_ENABLED=0` across 6 targets), 4-Tier Model Studio, 5-Backend Local Engine (`Built-in` / `Ollama` / `LM Studio` / `AMD Lemonade` / `Apple oMLX`), S01–S32 safety matrix, and MCP 2.0 server.
