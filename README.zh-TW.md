<div align="center">

<p>
  <a href="./README.md">English</a> ·
  <a href="./README.zh-CN.md">简体中文</a> ·
  <strong>繁體中文</strong> ·
  <a href="./README.ja.md">日本語</a> ·
  <a href="./README.ko.md">한국어</a> ·
  <a href="./README.de.md">Deutsch</a> ·
  <a href="./README.es.md">Español</a> ·
  <a href="./README.fr.md">Français</a>
</p>

<img src="./packaging/assets/logo.svg" width="68" height="68" alt="Dive Makeup 圖示" />

<h1>Dive Makeup</h1>

<p>
  <strong>說一句話，看著它幫你做完。</strong><br />
  開源、跨平台的即時視覺桌面引導與可控 AI 桌面操作助手 — 100% 純 Go + MyGo 原生 GPU 渲染（約 30 MB 記憶體，零 Electron）。
</p>

<p>
  <a href="https://dive.makeup/zh-tw"><img src="https://img.shields.io/badge/%E5%AE%98%E7%B6%B2-dive.makeup-1B5CFF?style=flat-square&labelColor=ECEAE4" alt="官網 dive.makeup" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat-square&label=%E7%89%88%E6%9C%AC&labelColor=ECEAE4&color=1B5CFF" alt="最新版本" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat-square&label=CI&labelColor=ECEAE4&color=0F6B3E" alt="CI 狀態" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-141821?style=flat-square&labelColor=ECEAE4" alt="Apache-2.0 授權" /></a>
</p>

<p>
  <a href="https://www.aat.ee/projects/dive-makeup" target="_blank" rel="noopener" title="aat.ee Top 1 Daily Winner"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.aat.ee/images/badges/top1-dark.svg" /><img src="https://www.aat.ee/images/badges/top1-light.svg" alt="aat.ee Top 1 Daily Winner" height="44" /></picture></a>&nbsp;&nbsp;<a href="https://hicyou.com" target="_blank" rel="dofollow" title="Featured on HiCyou"><picture><source media="(prefers-color-scheme: dark)" srcset="https://hicyou.com/badge/featured-dark.svg" /><img src="https://hicyou.com/badge/featured-light.svg" alt="Featured on HiCyou" height="44" /></picture></a>
</p>

<p>
  <a href="#介面預覽">介面預覽</a> ·
  <a href="#為什麼選擇-dive-makeup">核心優勢</a> ·
  <a href="#下載安裝">下載安裝</a> ·
  <a href="#快速開始">快速開始</a> ·
  <a href="#安全與多程序架構">安全架構</a> ·
  <a href="https://dive.makeup/zh-tw/skills">桌面技能庫</a>
</p>

<br />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/readme/zh-tw/hero-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="./docs/assets/readme/zh-tw/hero-light.png" />
  <img src="./docs/assets/readme/zh-tw/hero-light.png" width="100%" alt="Dive Makeup v0.9.0 北歐極光陶釉介面 — 懸浮島、統一任務面板與 3-Tab 控制中心" />
</picture>

</div>

> [!NOTE]
> **官方唯一管道聲明**：**[dive.makeup](https://dive.makeup)** 與 **[github.com/web-casa/divemakeup](https://github.com/web-casa/divemakeup)** 為本專案唯一官方網址。仿冒網域如 `divemakeup.cn`、`divemakeup.com` 與我們**無關**，下載請驗證 `SHA256SUMS.txt`。

---

## v0.9.0 全新亮點

- **「北歐極光陶釉」淺／深雙主題** — 霧面石灰岩與曜石陶釉畫布搭配克萊因鈷藍（`#1B5CFF`），全套 12 張淨室重繪插畫，全面通過 WCAG AA 對比度檢驗。
- **3 態緊湊懸浮島** — 待機平靜陶白膠囊、收音即時克萊因藍聲波與尾詞預覽、執行中 2px 鈷藍發光邊框 + `第 N 步` 徽章 + 一鍵停止。
- **460px 統一任務面板** — 誠實呈現真實進行步驟（不捏造假總步數）、最近任務一鍵**重放**與 **0-LLM 確定性復原**，並整合精簡安全模式與語音開關。
- **3-Tab 極簡控制中心 &amp; 3 步水平引導** — 由 7 頁收斂為「**AI 與語音**」「**安全與權限**」「**一般**」；引導頁簡化為 `1 授權 → 2 連線 AI → 3 試一句`，內建 4 顆生活化日常指令晶片（8 國語言）。

完整歷史變更請參閱 **[`CHANGELOG.md`](./CHANGELOG.md)** 或 **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)**。

---

## 介面預覽

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/task-panel-showcase.png" width="100%" alt="3 態懸浮島與 460px 統一任務面板" />
      <br /><sub><strong>3 態懸浮島 &amp; 460px 統一任務面板</strong><br />待機 · 即時聲波 · 執行步數徽章 · 誠實步驟與 0-LLM 復原</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/macos-real-desktop.png" width="100%" alt="macOS 3-Tab 控制中心" />
      <br /><sub><strong>3-Tab 極簡控制中心（macOS）</strong><br />首屏聚焦主模型與語音開關，進階角色路由與金鑰庫一鍵展開</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/onboarding-models.png" width="100%" alt="3 步引導與 2+2 AI 設定精靈" />
      <br /><sub><strong>3 步引導 &amp; 2+2 AI 設定</strong><br />多模型平台、CLI 訂閱橋接、5 後端本機引擎與 API 金鑰自由選</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/macos-dark-desktop.png" width="100%" alt="macOS 深色曜石陶釉主題實拍" />
      <br /><sub><strong>曜石陶釉深色模式（macOS 實拍）</strong><br />霧面曜石表面配克萊因鈷藍，深淺雙主題全面達標 WCAG AA</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>展開更多畫面（13 個桌面技能、5 後端本機引擎、獨立安全審批視窗、原生回放時間軸）</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/skills-practice.png" width="100%" alt="13 個官方簽章桌面技能" />
      <br /><sub><strong>13 個官方桌面技能</strong> — Ed25519 離線簽章唯讀視覺指引 + 錄製個人技能</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/control-center-local-engine.png" width="100%" alt="5 後端本機大型模型引擎" />
      <br /><sub><strong>5 後端本機引擎</strong> — 內建 <code>llama-server</code>、Ollama、LM Studio、Lemonade 與 oMLX</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/isolated-approval.png" width="100%" alt="獨立隔離安全審批視窗" />
      <br /><sub><strong>獨立隔離安全審批</strong> — 獨立作業系統程序 + 350ms 實體點擊確認</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/replay-timeline.png" width="100%" alt="原生 GPU 稽核回放時間軸" />
      <br /><sub><strong>原生 GPU 回放時間軸</strong> — 去敏逐步稽核與螢幕投影回顧</sub>
    </td>
  </tr>
</table>

</details>

---

## 為什麼選擇 Dive Makeup

| 比較項目 | Dive Makeup `v0.9.0` | 閉源桌面助手 |
| :--- | :--- | :--- |
| **系統支援** | **macOS 14+**、**Windows 10/11**、**Linux（Wayland &amp; X11）**（`arm64` / `amd64`） | 單一作業系統或僅限最新版 |
| **資源佔用** | **100% 純 Go + MyGo 原生 GPU**（約 30 MB 記憶體、`CGO_ENABLED=0`） | 龐大瀏覽器核心 |
| **模型自由** | **自帶金鑰 + 5 後端零成本本機引擎 + CLI 橋接**（Qwen、Gemini、OpenAI、MOSS、Ollama 等） | 綁定單一雲端訂閱 |
| **安全邊界** | **4 檔安全模式**、獨立審批程序、`<15ms` 實體接管與 **0-LLM 復原** | 黑盒權限 |
| **開放生態** | **13 個簽章視覺技能**（[`dive.makeup/zh-tw/skills`](https://dive.makeup/zh-tw/skills)）+ **MCP 2.0** | 封閉外掛 |
| **開源授權** | **100% 淨室 `Apache-2.0`** | 專有閉源 |

---

## `Skydive-Arena` 實機黑盒評測

於真實隔離的 **Windows 11 LTSC 2024（`26100.1742`）** 桌面環境，以純截圖 + 原生 `SendInput` + `SafetyBroker` 全黑盒實測（**零 DOM/CDP 注入**，上游鎖定 `MiG-NJU/MiniSkydive` @ `ff8065f`）：

<p align="center">
  <img src="./docs/assets/readme/zh/benchmark.svg" width="100%" alt="Dive Makeup v0.9.3 Skydive-Arena Windows 11 Core 5 實機黑盒評測" />
</p>

| 輪次／參考基線 | 通道與模式 | Core 5 均分 | 較 `20.0` | KV-Cache 命中 |
| :--- | :--- | :---: | :---: | :---: |
| **`GLM-5.4`**（`Sys12`） | OpenCode Go · `prefix_cache`（`64幀`） | **`443.0`** | **`22.15×`** | `53.7%` |
| **`DeepSeek-V4.1-Flash` R2**（`Sys12`） | OpenCode Go · `prefix_cache`（`64幀`） | **`416.6`** | **`20.83×`** | `61.1%` |
| **`MiniMax-M4`**（`Sys12`） | OpenCode Go · `prefix_cache`（`64幀`） | **`319.2`** | **`15.96×`** | **`67.8%`** |
| `Baseline CUA`（*論文 Core 5 參考*） | `arXiv:2612.35593` 多模態基線 | `618.8` | — | — |
| `v0.9.3 早期基線` | `deepseek-flash` · `single_turn + off` | `20.0` | `1.00×` | — |

<sub>單路視覺離散截圖（`0.1–0.5 Hz`）於 Core 5 子集超越論文即時對照 `Open-Skydive`（`292.0`）與 `Freefall`（`335.2`）。完整榜單、工程機制、截圖與復現命令詳見 **[`docs/SKYDIVE_ARENA_BENCHMARK.zh-CN.md`](./docs/SKYDIVE_ARENA_BENCHMARK.zh-CN.md)**。</sub>

---

## 工作原理

<p align="center">
  <img src="./docs/assets/readme/zh/workflow.svg" width="100%" alt="Dive Makeup 四步安全工作流" />
</p>

---

## 下載安裝

前往 **[GitHub Releases](https://github.com/web-casa/divemakeup/releases/latest)** 或 **[dive.makeup/zh-tw](https://dive.makeup/zh-tw)** 下載安裝檔：

| 平台 | 架構 | 安裝包格式 | 說明 |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | Apple Developer ID 簽章與公證 |
| **Windows 10/11** | `amd64`, `arm64` | `-portable.zip`, `.msix` | DXGI 擷取、HDR 映射與 UIA 定位（[簽章政策](docs/CODE_SIGNING_POLICY.md)） |
| **Linux** | `amd64`, `arm64` | `.deb`, `.rpm`, `.pkg.tar.zst`, `.tar.gz`, AUR `divemakeup-bin` | 純 Go（`purego`）支援 Wayland Portal/PipeWire 與 X11 |

---

## 快速開始

需要 **Go 1.27.5**（`GOTOOLCHAIN=local`），統一透過 `dive-launcher` 啟動：

```bash
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang zh-TW

# 產生 MCP 2.0 設定（antigravity | claude | cursor | codex | opencode | all）
./bin/dive-launcher --print-mcp-config --mcp-host claude
```

<details>
<summary><strong>開發者驗證門禁、診斷與本地打包命令</strong></summary>

```bash
./bin/dive-launcher --doctor --json
./bin/dive-launcher --bench --json
./bin/dive-launcher --eval
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
```

</details>

---

## 安全與多程序架構

<p align="center">
  <img src="./docs/assets/readme/zh/architecture.svg" width="100%" alt="Dive Makeup 多程序縱深安全隔離架構" />
</p>

<details>
<summary><strong>架構設計文件（ADR）與合規說明</strong></summary>

- [Skydive-Arena 實機評測](docs/SKYDIVE_ARENA_BENCHMARK.zh-CN.md) · [設計規範（`v0.9.0`）](docs/DESIGN.md) · [更新日誌](CHANGELOG.md) · [路線圖](docs/ROADMAP.md) · [QA 與實機驗證](qa/README.md)
- [ADR-0001](docs/adr/0001-architecture-baseline.md) · [ADR-0002](docs/adr/0002-m1-readonly-boundaries.md) · [ADR-0003](docs/adr/0003-m15-controlled-execution.md) · [ADR-0004](docs/adr/0004-unified-launcher-roleui-ipc.md) · [ADR-0005](docs/adr/0005-m15-optional-accessibility-boundaries.md) · [ADR-0006](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [淨室聲明](docs/CLEANROOM.md) · [簽章政策](docs/CODE_SIGNING_POLICY.md) · [隱私政策](https://dive.makeup/zh-tw/privacy) · [Apache-2.0](LICENSE)

</details>

---

<p align="center">
  <sub>100% 淨室 <a href="LICENSE">Apache-2.0</a> 開源專案 · 獨立開源實作，與 OpenAI 或 Skydive 無關。</sub>
</p>
