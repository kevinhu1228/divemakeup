<div align="center">

<p>
  <a href="./README.md">English</a> ·
  <a href="./README.zh-CN.md">简体中文</a> ·
  <a href="./README.zh-TW.md">繁體中文</a> ·
  <a href="./README.ja.md">日本語</a> ·
  <a href="./README.ko.md">한국어</a> ·
  <strong>Deutsch</strong> ·
  <a href="./README.es.md">Español</a> ·
  <a href="./README.fr.md">Français</a>
</p>

<img src="./packaging/assets/logo.svg" width="68" height="68" alt="Dive Makeup Logo" />

<h1>Dive Makeup</h1>

<p>
  <strong>Sag, was zu tun ist — und schau zu, wie es erledigt wird.</strong><br />
  Quelloffener, plattformübergreifender Desktop-Tutor &amp; kontrollierbarer KI-Computer-Use-Begleiter — 100 % Pure Go + MyGo Native GPU (~30 MB RAM, ohne Electron).
</p>

<p>
  <a href="https://dive.makeup/de"><img src="https://img.shields.io/badge/Website-dive.makeup-1B5CFF?style=flat-square&labelColor=ECEAE4" alt="Website" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat-square&label=Release&labelColor=ECEAE4&color=1B5CFF" alt="Aktuelle Version" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat-square&label=CI&labelColor=ECEAE4&color=0F6B3E" alt="CI-Status" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-141821?style=flat-square&labelColor=ECEAE4" alt="Apache-2.0 Lizenz" /></a>
</p>

<p>
  <a href="https://www.aat.ee/projects/dive-makeup" target="_blank" rel="noopener" title="aat.ee Top 1 Daily Winner"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.aat.ee/images/badges/top1-dark.svg" /><img src="https://www.aat.ee/images/badges/top1-light.svg" alt="aat.ee Top 1 Daily Winner" height="44" /></picture></a>&nbsp;&nbsp;<a href="https://hicyou.com" target="_blank" rel="dofollow" title="Featured on HiCyou"><picture><source media="(prefers-color-scheme: dark)" srcset="https://hicyou.com/badge/featured-dark.svg" /><img src="https://hicyou.com/badge/featured-light.svg" alt="Featured on HiCyou" height="44" /></picture></a>
</p>

<p>
  <a href="#einblicke">Einblicke</a> ·
  <a href="#warum-dive-makeup">Vorteile</a> ·
  <a href="#downloads">Downloads</a> ·
  <a href="#schnellstart">Schnellstart</a> ·
  <a href="#sicherheit--architektur">Architektur</a> ·
  <a href="https://dive.makeup/de/skills">Skills-Katalog</a>
</p>

<br />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/readme/de/hero-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="./docs/assets/readme/de/hero-light.png" />
  <img src="./docs/assets/readme/de/hero-light.png" width="100%" alt="Dive Makeup v0.9.0 Nordic Sculpted Ceramic Oberfläche" />
</picture>

</div>

> [!NOTE]
> **Nur offizielle Quellen**: **[dive.makeup](https://dive.makeup)** und **[github.com/web-casa/divemakeup](https://github.com/web-casa/divemakeup)** sind unsere einzigen offiziellen Kanäle. Ähnliche Domains wie `divemakeup.cn` oder `divemakeup.com` gehören **nicht** zu uns. Bitte prüfe stets `SHA256SUMS.txt`.

---

## Neu in v0.9.0

- **Nordic Sculpted Ceramic Design (Hell &amp; Dunkel)** — Matte Kalkstein- und Obsidian-Keramikflächen mit Klein-Kobalt (`#1B5CFF`), WCAG-AA-Kontrast für alle Tokens und 12 neue Clean-Room-Illustrationen.
- **Kompakte schwebende Leiste in 3 Zuständen** — Ruhige Kapsel im Leerlauf, Echtzeit-Wellenform beim Sprechen und leuchtende Ausführungsleiste mit Schritt-Badge (`Schritt N`) &amp; Sofort-Stopp.
- **Vereintes Aufgabenpanel (`460px`)** — Ehrlicher Live-Schrittverlauf, letzte Aufgaben mit **Wiederholen** &amp; **0-LLM Rückgängig** sowie kompakte Sicherheits- &amp; Sprachleiste.
- **3-Tab-Kontrollzentrum &amp; 3-Schritte-Onboarding** — Von 7 Tabs auf **KI &amp; Sprache**, **Sicherheit &amp; Rechte** und **Allgemein** verdichtet; schlankes Onboarding (`1 Freigeben → 2 KI verbinden → 3 Ausprobieren`) mit 4 Alltagsbeispielen.

Vollständiger Verlauf in **[`CHANGELOG.md`](./CHANGELOG.md)** oder unter **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)**.

---

## Einblicke

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/task-panel-showcase.png" width="100%" alt="Schwebende Leiste und Aufgabenpanel" />
      <br /><sub><strong>Schwebende Leiste &amp; Aufgabenpanel</strong><br />Leerlauf · Sprachwellenform · Schritt-Badge · 0-LLM Rückgängig</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/macos-real-desktop.png" width="100%" alt="3-Tab Kontrollzentrum unter macOS" />
      <br /><sub><strong>3-Tab-Kontrollzentrum (macOS)</strong><br />Aktive KI-Plattform &amp; Sprache im Fokus, erweitertes Routing auf Klick</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/onboarding-models.png" width="100%" alt="3-Schritte-Onboarding und 2+2 KI-Einrichtung" />
      <br /><sub><strong>3-Schritte-Onboarding &amp; 2+2-Setup</strong><br />Multi-Modell-Plattformen, CLI-Brücken, 5 lokale Engines &amp; API-Schlüssel</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/macos-dark-desktop.png" width="100%" alt="Dive Makeup Dunkelmodus auf macOS" />
      <br /><sub><strong>Obsidian-Keramik Dunkelmodus (macOS)</strong><br />Matte Obsidianflächen mit Klein-Kobalt und vollem WCAG-AA-Kontrast</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>Weitere Ansichten (Desktop-Skills, 5 lokale Engines, isolierte Freigabe &amp; Replay)</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/skills-practice.png" width="100%" alt="13 offizielle Desktop-Skills" />
      <br /><sub><strong>13 offizielle Desktop-Skills</strong> — Ed25519-signierte visuelle Anleitungen</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/control-center-local-engine.png" width="100%" alt="5-Backend Lokale Engine" />
      <br /><sub><strong>5-Backend Lokale Engine</strong> — Integriert <code>llama-server</code>, Ollama, LM Studio, Lemonade &amp; oMLX</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/isolated-approval.png" width="100%" alt="Isoliertes Freigabefenster" />
      <br /><sub><strong>Isolierte Sicherheitsfreigabe</strong> — Eigener OS-Prozess + 350ms Klick-Sicherung</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/replay-timeline.png" width="100%" alt="Native GPU Replay-Zeitleiste" />
      <br /><sub><strong>Native GPU Replay</strong> — Bereinigte Schritt-für-Schritt-Prüfung</sub>
    </td>
  </tr>
</table>

</details>

---

## Warum Dive Makeup

| Vergleich | Dive Makeup `v0.9.0` | Proprietäre Begleiter |
| :--- | :--- | :--- |
| **Plattformen** | **macOS 14+**, **Windows 10/11**, **Linux (Wayland &amp; X11)** (`arm64` / `amd64`) | Einzel-OS / neueste Version |
| **Ressourcen** | **100 % Pure Go + MyGo GPU** (~30 MB RAM, `CGO_ENABLED=0`) | Schweres Browser-Runtime |
| **Modellfreiheit** | **BYOK + 5 kostenlose lokale Engines + CLI-Brücken** (Qwen, Gemini, OpenAI, MOSS, Ollama usw.) | Ein Anbieter-Abo |
| **Sicherheit** | **4 Sicherheitsstufen**, isolierter Freigabeprozess, `&lt;15ms` Übernahme &amp; **0-LLM Rückgängig** | Intransparente Rechte |
| **Ökosystem** | **13 signierte visuelle Skills** ([`dive.makeup/de/skills`](https://dive.makeup/de/skills)) + **MCP 2.0** | Geschlossen |
| **Lizenz** | **Clean-Room `Apache-2.0`** | Proprietär |

---

## `Skydive-Arena` Real-OS-Benchmark

End-to-End auf einem echten, isolierten **Windows 11 LTSC 2024 (`26100.1742`)** Desktop per reiner Bildschirmaufnahme, nativem `SendInput` und `SafetyBroker` gemessen (**null DOM/CDP-Injection**, Upstream `MiG-NJU/MiniSkydive` @ `ff8065f`):

<p align="center">
  <img src="./docs/assets/readme/en/benchmark.svg" width="100%" alt="Dive Makeup v0.9.3 Skydive-Arena Windows 11 Core 5 Benchmark" />
</p>

| Lauf / Referenz | Kanal &amp; Modus | Core 5 Ø | vs `20.0` | KV-Cache-Treffer |
| :--- | :--- | :---: | :---: | :---: |
| **`GLM-5.4`** (`Sys12`) | OpenCode Go · `prefix_cache` (`64f`) | **`443.0`** | **`22.15×`** | `53.7%` |
| **`DeepSeek-V4.1-Flash` R2** (`Sys12`) | OpenCode Go · `prefix_cache` (`64f`) | **`416.6`** | **`20.83×`** | `61.1%` |
| **`MiniMax-M4`** (`Sys12`) | OpenCode Go · `prefix_cache` (`64f`) | **`319.2`** | **`15.96×`** | **`67.8%`** |
| `Baseline CUA` *(Paper Core 5)* | `arXiv:2612.35593` Referenz | `618.8` | — | — |
| `v0.9.3 Frühe Baseline` | `deepseek-flash` · `single_turn + off` | `20.0` | `1.00×` | — |

<sub>Einzelstrom-Vision (`0.1–0.5 Hz`) übertrifft in Core 5 die Echtzeit-CUAs `Open-Skydive` (`292.0`) und `Freefall` (`335.2`). Vollständige Ergebnisse, Screenshots &amp; `dive-eval`-Anleitung: **[`docs/SKYDIVE_ARENA_BENCHMARK.md`](./docs/SKYDIVE_ARENA_BENCHMARK.md)**.</sub>

---

## Funktionsweise

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="Vierstufiger sicherer Workflow" />
</p>

---

## Downloads

Verifizierte Installer unter **[GitHub Releases](https://github.com/web-casa/divemakeup/releases/latest)** oder **[dive.makeup/de](https://dive.makeup/de)**:

| Plattform | Architekturen | Pakete | Hinweise |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | Mit Apple Developer ID signiert &amp; notarisiert |
| **Windows 10/11** | `amd64`, `arm64` | `-portable.zip`, `.msix` | DXGI, HDR-Tonemapping &amp; UIA ([Signaturrichtlinie](docs/CODE_SIGNING_POLICY.md)) |
| **Linux** | `amd64`, `arm64` | `.deb`, `.rpm`, `.pkg.tar.zst`, `.tar.gz`, AUR `divemakeup-bin` | Wayland Portal/PipeWire &amp; X11 (`purego`, `CGO_ENABLED=0`) |

---

## Schnellstart

Erfordert **Go 1.27.5** (`GOTOOLCHAIN=local`). Start stets über `dive-launcher`:

```bash
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang de

# MCP-2.0-Konfiguration ausgeben (antigravity | claude | cursor | codex | opencode | all)
./bin/dive-launcher --print-mcp-config --mcp-host claude
```

<details>
<summary><strong>Entwickler-Gates, Diagnose &amp; lokales Packaging</strong></summary>

```bash
./bin/dive-launcher --doctor --json
./bin/dive-launcher --eval
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
```

</details>

---

## Sicherheit &amp; Architektur

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Dive Makeup Mehrprozess-Sicherheitsarchitektur" />
</p>

<details>
<summary><strong>Architekturdokumente (ADRs) &amp; Compliance</strong></summary>

- [Skydive-Arena Benchmark](docs/SKYDIVE_ARENA_BENCHMARK.md) · [Designsystem (`v0.9.0`)](docs/DESIGN.md) · [Changelog](CHANGELOG.md) · [Roadmap](docs/ROADMAP.md) · [QA &amp; E2E](qa/README.md)
- [ADR-0001](docs/adr/0001-architecture-baseline.md) · [ADR-0002](docs/adr/0002-m1-readonly-boundaries.md) · [ADR-0003](docs/adr/0003-m15-controlled-execution.md) · [ADR-0004](docs/adr/0004-unified-launcher-roleui-ipc.md) · [ADR-0005](docs/adr/0005-m15-optional-accessibility-boundaries.md) · [ADR-0006](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [Clean-Room](docs/CLEANROOM.md) · [Datenschutz](https://dive.makeup/de/privacy) · [Apache-2.0](LICENSE)

</details>

---

<p align="center">
  <sub>Clean-Room <a href="LICENSE">Apache-2.0</a> Open Source · Unabhängiges Projekt, nicht mit OpenAI oder Skydive verbunden.</sub>
</p>
