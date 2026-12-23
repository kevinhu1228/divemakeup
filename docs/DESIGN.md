# Dive Makeup Design System (`Nordic Sculpted Ceramic · v0.9.0`)

## 1. Direction

Dive Makeup is an everyday desktop AI companion built on **MyGo v1.0 Native GPU UI**. v0.9.0 introduces the **Nordic Sculpted Ceramic & Klein Cobalt** design system (inspired by Bang & Olufsen tactile ceramic hardware and minimalist Scandinavian industrial craft):

| Surface | Material | Why |
| --- | --- | --- |
| Illustrations (`internal/ui/assets`) | **Nordic Matte Sculpted Ceramic art** | Tactile pearl-white ceramic, brushed anodized silver & Klein Cobalt accents, consistent blue Dive mascot on both Light & Dark |
| Compact Floating Island (`LiveBar`) | **Sculpted Ceramic Capsule** with brushed-silver inset rim & luminous **2px Klein Cobalt glow ring** when executing | Calm & unobtrusive while idle; unmistakably live while listening or operating |
| Unified Task Panel (`QuickInput`) | **460px Sculpted Ceramic Sheet** | Honest live step route (left Klein Cobalt vertical bar, zero fake total steps) + recent tasks (Replay/Undo) + compact Safety/Voice bar |
| Control Center (`920×620`) | **Matte Limestone / Obsidian Ceramic** with elevated sculpted ceramic active tabs & 1px hairlines | Consolidates 7 tabs into 3 clear everyday sections (`AI 与语音`, `安全与权限`, `通用`), hiding multi-role/CLI/local-engine complexity one disclosure down |
| Onboarding (`680×600`) | **3-Step Horizontal Route Bar** + sculpted everyday quick-try chips | Zero scrollbar on `680×600`; Step 3「试一句」offers 4 relatable everyday chips (`整理桌面截图`, `查周末高铁票`, `记明天 10 点开会`, `切换深色模式`) |

The brand character **Dive** remains a friendly round blue mascot whose expression follows live session state (`OrbIdle` stays calm blue even when ExecMode is enabled and idle; `OrbExec` activates only during active execution).

## 2. Principles

- **Say it, watch it happen.** Everyday language first; model routing, CLI bridges, local runtimes, and key vaults stay cleanly behind one disclosure toggle.
- **Honest live progress.** Show only real completed steps + the currently executing step with step numeral (`第 N 步`) and instant Stop — never fabricate total step counts.
- **Tactile sculpted clarity.** Ceramic cards carry a crisp top-edge brushed-silver inset rim (`shadowCeramicRim`) and soft elevation (`shadowCard`). Klein Cobalt (`#1B5CFF` / `#2563EB`) marks active interaction and live execution.
- **Motion with restraint.** 160ms ease-out state transitions and 260ms gentle page entrance (`fade + 6px rise`); all wave/orb animations degrade cleanly to static indicators under OS or in-app Reduce Motion.

## 3. Tokens (`internal/ui/theme.go`)

| Token | Light (Danish Limestone Ceramic) | Dark (Obsidian Ceramic) | Role |
| --- | --- | --- | --- |
| `Canvas` | `#ECEAE4` | `#12151C` | Window canvas |
| `Sidebar` | `#E6E3DC` | `#0E1117` | Control Center 3-tab sidebar & Onboarding route bar |
| `Surface` | `#F8F7F4` | `#1B202B` | Sculpted ceramic cards & inputs |
| `SurfaceSubtle` | `#EFECE6` | `#222836` | Recessed pills, segmented tracks, icon tiles |
| `Border` | `#D3CFC6` | `#2E3646` | 1px hairlines |
| `CeramicRim` | `rgba(255,255,255,0.92)` | `rgba(255,255,255,0.09)` | Top-edge brushed-silver inset rim light |
| `InkPrimary` / `InkSecondary` / `InkMuted` | `#141821` / `#3F4654` / `#565E6E` | `#F2F4F8` / `#C4CBD8` / `#9AA4B6` | WCAG AA ≥ 5.09:1 in Light & ≥ 5.17:1 in Dark |
| `Accent` / `Signal` | `#1B5CFF` (`#FFFFFF` ink, 5.22:1) | `#2563EB` (`#FFFFFF` ink, 5.17:1) | Primary actions, active executing island ring, active route step |
| `AccentSoft` / `AccentInk` | `#E4ECFF` / `#1243C4` | `rgba(59,130,246,0.20)` / `#93BBFF` | Soft active step fill, badges, icon tiles |
| `Status OK / Warn / Danger` | `#0F6B3E` / `#8A4B00` / `#B42318` | `#5BD69A` / `#FFC14D` / `#FF8A80` | Always paired with text & dot |

## 4. Surfaces

1. **Compact Floating Island (`livebar.go` + `voice_sea.go`)**:
   - Idle: calm sculpted ceramic pill with Dive orb, `"说一句话，让我来做"`, and monochrome/cobalt mic button.
   - Listening: live `heardTail` transcript + flowing Klein Cobalt acoustic waveform (`voice_sea.go`).
   - Executing: luminous 2px Klein Cobalt border + soft cobalt outer halo (`shadowCobaltGlow`), live step summary, `第 N 步` cobalt pill, and tactile Stop button.
2. **Unified Task Panel (`quickinput.go`, `460px`)**: Top command bar + `"正在进行"` honest live step list (Klein Cobalt left accent bar on current step) + `"最近任务"` (Replay / Undo) + compact Safety Mode / Voice / All Settings footer.
3. **3-Tab Control Center (`settings.go`, `920×620`)**:
   - `AI 与语音`: 1 prominent active AI platform card (`正在使用 · 已连接` + `更换`), simple Voice toggle, and collapsible `高级设置（分角色模型、本地引擎、CLI 桥接、密钥库）`.
   - `安全与权限`: 4-tier Safety Mode, Single-Window lock, OS permissions & visual monitor selector, Privacy & Budget.
   - `通用`: Language, Theme, Hotkeys, Tray/Dock, Launch at Login, Desktop Skills, Practice & Replay, About & Diagnostics.
4. **3-Step Horizontal Onboarding (`onboarding.go`, `680×600`)**: Horizontal route strip (`1 授权` → `2 连接 AI` → `3 试一句`), zero scrollbar; Step 3 offers 4 relatable everyday chips wired directly to prefill & launch the Task Panel.
5. **Isolated Approval (`cmd/dive-approval`)**: Intentionally preserves its distinct dark "security slate + amber" identity so overlays can never spoof it.

## 5. Assets (`internal/ui/assets`)

12 Clean-Room Nordic Sculpted Ceramic illustrations (`onb-*`, `empty-*`, `sb-*`, Apache-2.0, full-RGBA PNG with real alpha transparency) plus crisp monochrome vector SVG navigation icons (`assets.go`). Decoded lazily and never load-bearing for any control or safety path.

## 6. Accessibility, Motion & Security Invariants

- All Light & Dark token pairs verified ≥ 4.5:1 WCAG AA via `TestDesignTokensWCAGContrastAndMinFontSize` and `TestVoiceSeaInkContrast`.
- Transparent floating windows verified `A == 0` at corner pixels via `TestTransparentWindowsEmitTrueZeroAlphaAndIdleOverlayHidden`.
- Full 8-language coverage (`zh`, `zh-TW`, `en`, `ja`, `ko`, `de`, `es`, `fr`) enforced by `TestI18nGate_*` and `TestV090_All8LocalesDictionaryCompleteAndNoEnglishLeaks`.
- All `AGENTS.md` boundaries (Zero-MyGo core, M1 read-only AST gates, `SetContentProtection(true)` + capture exclusion, UI main-thread Signal writes, isolated `cmd/dive-approval`) remain intact.
