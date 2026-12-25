<div align="center">

<p>
  <a href="./README.md">English</a> ·
  <strong>简体中文</strong> ·
  <a href="./README.zh-TW.md">繁體中文</a> ·
  <a href="./README.ja.md">日本語</a> ·
  <a href="./README.ko.md">한국어</a> ·
  <a href="./README.de.md">Deutsch</a> ·
  <a href="./README.es.md">Español</a> ·
  <a href="./README.fr.md">Français</a>
</p>

<img src="./packaging/assets/logo.svg" width="68" height="68" alt="Dive Makeup 图标" />

<h1>Dive Makeup</h1>

<p>
  <strong>说一句话，看着它帮你做完。</strong><br />
  开源、跨平台的实时视觉桌面引导与可控 AI 桌面操作助手 — 100% 纯 Go + MyGo 原生 GPU 渲染（约 30 MB 内存，零 Electron）。
</p>

<p>
  <a href="https://dive.makeup/zh"><img src="https://img.shields.io/badge/%E5%AE%98%E7%BD%91-dive.makeup-1B5CFF?style=flat-square&labelColor=ECEAE4" alt="官网 dive.makeup" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat-square&label=%E7%89%88%E6%9C%AC&labelColor=ECEAE4&color=1B5CFF" alt="最新版本" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat-square&label=CI&labelColor=ECEAE4&color=0F6B3E" alt="CI 状态" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-141821?style=flat-square&labelColor=ECEAE4" alt="Apache-2.0 协议" /></a>
</p>

<p>
  <a href="https://www.aat.ee/projects/dive-makeup" target="_blank" rel="noopener" title="aat.ee Top 1 Daily Winner"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.aat.ee/images/badges/top1-dark.svg" /><img src="https://www.aat.ee/images/badges/top1-light.svg" alt="aat.ee Top 1 Daily Winner" height="44" /></picture></a>&nbsp;&nbsp;<a href="https://hicyou.com" target="_blank" rel="dofollow" title="Featured on HiCyou"><picture><source media="(prefers-color-scheme: dark)" srcset="https://hicyou.com/badge/featured-dark.svg" /><img src="https://hicyou.com/badge/featured-light.svg" alt="Featured on HiCyou" height="44" /></picture></a>
</p>

<p>
  <a href="#界面预览">界面预览</a> ·
  <a href="#为什么选择-dive-makeup">核心优势</a> ·
  <a href="#下载安装">下载安装</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#安全与多进程架构">安全架构</a> ·
  <a href="https://dive.makeup/zh/skills">桌面技能库</a>
</p>

<br />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/readme/zh/hero-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="./docs/assets/readme/zh/hero-light.png" />
  <img src="./docs/assets/readme/zh/hero-light.png" width="100%" alt="Dive Makeup v0.9.0 北欧极光陶釉界面 — 紧凑悬浮岛、统一任务面板与 3-Tab 控制中心" />
</picture>

</div>

> [!NOTE]
> **官方唯一渠道声明**：**[dive.makeup](https://dive.makeup)** 与 **[github.com/web-casa/divemakeup](https://github.com/web-casa/divemakeup)** 是本项目唯一官方地址。任何如 `divemakeup.cn`、`divemakeup.com` 等仿冒域名均与我们**无关**，下载后请核对 `SHA256SUMS.txt`。

---

## v0.9.0 全新亮点

- **「北欧极光陶釉」浅/深双主题** — 哑光丹麦石灰岩与曜石陶釉画布、雕塑级珠光表面配克莱因钴蓝（`#1B5CFF`），全套 12 张干净重绘插画，全部色彩组合达标 WCAG AA。
- **3 态紧凑悬浮岛** — 待机平静陶白胶囊、说话时实时克莱因蓝声波与尾词预览、执行时 2px 钴蓝发光边框 + `第 N 步` 徽章 + 一键停止。
- **460px 统一任务面板** — 诚实展示当前真实步骤（绝不编造假总步数）、最近任务一键**重放**与 **0-LLM 确定性撤销**、底部安全模式与语音开关。
- **3-Tab 极简控制中心 &amp; 3 步水平引导** — 从 7 个标签收拢为「**AI 与语音**」「**安全与权限**」「**通用**」；引导页重构为 `1 授权 → 2 连接 AI → 3 试一句`，内置 4 颗接地气日常示例芯片（8 国语言）。

完整历史版本变更请参阅 **[`CHANGELOG.md`](./CHANGELOG.md)** 或 **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)**。

---

## 界面预览

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/task-panel-showcase.png" width="100%" alt="3 态悬浮岛与 460px 统一任务面板" />
      <br /><sub><strong>3 态悬浮岛 &amp; 460px 统一任务面板</strong><br />待机 · 实时声波 · 执行步数徽章 · 诚实步骤路线与 0-LLM 一键撤销</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/macos-real-desktop.png" width="100%" alt="macOS 3-Tab 极简控制中心" />
      <br /><sub><strong>3-Tab 极简控制中心（macOS）</strong><br />首屏聚焦当前 AI 平台与语音开关，高级模型路由与密钥库一键展开</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/onboarding-models.png" width="100%" alt="3 步引导与 2+2 AI 配置向导" />
      <br /><sub><strong>3 步引导 &amp; 2+2 AI 配置</strong><br />多模型平台、CLI 订阅桥接、5 后端本地引擎与 API 密钥自由选择</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/macos-dark-desktop.png" width="100%" alt="macOS 深色曜石陶釉主题实拍" />
      <br /><sub><strong>曜石陶釉深色模式（macOS 实拍）</strong><br />哑光曜石表面配克莱因钴蓝，深浅双主题全量达标 WCAG AA</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>展开更多界面（13 个桌面技能、5 后端本地引擎、独立安全审批弹窗、原生回放时间线）</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/skills-practice.png" width="100%" alt="13 个官方签名桌面技能" />
      <br /><sub><strong>13 个官方桌面技能</strong> — Ed25519 离线签名只读视觉指引 + 录制个人技能</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/control-center-local-engine.png" width="100%" alt="5 后端本地大模型引擎" />
      <br /><sub><strong>5 后端本地引擎</strong> — 内置 <code>llama-server</code>、Ollama、LM Studio、Lemonade 与 oMLX</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/isolated-approval.png" width="100%" alt="独立隔离安全审批弹窗" />
      <br /><sub><strong>独立隔离安全审批</strong> — 独立操作系统进程 + 350ms 物理点击确认</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/replay-timeline.png" width="100%" alt="原生 GPU 审计回放时间线" />
      <br /><sub><strong>原生 GPU 回放时间线</strong> — 脱敏逐步审计与屏幕投影复盘</sub>
    </td>
  </tr>
</table>

</details>

---

## 为什么选择 Dive Makeup

如果你喜欢 **OpenAI Skydive** 的实时看屏与语音协作体验，但需要跨平台、开源可审计和自由选择模型：

| 对比维度 | Dive Makeup `v0.9.0` | 闭源同类桌面助手 |
| :--- | :--- | :--- |
| **系统支持** | **macOS 14+**、**Windows 10/11**、**Linux（Wayland &amp; X11）**（`arm64` / `amd64`） | 单一系统或仅限最新版 |
| **体积与性能** | **100% 纯 Go + MyGo 原生 GPU**（约 30 MB 内存、`CGO_ENABLED=0`、零 Electron） | 笨重浏览器内核 |
| **模型与费用** | **自带密钥 + 5 后端本地零成本引擎 + CLI 桥接**（通义千问、Gemini、OpenAI、MOSS、豆包、OpenCode Go、Ollama 等） | 绑定单一高价云端订阅 |
| **安全与控制** | **4 档安全模式**（全开放 / AI 自动 / 审批 / 只读）、独立隔离审批进程、`<15ms` 急停接管与 **0-LLM 撤销** | 权限边界黑盒 |
| **开放生态** | **13 个签名桌面技能**（[`dive.makeup/zh/skills`](https://dive.makeup/zh/skills)）+ **MCP 2.0**（`stdio` &amp; HTTP/SSE） | 封闭插件体系 |
| **开源协议** | **100% 净室 `Apache-2.0`**（OSI 认证开源协议） | 闭源专有软件 |

---

## `Skydive-Arena` 真机黑盒评测

在真实隔离的 **Windows 11 LTSC 2024（`26100.1742`）** 桌面上，以纯截图 + 原生 `SendInput` + `SafetyBroker` 完整黑盒实测（**零 DOM/CDP 注入**，上游锁定 `MiG-NJU/MiniSkydive` @ `ff8065f`）：

<p align="center">
  <img src="./docs/assets/readme/zh/benchmark.svg" width="100%" alt="Dive Makeup v0.9.3 Skydive-Arena Windows 11 Core 5 真机黑盒评测" />
</p>

| 运行轮次 / 参考基线 | 通道与模式 | Core 5 均分 | 较 `20.0` | KV-Cache 命中 |
| :--- | :--- | :---: | :---: | :---: |
| **`GLM-5.4`**（`Sys12`） | OpenCode Go · `prefix_cache`（`64帧`） | **`443.0`** | **`22.15×`** | `53.7%` |
| **`DeepSeek-V4.1-Flash` R2**（`Sys12`） | OpenCode Go · `prefix_cache`（`64帧`） | **`416.6`** | **`20.83×`** | `61.1%` |
| **`MiniMax-M4`**（`Sys12`） | OpenCode Go · `prefix_cache`（`64帧`） | **`319.2`** | **`15.96×`** | **`67.8%`** |
| `Baseline CUA`（*论文 Core 5 参考*） | `arXiv:2612.35593` 多模态基线 | `618.8` | — | — |
| `v0.9.3 早期基线` | `deepseek-flash` · `single_turn + off` | `20.0` | `1.00×` | — |

<sub>纯单路视觉离散截图（`0.1–0.5 Hz`）在 Core 5 子集上超越论文实时对照 `Open-Skydive`（`292.0`）与 `Freefall`（`335.2`）。完整榜单、方法论、真机 Bug 修复、结算截图与 `dive-eval` 复现命令见 **[`docs/SKYDIVE_ARENA_BENCHMARK.zh-CN.md`](./docs/SKYDIVE_ARENA_BENCHMARK.zh-CN.md)**。</sub>

---

## 工作原理

<p align="center">
  <img src="./docs/assets/readme/zh/workflow.svg" width="100%" alt="Dive Makeup 四步安全工作流：隐私边界观察、实时引导与执行、高危独立审批、随时急停与撤销" />
</p>

---

## 下载安装

前往 **[GitHub Releases](https://github.com/web-casa/divemakeup/releases/latest)** 或 **[dive.makeup/zh](https://dive.makeup/zh)** 获取安装包：

| 平台 | 架构 | 安装包格式 | 说明 |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | Apple Developer ID 签名并已通过公证 |
| **Windows 10/11** | `amd64`, `arm64` | `-portable.zip`, `.msix` | 原生 DXGI 抓屏、HDR 色调映射与 UIA 定位（[签名说明](docs/CODE_SIGNING_POLICY.md)） |
| **Linux** | `amd64`, `arm64` | `.deb`, `.rpm`, `.pkg.tar.zst`, `.tar.gz`, AUR `divemakeup-bin` | 纯 Go（`purego`）原生支持 Wayland Portal/PipeWire 与 X11 |

---

## 快速开始

需安装 **Go 1.27.5**（`GOTOOLCHAIN=local`），统一通过 `dive-launcher` 启动：

```bash
# 编译全部 7 个协作进程并启动（自动跟随系统语言）
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang zh

# 一键输出 MCP 2.0 配置（支持 antigravity | claude | cursor | codex | opencode | all）
./bin/dive-launcher --print-mcp-config --mcp-host claude
```

<details>
<summary><strong>开发者门禁验证、诊断命令、模糊测试与本地打包</strong></summary>

```bash
# 只读自检诊断、性能基准与离线沙盒评测
./bin/dive-launcher --doctor --json
./bin/dive-launcher --bench --json
./bin/dive-launcher --eval

# 完整 CI 安全门禁（AST 白名单、6 架构 CGO_ENABLED=0 交叉编译、-race 竞态测试与商店门禁）
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh

# 模糊测试、微基准与确定性视觉回归测试
make fuzz FUZZ_TIME=10s
make bench
make visual-offline

# 本地复现安装包构建
VERSION=0.9.0 ARCH=arm64 ./scripts/package_macos.sh
VERSION=0.9.0 ARCH=amd64 ./scripts/package_windows.sh
VERSION=0.9.0 ARCH=amd64 ./scripts/package_linux.sh
```

</details>

---

## 安全与多进程架构

Dive Makeup 将原生 GPU 界面与 **Zero-MyGo 纯 Go 核心**按 7 个独立进程硬隔离。界面进程 `cmd/dive` 不链接任何键鼠写入或数据库代码，所有受控写入均受系统级进程身份校验、HMAC-SHA256 IPC、实时物理接管守护与独立审批弹窗保护。

<p align="center">
  <img src="./docs/assets/readme/zh/architecture.svg" width="100%" alt="Dive Makeup 多进程纵深安全隔离架构" />
</p>

<details>
<summary><strong>7 进程安全边界表、架构决策记录（ADR）与合规文档</strong></summary>

| 进程 | 职责 | 硬性隔离门禁 |
| :--- | :--- | :--- |
| `cmd/dive-launcher` | 统一 `.app` / MSIX / Linux 入口与进程编排 | Zero-MyGo、零 Broker/执行器/SQLite |
| `cmd/dive` | 原生 GPU 界面（悬浮岛、任务面板、控制中心、画圈白板） | ADR-0002/0004 只读白名单、零写入依赖 |
| `cmd/dive-broker` | `SafetyBroker`、HMAC IPC、执行器、`ActionJournal`、SQLite WAL | Zero-MyGo、Fail-Closed 接管与目标校验 |
| `cmd/dive-approval` | 极简独立审批窗（仅允许 350ms 物理点击确认） | 零 DSL/UI/Broker/Store 依赖 |
| `cmd/dive-supervisor` | Broker 看门狗与崩溃键鼠状态安全释放 | Zero-MyGo |
| `cmd/dive-runtime` | 实时语音 + 经典双引擎规划器与 CLI 订阅桥接 | Zero-MyGo、零 Broker/执行器/Store |
| `cmd/dive-mcp` | 官方 Go MCP 2.0 服务端（`stdio` + 本地 HTTP/SSE） | Zero-MyGo、Observe-First 护栏 |

- **设计与文档**：[Skydive-Arena 真机评测](docs/SKYDIVE_ARENA_BENCHMARK.zh-CN.md) · [设计规范（`v0.9.0`）](docs/DESIGN.md) · [产品概览](PRODUCT.md) · [更新日志](CHANGELOG.md) · [路线图](docs/ROADMAP.md) · [QA 与真机验证](qa/README.md)
- **架构决策（ADR）**：[ADR-0001](docs/adr/0001-architecture-baseline.md) · [ADR-0002](docs/adr/0002-m1-readonly-boundaries.md) · [ADR-0003](docs/adr/0003-m15-controlled-execution.md) · [ADR-0004](docs/adr/0004-unified-launcher-roleui-ipc.md) · [ADR-0005](docs/adr/0005-m15-optional-accessibility-boundaries.md) · [ADR-0006](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- **合规与透明**：[净室声明](docs/CLEANROOM.md) · [代码签名政策](docs/CODE_SIGNING_POLICY.md) · [隐私政策](https://dive.makeup/zh/privacy) · [支持中心](https://dive.makeup/zh/support) · [Apache-2.0 许可证](LICENSE)

</details>

---

<p align="center">
  <sub>100% 净室 <a href="LICENSE">Apache-2.0</a> 开源项目 · 独立开源实现，与 OpenAI 或 Skydive 无关联。</sub>
</p>
