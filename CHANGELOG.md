# Changelog

All notable changes to **Dive Makeup** are documented here. Release binaries and `SHA256SUMS.txt` are published exclusively on [GitHub Releases](https://github.com/web-casa/divemakeup/releases).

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
