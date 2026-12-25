<div align="center">

<p>
  <strong>English</strong> ·
  <a href="./README.zh-CN.md">简体中文</a> ·
  <a href="./README.zh-TW.md">繁體中文</a> ·
  <a href="./README.ja.md">日本語</a> ·
  <a href="./README.ko.md">한국어</a> ·
  <a href="./README.de.md">Deutsch</a> ·
  <a href="./README.es.md">Español</a> ·
  <a href="./README.fr.md">Français</a>
</p>

<img src="./packaging/assets/logo.svg" width="68" height="68" alt="Dive Makeup Logo" />

<h1>Dive Makeup</h1>

<p>
  <strong>Say it, watch it happen.</strong><br />
  Open-source, cross-platform visual desktop AI tutor &amp; controllable Computer Use companion — built in 100% pure Go + MyGo Native GPU (~30 MB RAM, zero Electron).
</p>

<p>
  <a href="https://dive.makeup"><img src="https://img.shields.io/badge/Website-dive.makeup-1B5CFF?style=flat-square&labelColor=ECEAE4" alt="Website" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat-square&label=Release&labelColor=ECEAE4&color=1B5CFF" alt="Latest Release" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat-square&label=CI&labelColor=ECEAE4&color=0F6B3E" alt="CI Status" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-141821?style=flat-square&labelColor=ECEAE4" alt="Apache-2.0 License" /></a>
</p>

<p>
  <a href="https://www.aat.ee/projects/dive-makeup" target="_blank" rel="noopener" title="aat.ee Top 1 Daily Winner"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.aat.ee/images/badges/top1-dark.svg" /><img src="https://www.aat.ee/images/badges/top1-light.svg" alt="aat.ee Top 1 Daily Winner" height="44" /></picture></a>&nbsp;&nbsp;<a href="https://hicyou.com" target="_blank" rel="dofollow" title="Featured on HiCyou"><picture><source media="(prefers-color-scheme: dark)" srcset="https://hicyou.com/badge/featured-dark.svg" /><img src="https://hicyou.com/badge/featured-light.svg" alt="Featured on HiCyou" height="44" /></picture></a>
</p>

<p>
  <a href="#showcase">Showcase</a> ·
  <a href="#why-dive-makeup">Why Dive Makeup</a> ·
  <a href="#downloads">Downloads</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#security--architecture">Architecture</a> ·
  <a href="https://dive.makeup/skills">Skills Catalog</a>
</p>

<br />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/readme/en/hero-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="./docs/assets/readme/en/hero-light.png" />
  <img src="./docs/assets/readme/en/hero-light.png" width="100%" alt="Dive Makeup v0.9.0 Nordic Sculpted Ceramic interface — Floating Island, Unified Task Panel, and 3-Tab Control Center" />
</picture>

</div>

> [!NOTE]
> **Official Sources Only**: **[dive.makeup](https://dive.makeup)** and **[github.com/web-casa/divemakeup](https://github.com/web-casa/divemakeup)** are the only official channels. Domains like `divemakeup.cn` or `divemakeup.com` are **not** affiliated with us. Always verify `SHA256SUMS.txt`.

---

## What's New in v0.9.0

- **Nordic Sculpted Ceramic Design (Light &amp; Dark)** — Matte limestone &amp; obsidian ceramic surfaces with Klein Cobalt accents, WCAG AA contrast across every token, and 12 clean-room illustrations.
- **3-State Compact Floating Island** — Calm ceramic idle pill, real-time Klein Cobalt acoustic waves while listening, and a glowing execution bar with live step badge (`Step N`) and instant Stop.
- **Unified Task Panel (`460px`)** — Honest live step route (no fabricated total steps), Recent Tasks with one-click **Replay** and **0-LLM deterministic Undo**, plus a compact Safety / Voice bar.
- **3-Tab Control Center &amp; 3-Step Onboarding** — Consolidated from 7 tabs into **AI &amp; Voice**, **Safety &amp; Permissions**, and **General**; streamlined onboarding (`1 Permissions` → `2 Connect AI` → `3 Try one`) with 4 everyday starter chips across 8 languages.

See **[`CHANGELOG.md`](./CHANGELOG.md)** or **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)** for the full version history (`v0.2` – `v0.9.0`).

---

## Showcase

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/task-panel-showcase.png" width="100%" alt="3-State Floating Island and 460px Unified Task Panel" />
      <br /><sub><strong>3-State Floating Island &amp; Unified Task Panel</strong><br />Idle · Listening waveform · Executing step badge · Honest step route &amp; 0-LLM Undo</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/macos-real-desktop.png" width="100%" alt="3-Tab Control Center on macOS" />
      <br /><sub><strong>3-Tab Control Center (macOS)</strong><br />One clean active AI card, voice toggle &amp; collapsible advanced routing</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/onboarding-models.png" width="100%" alt="3-Step Onboarding and 2+2 AI Setup" />
      <br /><sub><strong>3-Step Onboarding &amp; 2+2 AI Setup</strong><br />Multi-model platforms, CLI bridges, 5-backend local engines &amp; API keys</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/macos-dark-desktop.png" width="100%" alt="Dive Makeup Dark Obsidian Ceramic theme on macOS" />
      <br /><sub><strong>Obsidian Ceramic Dark Mode (macOS)</strong><br />Matched matte obsidian surfaces, Klein Cobalt accent &amp; WCAG AA contrast</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>More Views (Desktop Skills, 5-Backend Local Engine, Isolated Security Approval &amp; Native Replay)</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/skills-practice.png" width="100%" alt="13 Official Signed Desktop Skills" />
      <br /><sub><strong>13 Official Desktop Skills</strong> — Ed25519-signed read-only visual guides + Record a Skill</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/control-center-local-engine.png" width="100%" alt="5-Backend Local LLM Engine" />
      <br /><sub><strong>5-Backend Local Engine</strong> — Built-in <code>llama-server</code>, Ollama, LM Studio, Lemonade &amp; oMLX</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/isolated-approval.png" width="100%" alt="Isolated Security Approval Window" />
      <br /><sub><strong>Isolated Security Approval</strong> — Separate OS process + 350ms fresh armed pointer click</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/replay-timeline.png" width="100%" alt="Native GPU Audit Replay Timeline" />
      <br /><sub><strong>Native GPU Replay Timeline</strong> — Sanitized step-by-step audit playback</sub>
    </td>
  </tr>
</table>

</details>

---

## Why Dive Makeup

Looking for an open-source, cross-platform alternative to proprietary desktop companions like **OpenAI Skydive**?

| | Dive Makeup `v0.9.0` | Typical Closed Companion |
| :--- | :--- | :--- |
| **Platforms** | **macOS 14+**, **Windows 10/11**, **Linux (Wayland &amp; X11)** (`arm64` &amp; `amd64`) | Single OS / latest release only |
| **Footprint** | **100% Pure Go + MyGo GPU** (~30 MB RAM, `CGO_ENABLED=0`, zero Electron) | Heavy browser runtime |
| **Models &amp; Privacy** | **BYOK + 5-Backend Local `$0` Engine + CLI Bridges** — Qwen Omni, Gemini Live, OpenAI, MOSS, Doubao, OpenCode Go, Ollama, LM Studio, Lemonade, oMLX | Locked to one cloud subscription |
| **Safety &amp; Control** | **4-Mode Safety** (`Full Auto` / `AI Auto` / `Ask First` / `Read-Only`), isolated approval process, `<15ms` takeover &amp; **0-LLM LIFO Undo** | Opaque permissions |
| **Ecosystem** | **13 Signed Visual Skills** ([`dive.makeup/skills`](https://dive.makeup/skills)) + **MCP 2.0** (`stdio` &amp; HTTP/SSE) | Closed plugins |
| **License** | **Clean-Room `Apache-2.0`** (OSI-approved Open Source) | Proprietary |

---

## `Skydive-Arena` Real-OS Benchmark

Evaluated end-to-end on a real **Windows 11 LTSC 2024 (`26100.1742`)** desktop via pure screenshots, native `SendInput`, and `SafetyBroker` (**zero DOM/CDP injection**, upstream `MiG-NJU/MiniSkydive` @ `ff8065f`):

<p align="center">
  <img src="./docs/assets/readme/en/benchmark.svg" width="100%" alt="Dive Makeup v0.9.3 Skydive-Arena Core 5 benchmark progression on Windows 11" />
</p>

| Run / Reference | Mode / Channel | Core 5 Mean | vs `20.0` | KV-Cache Hit |
| :--- | :--- | :---: | :---: | :---: |
| **`GLM-5.4`** (`Sys12`) | OpenCode Go · `prefix_cache` (`64f`) | **`443.0`** | **`22.15×`** | `53.7%` |
| **`DeepSeek-V4.1-Flash` R2** (`Sys12`) | OpenCode Go · `prefix_cache` (`64f`) | **`416.6`** | **`20.83×`** | `61.1%` |
| **`MiniMax-M4`** (`Sys12`) | OpenCode Go · `prefix_cache` (`64f`) | **`319.2`** | **`15.96×`** | **`67.8%`** |
| `Baseline CUA` *(Paper Core 5)* | `arXiv:2612.35593` multi-modal ref. | `618.8` | — | — |
| `v0.9.3 Early Baseline` | `deepseek-flash` · `single_turn + off` | `20.0` | `1.00×` | — |

<sub>Single-stream visual runs (`0.1–0.5 Hz`) surpass paper real-time CUAs `Open-Skydive` (`292.0`) and `Freefall` (`335.2`) on Core 5. Full scoreboard, methodology, real-OS bug fixes, screenshots &amp; `dive-eval` reproduction: **[`docs/SKYDIVE_ARENA_BENCHMARK.md`](./docs/SKYDIVE_ARENA_BENCHMARK.md)**.</sub>

---

## How It Works

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="Four-step safe visual tutoring and execution loop" />
</p>

---

## Downloads

Download verified installers from **[GitHub Releases](https://github.com/web-casa/divemakeup/releases/latest)** or **[dive.makeup](https://dive.makeup)**.

| Platform | Architectures | Packages | Notes |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | Apple Developer ID signed &amp; notarized |
| **Windows 10/11** | `amd64`, `arm64` | `-portable.zip`, `.msix` | DXGI capture, HDR tone-mapping, UIA grounding ([signing policy](docs/CODE_SIGNING_POLICY.md)) |
| **Linux** | `amd64`, `arm64` | `.deb`, `.rpm`, `.pkg.tar.zst`, `.tar.gz`, AUR `divemakeup-bin` | Wayland Portal/PipeWire &amp; X11 (`CGO_ENABLED=0` via `purego`) |

---

## Quick Start

Requires **Go 1.27.5** (`GOTOOLCHAIN=local`). Always launch through `dive-launcher`:

```bash
# Build all 7 sibling binaries and launch Dive Makeup
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang en

# Print ready-to-paste MCP 2.0 config (antigravity | claude | cursor | codex | opencode | all)
./bin/dive-launcher --print-mcp-config --mcp-host claude
```

<details>
<summary><strong>Developer Verification, Diagnostics, Fuzzing &amp; Local Packaging</strong></summary>

```bash
# Read-only diagnostics, benchmarks & offline sandbox eval
./bin/dive-launcher --doctor --json
./bin/dive-launcher --bench --json
./bin/dive-launcher --eval

# Full CI security, AST allowlist, 6-arch CGO_ENABLED=0 build & -race test gates
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh

# Fuzzing, micro-benchmarks & deterministic visual tests
make fuzz FUZZ_TIME=10s
make bench
make visual-offline

# Local installers
VERSION=0.9.0 ARCH=arm64 ./scripts/package_macos.sh
VERSION=0.9.0 ARCH=amd64 ./scripts/package_windows.sh
VERSION=0.9.0 ARCH=amd64 ./scripts/package_linux.sh
```

</details>

---

## Security &amp; Architecture

Dive Makeup splits its native GPU UI from a **Zero-MyGo pure-Go core** across 7 isolated processes. Write execution never links into `cmd/dive` and is fenced behind OS-verified peer credentials, HMAC-SHA256 IPC, a live physical takeover monitor, and a separate approval binary.

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Dive Makeup multi-process defense-in-depth architecture" />
</p>

<details>
<summary><strong>Process Boundaries, Design Records (ADRs) &amp; Compliance Docs</strong></summary>

| Binary | Role | Isolation Gate |
| :--- | :--- | :--- |
| `cmd/dive-launcher` | Unified `.app` / MSIX / Linux entry &amp; orchestrator | Zero-MyGo, zero Broker/Executor/SQLite |
| `cmd/dive` | Native GPU UI (Floating Island, Task Panel, Control Center, Overlay) | ADR-0002/0004 read-only allowlist, zero write links |
| `cmd/dive-broker` | `SafetyBroker`, HMAC IPC, OS executor, `ActionJournal`, SQLite WAL | Zero-MyGo, fail-closed takeover &amp; target verification |
| `cmd/dive-approval` | Minimal isolated approval window (350ms armed pointer click only) | Zero DSL/UI/Broker/Store links |
| `cmd/dive-supervisor` | Broker watchdog &amp; crash-recovery key/button releaser | Zero-MyGo |
| `cmd/dive-runtime` | Realtime + Classic dual-engine planner &amp; CLI bridges | Zero-MyGo, zero Broker/Executor/Store |
| `cmd/dive-mcp` | Official Go MCP 2.0 (`stdio` + loopback HTTP/SSE) | Zero-MyGo, Observe-First guard |

- **Docs &amp; Specs**: [Skydive-Arena Benchmark](docs/SKYDIVE_ARENA_BENCHMARK.md) · [Design System (`v0.9.0`)](docs/DESIGN.md) · [Product Overview](PRODUCT.md) · [Changelog](CHANGELOG.md) · [Roadmap](docs/ROADMAP.md) · [QA &amp; Real-OS E2E](qa/README.md)
- **ADRs**: [ADR-0001](docs/adr/0001-architecture-baseline.md) · [ADR-0002](docs/adr/0002-m1-readonly-boundaries.md) · [ADR-0003](docs/adr/0003-m15-controlled-execution.md) · [ADR-0004](docs/adr/0004-unified-launcher-roleui-ipc.md) · [ADR-0005](docs/adr/0005-m15-optional-accessibility-boundaries.md) · [ADR-0006](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- **Compliance**: [Clean-Room Provenance](docs/CLEANROOM.md) · [Code Signing Policy](docs/CODE_SIGNING_POLICY.md) · [Privacy Policy](https://dive.makeup/privacy) · [Support](https://dive.makeup/support) · [Apache-2.0 License](LICENSE)

</details>

---

<p align="center">
  <sub>Clean-room <a href="LICENSE">Apache-2.0</a> Open Source · Independent project, not affiliated with OpenAI or Skydive.</sub>
</p>
