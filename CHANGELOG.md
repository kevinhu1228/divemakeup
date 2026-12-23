# Changelog

All notable changes to **Dive Makeup** are documented in this file.
All Dive Makeup releases (including `v0.7.8`–`v0.7.14`, retroactively re-licensed by the copyright holder) are licensed under **Apache-2.0**.

## [v0.7.14] — 2026-12-23

### Linux Wayland Fractional Scaling & Multi-Monitor Portal Hardening (`#23`)
- **Pure-Go `zxdg_output_manager_v1` (`xdg-output-unstable-v1`) fractional HiDPI geometry**: Both `enumerateWaylandOutputs` (`internal/platform/observe`) and `waylandVirtualBackend` (`internal/executor`) now bind `zxdg_output_manager_v1` alongside `wl_output` in a single atomic `wl_display.sync` roundtrip (with all-or-nothing batch consistency fallback), reading true compositor `logical_position` and `logical_size` (`1536x864` and `2048x1152` at `1.25x` on KDE Plasma / KWin, GNOME Mutter, Sway, Hyprland, and Niri) instead of dividing by `wl_output`'s integer-ceiling `scale=2`. Aligns `--doctor`, ScreenCast stream mapping, and `zwlr_virtual_pointer_v1.motion_absolute` extents end-to-end.
- **KDE / Portal `"Entire Workspace"` union stream mapping & composite privacy authorization**: Single-stream combined desktop captures matching the multi-monitor union bounding box (such as `3584x1152` across `1536x864 + 2048x1152`) now map to composite display `ID: "workspace"` (`CompositeMemberCSV: "0,1"`). `SelectAuthorizedDisplays` permits composite workspace captures under unrestricted `ShareFollowActive` (`--mcp-stdio` / default) and full-member `ShareExplicitDisplays`, while strictly failing closed under single-monitor `SharePinnedDisplay` or partial display authorization so unshared monitors never leak.
- **Fail-closed proportional fractional fallback & zero-queue macOS `arm64` notarization**: Enforces `scale >= 1.0` and Wayland integer-ceiling `wl_output.scale` bounds across all proportional fallback candidates (disambiguating equal-aspect `16:9` multi-monitor setups without `xdg_output`), includes `CompositeMemberCSV` in `DisplayRevision` topology hashing, and moves `darwin/arm64` Developer ID signing & Apple notarization onto `macos-15-intel` to eliminate `macos-15` runner queue timeouts.

## [v0.7.13] — 2026-12-22

### First-Run UX, Models & Keys, Replay & Language Polish
- **Direct-install `AI Auto` preselection with honest copy**: Welcome onboarding preselects **"Do it for me"** (`HelpModeOperate`, placed on the left primary card) on direct installs while App Store builds remain read-only (`HelpModeGuide`). Clicking **"Just show me"** switches cleanly to read-only and hides Accessibility / Input Monitoring rows. `ExecCardDesc` across all 8 locales honestly states that direct installs start in `AI Auto` mode.
- **Friendly "No AI connected" guard in both Read-Only & `AI Auto` modes**: `submitActivePromptWithOrigin` checks `aiNotConnected()` before dispatching controlled execution, so a fresh install with unconfigured `ProviderMock` (no Planner, no CLI Bridge) shows the **"No AI connected"** (`Connect AI` / `Open practice`) card instead of silently failing or answering with canned practice text.
- **De-jargoned Models & Keys, Replay & General settings**: Adds an explicit right-aligned `Required` / `必填` warning badge on the primary model rail row when unconfigured, separates `ShowMorePlannerPresets` from `ShowMoreCustomPresets`, ships the 2-pane clickable Replay timeline and single-row language selector, and fixes the stale-closure bug in the General language dropdown (`system` -> `zh-CN` -> `system` when the OS locale is already Chinese).
- **Accurate Safety, Access & Corrupt-Config Recovery Notice**: Safety describes the mode actually in use, Access names every missing permission, and recovering a damaged `config.json` surfaces a localized non-blocking read-only protection banner across all 8 languages.

### Safety, Privacy & Local Engine Hardening
- **Fail-closed corrupt `config.json` recovery & non-security unknown-field tolerance**: Damaged configs are quarantined and replaced with a read-only (`standard` approval tier) config; the running broker keeps its current mode if the file disappears. Non-security unknown fields are tolerated safely for forward compatibility while inline secrets and invalid security fields remain strictly rejected.
- **Physical SQLite & WAL erase on data clear**: Clearing history, notes, memory, or logs removes text from `dive.db` and its WAL (including residual bytes from earlier versions) via `VACUUM` / checkpointing with `PRAGMA secure_delete = ON` on every connection.
- **Cross-platform `llama.cpp` Lite packaging & resilient local startup**: Linux and macOS extraction materializes multi-hop archive symlinks (such as `libllama.so.1`) as regular files, performs in-place SONAME repair and `--version` self-heal for already-downloaded engines, adds HTTP `Range` resumable downloads and disk-space preflight checks (with localized `local_disk_full` errors across all 8 locales), and extends local engine startup timeout to `120s` (UI request timeout `130s`).
- **Classic Planner retry, `webTaint` reset & CI SHA pinning**: Adds transient retry support via `Fallback.MaxRetries` in the Classic planner, resets per-task `RoleLauncher` `webTaint` while preserving single-window lock enforcement, and pins native `node24` GitHub Actions workflows to full 40-char commit SHAs.

## [v0.7.12] — 2026-12-22

### 3-Layer Browser-Targeted `open_url` Routing & Safety Boundaries
- **Explicit `Action.App` + Lock-Verified Foreground Inheritance (`1 A`) + Compound 0-Token Micro-Commands**: Resolves cross-browser redirects (e.g., *"open Safari, then open google.com"* launching default Chrome) across Planner (HTTP + CLI Bridge), MCP `divemakeup_propose_action`, and full-string anchored `^...$` micro-commands (rejecting trailing multi-step clauses and localizing completion summaries across all 8 UI languages). Priority: explicit `Action.App` / negation-aware unique positive browser clause (propagating `Action.DisableBrowserInheritance` across `SafetyBroker` on negated or ambiguous multi-browser prompts) → `SafetyBroker` lock-verified foreground browser → post-verified `LastOpenedBrowser` task memory (`CheckpointState`, allowlisted on `ValidateForResume`) → OS default browser.
- **`One window only` (`windowLock`) `open_url` Scope Enforcement**: Blocks `ActionOpenURL` with `ErrWindowLockActionOutsideScope` alongside `open_app` when single-window lock is enabled, because OS-level `open_url` cannot guarantee opening inside the pinned `WindowID`.
- **Known-Browser Allowlist, Trusted Executable Resolution & Zero-Quote URL Hardening**: `ValidateOpenURLTarget` rejects raw `"` and `\` (preserving `%22`). macOS enforces `/usr/bin/open -b <AuthoritativeBundleID>`; Windows resolves only `HKLM\...\App Paths` and fixed system paths (blocking `HKCU`, `LookPath`, and reparse points); Linux launches asynchronously from trusted system prefixes with `EvalSymlinks` validation. `risk_policy.go` validates non-empty `Action.App` in both `FullAuto` and standard paths, escalating cross-app `open_url` under `Standard`/`Strict` + `webTainted`.

### Cross-Platform Perception, Planner Resilience & Native Node 24 CI
- **macOS `proc_pidpath` + `CFBundleIdentifier` Localization-Immune Window Detection**: Read-only `proc_pidpath` (cached per `(pid, startNano)`, `NSRunLoop`-free, zero private SPIs) resolves bundle IDs from trusted system application roots reliably on Chinese/German/Japanese/etc. macOS locales; Linux X11 and Windows verify trusted executable roots against `WM_CLASS` and `/tmp` binary spoofing.
- **HTTP `413 Payload Too Large` Adaptive Screenshot Retry & Post-`open_app` Self-Exclusion Recovery**: Single bounded pure-Go same-dimension JPEG quality/smoothing compression retry across `OpenAICompatPlanner`, `AnthropicCompatPlanner`, and `OpenAIResponsesPlanner` (preserving exact 1:1 desktop & AX coordinates and carrying shrunk payloads across `400/422` compatibility retries), plus `ExclusionHealthMachine` re-verification unblocking after transient navigation-settle poll deadlines.
- **Native `node24` GitHub Actions & Gate 0 Structured YAML AST Check**: All 4 workflows upgraded to native `node24` majors (`actions/checkout@v7`, `actions/setup-go@v7`, `actions/upload-artifact@v7`, `actions/download-artifact@v8`), `release.yml` `publish-release` checks out the tag and reads `docs/releases/${TAG}.md` verbatim (strict `..` rejection, fail-closed missing-file guard for stable tags), and `scripts/check_gates.sh` Gate 0 enforces native `node24` minimums via a self-tested Python YAML AST validator.

## [v0.7.11]

### Voice Input & Realtime Reconnect Overhaul
- **Hybrid Tap-to-Talk + Hold-to-Talk on `LiveBar`**: A quick click (`<300ms`) latches continuous listening that survives window focus switches for point-and-speak workflows (guarded by the `MaxTogglePTTDurationSec` 45s safety watchdog and silence VAD), while holding (`>=300ms`) preserves classic release-to-send push-to-talk.
- **Persistent Voice Button in Controlled Execution Idle State**: Removed the busy-lock bug that hid the `[🎤]` button after connecting in Controlled Execution mode. Idle state always shows blue `[🎤]`; preparing/listening shows a pulsing recording button; transcribing/thinking/executing shows `[■]` Stop.
- **Explicit 3-Stage Voice Feedback**: Added localized **Preparing Voice → Live Waveform Listening → Transcribing** feedback across all 8 languages so the listening earcon and waveform only start once the microphone hardware is truly ready—eliminating leading-word clipping and post-speech silent gaps.
- **Silent Idle WebSocket Retirement & Transparent On-Demand Auto-Reconnect**: Cloud realtime providers (Qwen Omni Realtime, OpenAI Realtime, Gemini Live, Doubao) now cleanly clear dead engines on disconnect, retire idle sockets silently without flashing a red disconnect card, and transparently reconnect on the next `[🎤]` tap or hotkey.
- **Control Center Draft Sync & Error Classification Fix**: Retrying from the floating bar automatically validates and saves unsaved Control Center model/key drafts first; `IssueCaptureTransientBusy` is strictly separated from `IssueNetworkDisconnected` so transient screen changes never masquerade as network drops.
- **Alibaba Cloud Bailian / Qwen Key Fallback**: Safe same-vendor fallback between `SecretKeyQwenAPIKey` and `SecretKeyBailianAPIKey` restricted strictly to official DashScope endpoints.

### Browser & Multi-Model Planner Reliability (Issue `#18`)
- **Shared HTTP + CLI Bridge Alias Normalization & Atomic Micro-Batch Pre-Validation**: Normalizes missing `text` fields from string `url`/`href`/`app`/`app_name`/`target`/`value` aliases across OpenAI/Anthropic/Responses HTTP planners and `cli_bridge_planner` with strict `ValidateOpenURLTarget` / `ValidateOpenAppTarget` enforcement on raw un-trimmed targets. Pre-validates the entire micro-batch before touching `SafetyBroker` and performs up to 2 zero-screenshot inline schema-repair retries.
- **Bounded Non-Locking `ErrObservationChanged` Retry**: `Observer` releases `capMu` and retries transient capture changes with `60ms -> 110ms -> 160ms` backoff while short-circuiting immediately on privacy blocks (`ErrCaptureBlockedSensitive`) and respecting `ctx.Done()` / `Close()`. Also fixes `coldRetryUsed` consumption ordering.
- **macOS Stage Manager Shell-Layer Filtering & Minimal-Privilege Desktop Launch**: Filters `WindowManager` / `Dock` shell layers when electing `ActiveWindow`, falls back to `WindowIdentity{WindowID: "desktop", PID: 0}` when no user window is frontmost, allows only non-pointer launch actions (`ActionOpenApp`, `ActionOpenURL`, global launch hotkeys) on `"desktop"` in `SafetyBroker` (all pointer actions remain fail-closed), and waits for 2 consecutive matching `WindowID` + `Bounds` samples (`±1pt`) on navigation settle.
- **macOS Lockdown Mode `AXFrontmost` Fallback & Read-Only Diagnostic**: Falls back once to `AXUIElementSetAttributeValue(axApp, "AXFrontmost", kCFBooleanTrue)` when `activateWithOptions` stalls for `240ms`, and surfaces a read-only `LDMGlobalEnabled` Lockdown Mode diagnostic in row 3 of the 5-row **Check my computer** self-check across all 8 locales.
- **`220ms` Async Click Post-Verification & Anti-Repeat Circuit-Breaker**: Ordinary non-L3 pointer clicks (`click`/`double_click`/`right_click`) re-sample once after `220ms` before flagging unchanged screen; introduces soft-unchanged continuation (`OutcomeSubmittedUnverifiedContinued`) with a strong anti-repeat coordinate prompt and triggers `RunPausedUnchangedScreen` if the next step also shows no change.

### CI Stability
- Eliminated race/timing flakiness in `internal/launcher/orchestrator_test.go` and `internal/ui/step6a_test.go`.

## [v0.7.10]

- **Full-Duplex Voice 4-Piece Guard**: Speculative audio/transcript gating until action verification, `0.15` backchannel audio ducking vs `<15ms` standalone `"Stop"`, echo-discard watchdog preservation, and non-destructive CJK mid-task revision.
- **9-Line Directional Scroll Pixel Verification & 120ms Anti-Stale Frame Guard**: Pixel correlation catches reversed scroll, page-boundary zero-shift, and cursor-blink false positives across Retina and rotated displays.
- **`One window only` Scope Lock & 5-Row `Check my computer` Self-Diagnostics**: `ipc.MsgSetWindowLock` pins actions to the active window (sanitized `locked_app_label`) with 5-row green-light health checks.
- **Chunked Typing Physical-Key Yield & Windows `GetWindowBand` UAC Yield**: Per-16-UTF16-unit takeover checks (`DispatchedRunes`, `ProgressUnconfirmed` anti-replay) and elevated/UAC prompt yield.
- **MCP Observe-First (`divemakeup_observe` + `observe: true`), Antigravity Host Preset, Cooldown Fallback, Cost HUD & OpenAI `Priority` Tier**: Single-use 30s `SafetyBroker` observation tokens, `--print-mcp-config --mcp-host antigravity`, exponential cooldown fallback on `429`/5xx, and nanodollar Cost HUD.
- **`SenseVoice-Small int8` (~166 MB) Offline Speech**: Zero-idle-RAM `sherpa-onnx` `v2.0.4` (`Apache-2.0`) + `SenseVoiceSmall` (`FunASR Model License`) over 256-bit Bearer-authenticated loopback `/v1/audio/transcriptions` (Direct builds only).

## [v0.7.9]

- **4-Mode Operation Safety & Inline Switchers**: Added VM-oriented `Full Auto` (`full_auto`), friction-free `AI Auto` (`relaxed_safe`), and 1-click 4-mode selectors on Floating Bar Settings and `dive-approval`.
- **60fps Mouse-Following AI Cursor Companion**: Glowing arrow + 2D FluidCursor comet ribbon + live phase pill with `28ms` fast-step polling and `0%` idle load.
- **Windows 11 MSIX & Multi-Instance `--mcp-stdio` Pool Hardening (`#16`)**, **OpenCode Go Preset & Reasoning-Model Compatibility (`#17`)**, and **macOS Post-Approval Focus Recovery & Patch Tolerance (`#18`)**.

## Earlier Releases (`v0.2.0` – `v0.7.8`)

See [`docs/ROADMAP.md`](docs/ROADMAP.md) and [GitHub Releases](https://github.com/web-casa/divemakeup/releases) for full notes on `v0.7.8` (merges `v0.7.7`), `v0.7.6`, `v0.7.5`, `v0.7.4`, `v0.7.3`, `v0.7.1`–`v0.7.2`, `v0.7.0`, and `v0.2.0`–`v0.6.0`.
