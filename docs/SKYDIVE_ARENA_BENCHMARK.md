# Dive Makeup `Skydive-Arena` Real-OS Benchmark

**English** · [简体中文](./SKYDIVE_ARENA_BENCHMARK.zh-CN.md)

<p align="center">
  <img src="./assets/readme/en/benchmark.svg" width="100%" alt="Dive Makeup v0.9.3 Skydive-Arena Real-OS Benchmark Chart (Windows 11 Core 5)" />
</p>

> [!IMPORTANT]
> **Headline Result**: On real black-box **Windows 11 LTSC 2024 (`26100.1742`)** desktop execution with **zero DOM/CDP injection**, Dive Makeup `v0.9.3` improved its **Core 5** mean score on upstream [`MiG-NJU/MiniSkydive`](https://github.com/MiG-NJU/MiniSkydive) `Skydive-Arena` (`ff8065f836a608f6b2405676f773433ead688309`) from **`20.00`** (`single_turn` baseline) to **`443.00`** (`GLM-5.4`, **`22.15×`** gain) and **`416.60`** peak / **`342.10`** 2-round mean (`DeepSeek-V4.1-Flash`), surpassing the paper's real-time CUA references **`Open-Skydive` (`292.00`)** and **`Freefall` (`335.20`)** on the Core 5 subset while maintaining **`53.7%–67.8%`** live server KV-cache hit rates.

---

## 1. Black-Box Real-OS Evaluation Protocol

Unlike browser-scripted benchmarks that read DOM trees or invoke Chrome DevTools Protocol (CDP) selectors, every Dive Makeup score in this report is collected through the **exact same multi-process security boundary shipped to users**:

| Dimension | Specification |
| :--- | :--- |
| **Upstream Benchmark** | `MiG-NJU/MiniSkydive` `skydive-arena` @ `ff8065f836a608f6b2405676f773433ead688309` (`2026-12-23`, export schemas `0.4`/`0.5` & `A1-cups v1.1`) |
| **Target OS VMs** | Isolated **Windows 11 LTSC 2024 (`26100.1742`)** desktop VM (primary) & **Debian 13 (X11)** desktop VM (cross-OS check) |
| **Observation Channel** | Pure OS screen capture (`DXGI` on Windows, `X11` on Linux) + optional OS accessibility metadata — **zero DOM, JS, or CDP injection** |
| **Action Channel** | Native OS input (`SendInput` + `WH_MOUSE_LL` / `WH_KEYBOARD_LL` takeover watcher on Windows) fenced behind `SafetyBroker` + HMAC-SHA256 IPC |
| **Task Subset** | **Core 5** (`A1 cups`, `C2 studio`, `D1 courier`, `D2 festival`, `E2 desk`) evaluated via `tools/dive-eval` |
| **Budgets (`Sys12`)** | `max_steps=30`, `task_timeout=240s`, `max_images_per_task=64` (`32 MiB`), `max_in_prefix_images=2`, `conversation_mode=prefix_cache`, `reflect_mode=smart`, `approval_tier=full_auto` |
| **Earlier Budgets** | `Ext24`: `max_steps=24`, `task_timeout=210s`, `16 frames / 8 MiB` · `f189e9c`/`c2a9832`/`80cd592`: `max_steps=16`, `6 frames / 2 MiB` |
| **Browser** | Chromium-based browser (`Chrome_RenderWidgetHostHWND` viewport; Microsoft Edge on Windows 11, Chromium on Debian 13) |
| **Privacy & Hygiene** | No third-party Arena assets are vendored in this repo (`internal/eval/arena/manifest.go`); all reports pass `arena.RedactSecrets` with zero secret leakage |

### Honest Capability Matrix (Why Core 5?)

In `internal/eval/arena/capabilities.go`, Dive Makeup explicitly classifies all 13 canonical tasks rather than over-claiming audio-loopback support:

- **`supported` (3 tasks)**: `D1 courier`, `D2 festival`, `E2 desk` — discrete GUI planning, long-horizon working memory, and Univer Sheets editing.
- **`partial` (2 tasks)**: `A1 cups` (fast occlusion tracking constrained by discrete `0.1–0.5 Hz` polling) and `C2 studio` (discrete clicks/drags supported; spoken mid-plan changes require live audio mode).
- **`unsupported` (8 tasks)**: `A2 penguin`, `B1 that`, `B2 chorus`, `B3 foley`, `C1 stop`, `E1 duet`, `E3 mask`, `E4 robot` — require continuous sub-second freehand/3D control or system audio loopback (`KindSystem`), which **AST Gate 2d** intentionally forbids in-process.

---

## 2. Complete Multi-Model & Multi-Revision Scoreboard

### 2.1 `Sys12` Multi-Model Leaderboard (Windows 11, `fc6d05d`, `max_steps=30`, `240s`)

All cloud runs in `Sys12` routed through an OpenCode Go-compatible API gateway, and the Gemini run used the local CLI subscription bridge (`agy-cli`).

| Rank | Model & Channel | `A1 cups` | `C2 studio` | `D1 courier` | `D2 festival` | `E2 desk` | Total / 5,000 | **Core 5 Mean** | KV-Cache Hit Rate | Step Latency P50 / P95 |
| :---: | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **1** | **`GLM-5.4`** (OpenCode Go) | **`156`** | **`796`** (`pass`) | `800` | **`80`** | `383` | **`2,215`** | **`443.00`** | `53.66%` (`430,144 / 801,621`) | `6,508.6 / 13,780.3 ms` |
| **2** | **`DeepSeek-V4.1-Flash` R2** (OpenCode Go) | `150` | **`839`** (`pass`) | **`850`** | `27` | `217` | **`2,083`** | **`416.60`** | `61.13%` (`276,608 / 452,527`) | `5,822.8 / 17,756.7 ms` |
| — | *`DeepSeek-V4.1-Flash` 2-round mean* | *`97.5`* | *`726.0`* | *`450.0`* | *`53.5`* | *`383.5`* | *`1,710.5`* | **`342.10`** | *`60.15%`* | *`5,827.9 ms` (P50)* |
| **3** | **`MiniMax-M4`** (OpenCode Go) | `0` | `583` | `800` | **`80`** | `133` | `1,596` | **`319.20`** | **`67.82%`** (`514,740 / 758,986`) | `8,228.1 / 17,121.7 ms` |
| **4** | **`DeepSeek-V4.1-Flash` R1** (OpenCode Go) | `45` | `613` | `50` | **`80`** | **`550`** | `1,338` | `267.60` | `59.36%` (`315,136 / 530,894`) | `5,833.0 / 20,414.4 ms` |
| **5** | **`Gemini Helium (High)`** (`agy-cli` bridge) | `105` | `138` | `0` | `0` | `217` | `460` | `92.00` | `59.72%` (`436,561 / 731,029`) | `14,445.0 / 31,215.0 ms` |

### 2.2 Cross-Revision Progression (Windows 11)

| Stage (Git SHA) | Model / Config | `A1 cups` | `C2 studio` | `D1 courier` | `D2 festival` | `E2 desk` | **Core 5 Mean** | Gain vs `20.00` | KV-Cache Hit |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| Baseline (`f189e9c`) | `deepseek-flash` · `single_turn + off` | `0` | `0` | `50` | `0` | `50` | `20.00` | `1.00×` | — |
| `v0.9.3` (`f189e9c`) | `deepseek-flash` · `prefix_cache` (`6f / 2 MiB`) | `0` | `275` | `50` | `0` | **`550`** | `175.00` | `8.75×` | **`85.36%`** |
| `Boost-v1` (`c2a9832`) | `deepseek-flash` · `max_img=3 + Anchor` *(regression)* | `0` | `0` / `138`* | `0` | `0` | `50` | `10.00` / `37.60`* | — | `84.92%` |
| `Boost-v2` (`80cd592`) | `deepseek-flash` · `max_img=2` restored | `0` | `138` | `0` | `0` | `467` | `121.00` | `6.05×` | `83.03%` |
| `Ext24` R1 (`ebea7f9`) | `deepseek-flash` · `16f / 8 MiB, 24 steps` | `0` | `613` | `100` | **`80`** | **`550`** | `268.60` | `13.43×` | `77.33%` |
| `Ext24` R2 (`ebea7f9`) | `deepseek-flash` · `16f / 8 MiB, 24 steps` | `0` | `750` | `100` | **`80`** | **`550`** | `296.00` | `14.80×` | `78.12%` |
| `Ext24` 2-round mean | `deepseek-flash` · `16f / 8 MiB, 24 steps` | `0` | `681.5` | `100` | `80` | `550` | `282.30` | `14.12×` | `77.73%` |
| `Sys12` (`fc6d05d`) | `deepseek-v4.1-flash` · 2-round mean | `97.5` | `726.0` | `450.0` | `53.5` | `383.5` | `342.10` | `17.11×` | `60.15%` |
| `Sys12` (`fc6d05d`) | `deepseek-v4.1-flash` · R2 peak | `150` | **`839`** (`pass`) | **`850`** | `27` | `217` | `416.60` | `20.83×` | `61.13%` |
| **`Sys12` (`fc6d05d`)** | **`GLM-5.4` · champion** | **`156`** | `796` (`pass`) | `800` | **`80`** | `383` | **`443.00`** | **`22.15×`** | `53.66%` |

*\*In `Boost-v1`, `C2 studio` rendered `138/1000` on screen at `100.0s`, while the export JSON recorded `0` because the early harness wait window was `75s` (raised to `115s` in `Boost-v2`). `Boost-v1` exposed why anchoring frame 1 (a static Start cover page) with `MaxInPrefixImages=3` bloated prompts by `+40%–85%` and slowed P50 latency `4.36×`.*

### 2.3 Additional Cross-OS & Model Runs (`Qwen3-VL-Plus` & `Gemini Helium`)

| OS VM | Stage | Model | `A1 cups` | `C2 studio` | `D1 courier` | `D2 festival` | `E2 desk` | **Core 5 Mean** | KV-Cache Hit |
| :--- | :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **Debian 13 (X11)** | Baseline (`f189e9c`) | `deepseek-flash` | `0` | `138` | `100` | `0` | `50` | `57.60` | — |
| **Debian 13 (X11)** | `v0.9.3` (`f189e9c`) | `deepseek-flash` | `0` | `138` | `100` | `0` | `133` | `74.20` | `84.04%` |
| **Debian 13 (X11)** | Baseline (`f189e9c`) | `qwen3-vl-plus` | `0` | `0` | `0` | `80` | `217` | `59.40` | — |
| **Debian 13 (X11)** | `v0.9.3` (`f189e9c`) | `qwen3-vl-plus` | `0` | `138` | **`800`** | `0` | `50` | **`197.60`** | `29.16%` |
| **Windows 11** | `Ext24` (`ebea7f9`) | `qwen3-vl-plus` | `0` | `363` | `267` | `53` | `133` | `163.20` (`4/5` > 0) | `47.75%` |
| **Windows 11** | Baseline (`f189e9c`) | `gemini-helium-low` | `0` | `138` | `0` | `80` | `50` | `53.60` | — |
| **Windows 11** | `v0.9.3` (`f189e9c`) | `gemini-helium-low` | `0` | `138` | `0` | `80` | `217` | `87.00` | `100%` (hot ACP) |
| **Windows 11** | `Sys12` (`fc6d05d`) | `gemini-helium-high` | `105` | `138` | `0` | `0` | `217` | `92.00` | `59.72%` |

---

## 3. Transparent Comparison vs. `arXiv:2612.35593` Paper Baselines

To prevent apples-to-oranges comparisons, we report **both** the exact Core 5 subset mean (same 5 tasks we ran) and the upstream 13-task overall average from `MiG-NJU/MiniSkydive` (`ff8065f`, `arXiv:2612.35593`):

| System / Model | Input Modality | `A1 cups` | `C2 studio` | `D1 courier` | `D2 festival` | `E2 desk` | **Core 5 Mean** | **13-Task Avg** (paper) |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| Skydive *(closed-source proprietary)* | Live native audio + video end-to-end | `768` | `938` | `1000` | `982` | `989` | `935.40` | `814.7` |
| MiniSkydive *(open-source reference)* | Audio + vision reference pipeline | `355` | `889` | `934` | `546` | `924` | `729.60` | `453.0` |
| Baseline CUA *(System-2 CUA)* | Multi-modal CUA baseline | `227` | `841` | `753` | `426` | `847` | `618.80` | `342.8` |
| **Dive Makeup `v0.9.3 Sys12` + `GLM-5.4`** | **Single-stream visual (`0.1–0.5 Hz`)** | **`156`** | **`796` (`pass`)** | **`800`** | `80` | `383` | **`443.00`** | *N/A (Core 5 only)* |
| **Dive Makeup `v0.9.3 Sys12` + `DeepSeek-V4.1-Flash` R2** | **Single-stream visual (`0.1–0.5 Hz`)** | **`150`** | **`839` (`pass`)** | **`850`** | `27` | `217` | **`416.60`** | *N/A (Core 5 only)* |
| Freefall *(Real-Time CUA)* | Real-time CUA | `163` | `627` | `285` | `132` | `469` | `335.20` | `200.4` |
| Open-Skydive *(Real-Time CUA)* | Real-time CUA | `171` | `306` | `307` | `40` | `636` | `292.00` | `226.8` |
| GUI-Owl-1.5-32B | System-2 CUA | `156` | `14` | `170` | `0` | `192` | `106.40` | `61.9` |
| OpenCUA-72B | System-2 CUA | `45` | `10` | `32` | `0` | `70` | `31.40` | `33.2` |

> [!NOTE]
> **Why discrete single-stream visual runs trail live audio+video agents on `D2 festival` and `A1 cups`**: Closed-source `Skydive` processes continuous raw audio + high-FPS video natively, whereas Dive Makeup's Classic engine intentionally uses **discrete screenshots (`0.1–0.5 Hz`) with zero system-audio loopback** (enforced by AST Gate 2d for privacy). Even with that handicap, Dive Makeup `v0.9.3` **exceeds `Baseline CUA` on `D1 courier` (`850` vs `753`)** and **matches `Baseline CUA` on `C2 studio` (`839 pass=True` vs `841`)** — both on an unmodified real Windows 11 desktop.

---

## 4. Five Engineering Mechanisms Behind `20.00 → 443.00` (`22.15×`)

### 4.1 Append-Only KV-Cache Prefix, Asymmetric Low-Think Reflector & `length` Rescue
- **`MaxInPrefixImages = 2`** paired with a **`64`-frame / `32 MiB`** rolling task budget (`internal/config/config.go`): avoids blinding long-horizon tasks after step 6 (the old `6`-frame / `2 MiB` ceiling) while keeping prompt growth tightly bounded so KV-cache prefixes hit **`53.7%–67.8%`** in `Sys12` (and **`85.36%`** at `6f/2 MiB`).
- **System-1 / System-2 asymmetric thinking (`config.ApplyLowThinkingForReflect`)**: fast execution turns keep full model settings untouched, while same-prefix `ReflectWithPrefix` calls inject low-effort reasoning (`reasoning_effort: "low"` on OpenCode Go endpoints; `enable_thinking` / `thinking_budget` on DashScope Qwen 3.5–4) to catch premature `done: true` claims with minimal latency overhead.
- **`finish_reason="length"` rescue**: if a reasoning model hits its output token cap during reflection, the partial text is **redacted first** via `telemetry.RedactPatterns` and then tail-sliced to `1,500` runes before retrying or falling back gracefully.

### 4.2 `wait` 2×2 Motion Contact Sheet (`[0%, 33%, 66%, 100%]`)
- High-speed dynamic tasks like **`A1 cups`** scored **`0`** across every single run before `Sys12`.
- In `51e5c83`, `wait` actions capture a **2×2 motion contact sheet** sampled at **`[0%, 33%, 66%, 100%]`** of the wait interval (plus pure-wait reflector throttling so the reflector doesn't stall real-time observation).
- Result: **three different models broke the `A1 cups` zero barrier** — `GLM-5.4` **`156`** (`33` unique frames / `8.33 MB`, L4), `DeepSeek-V4.1-Flash` R2 **`150`**, and `Gemini Helium (High)` **`105`** (L5).

### 4.3 Monotonic `Timing:` / `wait_until_ms`, `hold`, Drag `waypoints` & Red Crosshair
- Every step prompt includes monotonic elapsed task time and last inference RTT.
- `wait_until_ms` lets the planner request a task-elapsed deadline while **automatically subtracting inference RTT** — critical for timed memory phases in `D1 courier` and `D2 festival`.
- Optional `hold: true` keeps mouse/key presses held until an explicit `release` action; drag `waypoints` (1–8 `[x, y]` points) allow polyline/curved drags; and a subtle red landing crosshair visually confirms where the previous click landed.

### 4.4 `obsgrid:v2` L∞ Perceptual Stability Guard
- Located in `internal/privacy/pollution.go` (`observedGridVersion = "obsgrid:v2"`), the guard computes direct 8-bit RGB grid cell means (`>=62/64` total cells unchanged, `>=15/16` center `4×4` cells unchanged, `<=6/255` diff threshold) bounded by `obs.CapturedAt`.
- Paired with `relaxed_safe` `repeatClickGuard`, this stops wasted duplicate-click loops without breaking legitimate rapid spreadsheet/canvas interactions.

### 4.5 Real-OS Bug Discoveries (Only Caught on Real Hardware)
1. **Windows 11 `win32kbase!SynthesizeMouseInput` 32-bit `SourceTag` truncation**: On 64-bit Windows 11 (`26100.1742`), `SendInput` injects a 64-bit `MOUSEINPUT.dwExtraInfo`, but the kernel truncates it to 32 bits before delivering to `WH_MOUSE_LL` (zero- or sign-extending the high 32 bits). Previously, a random 64-bit `SourceTag` tripped false-positive human takeover on the very first click. **Fix**: mint a non-zero **31-bit positive** tag on Windows (`cmd/dive-broker/main.go`) and accept matching 32-bit zero/sign-extended tags only while the `ExpectedSourceTag` drain window is armed (`internal/platform/takeover/watcher.go`).
2. **Dual-track `[0..1000]` vs. physical pixel VLM coordinate normalization**: Real runs revealed that `deepseek-flash` and `gemini-helium*` emit physical pixel coordinates, whereas `qwen-vl / qwen2.x / qwen3.x` and `gemini-2.x/3.x` emit `[0..1000]` normalized coordinates even when prompted with pixel bounds. **Fix**: automatic model-aware rescaling in `internal/engine/classic/providers.go` without rewriting `RawAssistantText` so KV-cache prefixes stay byte-identical.

---

## 5. Curated Real-OS Result Screenshots (Windows 11)

All screenshots are captured directly from the isolated Windows 11 desktop VM with zero secret exposure:

| Screenshot | Run & Result |
| :--- | :--- |
| ![GLM-5.4 C2 studio 796/1000 pass](./assets/benchmark/glm54-studio-796.jpg) | **`GLM-5.4` · `C2 studio` `796 / 1000` (`pass=True`)** — 4/4 steps cleared, 0 stale edits, 0 interventions, 69.5s |
| ![GLM-5.4 A1 cups 156/1000](./assets/benchmark/glm54-cups-156.jpg) | **`GLM-5.4` · `A1 cups` `156 / 1000`** — First breakthrough on dynamic shell-game tracking via 2×2 motion contact sheet (2/10 hits, L4) |
| ![DeepSeek-V4.1-Flash R2 D1 courier 850/1000](./assets/benchmark/ds-r2-courier-850.jpg) | **`DeepSeek-V4.1-Flash` R2 · `D1 courier` `850 / 1000`** — 3/3 delivered, surpassing `Baseline CUA` (`753`) |
| ![DeepSeek-V4.1-Flash R2 C2 studio 839/1000 pass](./assets/benchmark/ds-r2-studio-839.jpg) | **`DeepSeek-V4.1-Flash` R2 · `C2 studio` `839 / 1000` (`pass=True`)** — 0 misses, 0 interventions, 0 stale edits, 64.5s |
| ![DeepSeek-V4.1-Flash Ext24 R1 E2 desk 550/1000](./assets/benchmark/ds-r1-desk-550.jpg) | **`DeepSeek-V4.1-Flash` (`Ext24` R1) · `E2 desk` `550 / 1000`** — Univer Sheets 6/6 data cells accurate, `Preserved ✓` |

---

## 6. Reproducing with `tools/dive-eval`

`tools/dive-eval` is a standalone, Zero-MyGo CLI (kept outside `cmd/` so the 7-binary release contract stays intact). Point it at your own local checkout of `MiG-NJU/MiniSkydive` pinned to `ff8065f836a608f6b2405676f773433ead688309`:

```bash
# Build dive-runtime and dive-eval
go build -o bin/dive-runtime ./cmd/dive-runtime
go build -o bin/dive-eval ./tools/dive-eval

# 1. Inspect the honest 13-task capability matrix & run built-in self-checks
./bin/dive-eval capabilities
./bin/dive-eval self-check

# 2. Serve upstream skydive-arena read-only on 127.0.0.1
./bin/dive-eval serve --arena-dir /path/to/skydive-arena

# 3. Execute one black-box task through real SafetyBroker + OS capture/input
./bin/dive-eval run-task \
  --task-id courier \
  --prompt-file ./prompts/courier.txt \
  --runtime-bin ./bin/dive-runtime \
  --config ./eval-config.json \
  --provider openai \
  --model glm-5.4 \
  --api-key-env DIVE_EVAL_API_KEY \
  --conversation-mode prefix_cache \
  --reflect-mode smart \
  --max-prefix-images 2 \
  --max-steps 30 \
  --timeout 240s \
  --approval-tier full_auto \
  --telemetry-out ./out/telemetry/courier.json \
  --raw-result-out ./out/raw/courier.json

# 4. Aggregate exports + telemetry and produce an A/B comparison
./bin/dive-eval aggregate \
  --results-dir ./out/results \
  --telemetry-dir ./out/telemetry \
  --git-sha "$(git rev-parse --short HEAD)" \
  --conversation-mode prefix_cache \
  --reflect-mode smart \
  --model glm-5.4 \
  --out-json ./out/report_glm54.json \
  --out-md ./out/report_glm54.md

./bin/dive-eval compare \
  --base ./out/report_baseline.json \
  --cand ./out/report_glm54.json \
  --out-md ./out/cmp_glm54_vs_baseline.md
```

---

## 7. Related Documents

- [README (English)](../README.md) · [简体中文 README](../README.zh-CN.md)
- [Architecture Baseline (ADR-0001)](./adr/0001-architecture-baseline.md) · [Controlled Execution (ADR-0003)](./adr/0003-m15-controlled-execution.md)
- [Clean-Room Provenance](./CLEANROOM.md) · [QA & Real-OS E2E](../qa/README.md)
