<div align="center">

<p>
  <a href="./README.md">English</a> ·
  <a href="./README.zh-CN.md">简体中文</a> ·
  <a href="./README.zh-TW.md">繁體中文</a> ·
  <a href="./README.ja.md">日本語</a> ·
  <a href="./README.ko.md">한국어</a> ·
  <a href="./README.de.md">Deutsch</a> ·
  <a href="./README.es.md">Español</a> ·
  <strong>Français</strong>
</p>

<img src="./packaging/assets/logo.svg" width="68" height="68" alt="Logo Dive Makeup" />

<h1>Dive Makeup</h1>

<p>
  <strong>Dites-le, regardez-le se faire.</strong><br />
  Tuteur visuel de bureau en temps réel et compagnon IA Computer Use contrôlable, open source et multiplateforme — 100 % Pure Go + MyGo GPU natif (~30 Mo de RAM, sans Electron).
</p>

<p>
  <a href="https://dive.makeup/fr"><img src="https://img.shields.io/badge/Site%20web-dive.makeup-1B5CFF?style=flat-square&labelColor=ECEAE4" alt="Site web" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat-square&label=Version&labelColor=ECEAE4&color=1B5CFF" alt="Dernière version" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat-square&label=CI&labelColor=ECEAE4&color=0F6B3E" alt="Statut CI" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-141821?style=flat-square&labelColor=ECEAE4" alt="Licence Apache-2.0" /></a>
</p>

<p>
  <a href="https://www.aat.ee/projects/dive-makeup" target="_blank" rel="noopener" title="aat.ee Top 1 Daily Winner"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.aat.ee/images/badges/top1-dark.svg" /><img src="https://www.aat.ee/images/badges/top1-light.svg" alt="aat.ee Top 1 Daily Winner" height="44" /></picture></a>&nbsp;&nbsp;<a href="https://hicyou.com" target="_blank" rel="dofollow" title="Featured on HiCyou"><picture><source media="(prefers-color-scheme: dark)" srcset="https://hicyou.com/badge/featured-dark.svg" /><img src="https://hicyou.com/badge/featured-light.svg" alt="Featured on HiCyou" height="44" /></picture></a>
</p>

<p>
  <a href="#aperçu">Aperçu</a> ·
  <a href="#pourquoi-dive-makeup">Atouts</a> ·
  <a href="#téléchargements">Téléchargements</a> ·
  <a href="#démarrage-rapide">Démarrage</a> ·
  <a href="#sécurité-et-architecture">Architecture</a> ·
  <a href="https://dive.makeup/fr/skills">Catalogue Skills</a>
</p>

<br />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/readme/fr/hero-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="./docs/assets/readme/fr/hero-light.png" />
  <img src="./docs/assets/readme/fr/hero-light.png" width="100%" alt="Interface Nordic Sculpted Ceramic de Dive Makeup v0.9.0" />
</picture>

</div>

> [!NOTE]
> **Sources officielles uniquement** : **[dive.makeup](https://dive.makeup)** et **[github.com/web-casa/divemakeup](https://github.com/web-casa/divemakeup)** sont nos seuls canaux officiels. Les domaines tels que `divemakeup.cn` ou `divemakeup.com` ne nous sont **pas** affiliés. Vérifiez toujours `SHA256SUMS.txt`.

---

## Nouveautés de la v0.9.0

- **Design Nordic Sculpted Ceramic (Clair &amp; Sombre)** — Surfaces céramiques mates calcaire et obsidienne avec accent bleu cobalt Klein (`#1B5CFF`), contraste WCAG AA sur chaque jeton et 12 illustrations clean-room inédites.
- **Îlot flottant compact en 3 états** — Capsule sereine au repos, onde acoustique en direct à l'écoute et barre lumineuse d'exécution avec badge `Étape N` et arrêt instantané.
- **Panneau de tâches unifié (`460px`)** — Étapes réelles en direct, tâches récentes avec **Rejouer** et **Annuler déterministe sans LLM**, et barre compacte Sécurité / Voix.
- **Centre de contrôle en 3 onglets et parcours en 3 étapes** — Condensé de 7 onglets en **IA et voix**, **Sécurité et droits** et **Général** ; prise en main `1 Autoriser → 2 Connecter l'IA → 3 Essayer` avec 4 exemples du quotidien.

Consultez **[`CHANGELOG.md`](./CHANGELOG.md)** ou **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)** pour l'historique complet.

---

## Aperçu

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/task-panel-showcase.png" width="100%" alt="Îlot flottant en 3 états et panneau de tâches unifié" />
      <br /><sub><strong>Îlot flottant et panneau de tâches</strong><br />Repos · Onde vocale · Badge d'étape · Rejouer &amp; Annuler sans LLM</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/macos-real-desktop.png" width="100%" alt="Centre de contrôle en 3 onglets sur macOS" />
      <br /><sub><strong>Centre de contrôle 3 onglets (macOS)</strong><br />Plateforme IA active et voix au premier plan, routage avancé dépliable</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/onboarding-models.png" width="100%" alt="Configuration IA 2+2 en 3 étapes" />
      <br /><sub><strong>Parcours 3 étapes &amp; configuration 2+2</strong><br />Plateformes multimodèles, ponts CLI, 5 moteurs locaux et clés API</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/macos-dark-desktop.png" width="100%" alt="Mode sombre céramique obsidienne sur macOS" />
      <br /><sub><strong>Mode sombre céramique obsidienne (macOS)</strong><br />Surfaces mates obsidienne, bleu cobalt Klein et contraste WCAG AA</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>Plus d'écrans (Skills de bureau, 5 moteurs locaux, approbation isolée et Replay)</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/skills-practice.png" width="100%" alt="13 Desktop Skills officiels" />
      <br /><sub><strong>13 Desktop Skills officiels</strong> — Guides visuels signés Ed25519 en lecture seule</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/control-center-local-engine.png" width="100%" alt="Moteur local à 5 backends" />
      <br /><sub><strong>Moteur local à 5 backends</strong> — <code>llama-server</code> intégré, Ollama, LM Studio, Lemonade et oMLX</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/isolated-approval.png" width="100%" alt="Fenêtre d'approbation isolée" />
      <br /><sub><strong>Approbation isolée</strong> — Processus séparé + clic physique armé de 350ms</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/replay-timeline.png" width="100%" alt="Chronologie Replay GPU native" />
      <br /><sub><strong>Replay GPU natif</strong> — Lecture d'audit étape par étape avec données masquées</sub>
    </td>
  </tr>
</table>

</details>

---

## Pourquoi Dive Makeup

| Critère | Dive Makeup `v0.9.0` | Assistants propriétaires |
| :--- | :--- | :--- |
| **Plateformes** | **macOS 14+**, **Windows 10/11**, **Linux (Wayland &amp; X11)** (`arm64` / `amd64`) | Un seul OS / dernière version |
| **Empreinte** | **100 % Pure Go + MyGo GPU** (~30 Mo RAM, `CGO_ENABLED=0`) | Moteur navigateur lourd |
| **Modèles** | **BYOK + 5 moteurs locaux gratuits + ponts CLI** (Qwen, Gemini, OpenAI, MOSS, Ollama, etc.) | Lié à un abonnement unique |
| **Sécurité** | **4 niveaux de sécurité**, processus d'approbation isolé, reprise `&lt;15ms` et **Annuler sans LLM** | Permissions opaques |
| **Écosystème** | **13 Skills visuels signés** ([`dive.makeup/fr/skills`](https://dive.makeup/fr/skills)) + **MCP 2.0** | Plugins fermés |
| **Licence** | **Clean-Room `Apache-2.0`** | Propriétaire |

---

## Benchmark `Skydive-Arena` sur OS réel

Évalué de bout en bout sur un bureau réel **Windows 11 LTSC 2024 (`26100.1742`)** par captures d'écran pures, `SendInput` natif et `SafetyBroker` (**zéro injection DOM/CDP**, upstream `MiG-NJU/MiniSkydive` @ `ff8065f`) :

<p align="center">
  <img src="./docs/assets/readme/en/benchmark.svg" width="100%" alt="Benchmark Dive Makeup v0.9.3 Skydive-Arena sur Windows 11 Core 5" />
</p>

| Exécution / Référence | Canal &amp; mode | Moyenne Core 5 | vs `20.0` | Taux KV-Cache |
| :--- | :--- | :---: | :---: | :---: |
| **`GLM-5.4`** (`Sys12`) | OpenCode Go · `prefix_cache` (`64f`) | **`443.0`** | **`22.15×`** | `53.7%` |
| **`DeepSeek-V4.1-Flash` R2** (`Sys12`) | OpenCode Go · `prefix_cache` (`64f`) | **`416.6`** | **`20.83×`** | `61.1%` |
| **`MiniMax-M4`** (`Sys12`) | OpenCode Go · `prefix_cache` (`64f`) | **`319.2`** | **`15.96×`** | **`67.8%`** |
| `Baseline CUA` *(Paper Core 5)* | Référence multimodale `arXiv:2612.35593` | `618.8` | — | — |
| `v0.9.3 Baseline initiale` | `deepseek-flash` · `single_turn + off` | `20.0` | `1.00×` | — |

<sub>En vision discrète (`0.1–0.5 Hz`), Dive Makeup dépasse sur Core 5 les CUA temps réel `Open-Skydive` (`292.0`) et `Freefall` (`335.2`). Tableau complet, captures et reproduction `dive-eval` : **[`docs/SKYDIVE_ARENA_BENCHMARK.md`](./docs/SKYDIVE_ARENA_BENCHMARK.md)**.</sub>

---

## Fonctionnement

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="Flux de travail sécurisé en quatre étapes" />
</p>

---

## Téléchargements

Téléchargez les installateurs vérifiés sur **[GitHub Releases](https://github.com/web-casa/divemakeup/releases/latest)** ou **[dive.makeup/fr](https://dive.makeup/fr)** :

| Plateforme | Architectures | Paquets | Remarques |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | Signé et notarisé Apple Developer ID |
| **Windows 10/11** | `amd64`, `arm64` | `-portable.zip`, `.msix` | DXGI, tone-mapping HDR et UIA ([politique de signature](docs/CODE_SIGNING_POLICY.md)) |
| **Linux** | `amd64`, `arm64` | `.deb`, `.rpm`, `.pkg.tar.zst`, `.tar.gz`, AUR `divemakeup-bin` | Wayland Portal/PipeWire et X11 (`purego`, `CGO_ENABLED=0`) |

---

## Démarrage rapide

Nécessite **Go 1.27.5** (`GOTOOLCHAIN=local`). Lancez toujours via `dive-launcher` :

```bash
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang fr

# Exporter la configuration MCP 2.0 (antigravity | claude | cursor | codex | opencode | all)
./bin/dive-launcher --print-mcp-config --mcp-host claude
```

<details>
<summary><strong>Vérifications développeur, diagnostics et empaquetage local</strong></summary>

```bash
./bin/dive-launcher --doctor --json
./bin/dive-launcher --eval
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
```

</details>

---

## Sécurité et architecture

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Architecture multi-processus de défense en profondeur" />
</p>

<details>
<summary><strong>Documents d'architecture (ADR) et conformité</strong></summary>

- [Benchmark Skydive-Arena](docs/SKYDIVE_ARENA_BENCHMARK.md) · [Système de design (`v0.9.0`)](docs/DESIGN.md) · [Changelog](CHANGELOG.md) · [Feuille de route](docs/ROADMAP.md) · [QA &amp; E2E](qa/README.md)
- [ADR-0001](docs/adr/0001-architecture-baseline.md) · [ADR-0002](docs/adr/0002-m1-readonly-boundaries.md) · [ADR-0003](docs/adr/0003-m15-controlled-execution.md) · [ADR-0004](docs/adr/0004-unified-launcher-roleui-ipc.md) · [ADR-0005](docs/adr/0005-m15-optional-accessibility-boundaries.md) · [ADR-0006](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [Clean-Room](docs/CLEANROOM.md) · [Confidentialité](https://dive.makeup/fr/privacy) · [Apache-2.0](LICENSE)

</details>

---

<p align="center">
  <sub>Open source Clean-Room <a href="LICENSE">Apache-2.0</a> · Projet indépendant, non affilié à OpenAI ni Skydive.</sub>
</p>
