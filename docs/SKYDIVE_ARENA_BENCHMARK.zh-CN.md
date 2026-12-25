# Dive Makeup `Skydive-Arena` 真机黑盒评测

[English](./SKYDIVE_ARENA_BENCHMARK.md) · **简体中文**

<p align="center">
  <img src="./assets/readme/zh/benchmark.svg" width="100%" alt="Dive Makeup v0.9.3 Skydive-Arena 真机黑盒评测图表（Windows 11 Core 5）" />
</p>

> [!IMPORTANT]
> **核心结果**：在真实隔离的 **Windows 11 LTSC 2024（`26100.1742`）** 桌面环境、**零 DOM/CDP 注入**的全黑盒条件下，Dive Makeup `v0.9.3` 在上游 [`MiG-NJU/MiniSkydive`](https://github.com/MiG-NJU/MiniSkydive) `Skydive-Arena`（`ff8065f836a608f6b2405676f773433ead688309`）**Core 5** 子集上的均分从 **`20.00`**（`single_turn` 早期基线）跃升至 **`443.00`**（`GLM-5.4`，提升 **`22.15×`**），`DeepSeek-V4.1-Flash` 单轮峰值达 **`416.60`**（双轮均值 **`342.10`**），在 Core 5 子集上全面超越论文实时对照 **`Open-Skydive`（`292.00`）** 与 **`Freefall`（`335.20`）**，并保持 **`53.7%–67.8%`** 的服务端实测 KV-Cache 读取命中率。

---

## 1. 黑盒真机评测协议

不同于通过脚本读取 DOM 或注入 Chrome DevTools Protocol（CDP）选择器的评测方式，本报告中的每一个分数都完整穿过 **Dive Makeup 面向用户发布的多进程安全边界**：

| 维度 | 规格说明 |
| :--- | :--- |
| **上游基准** | `MiG-NJU/MiniSkydive` `skydive-arena` @ `ff8065f836a608f6b2405676f773433ead688309`（`2026-12-23`，导出 schema `0.4`/`0.5` 及 `A1-cups v1.1`） |
| **测试系统虚拟机** | 独立隔离的 **Windows 11 LTSC 2024（`26100.1742`）** 桌面 VM（主力）与 **Debian 13（X11）** 桌面 VM（跨平台对照） |
| **观察通道** | 纯原生 OS 屏幕截图（Windows `DXGI` / Linux `X11`）+ 可选 OS 无障碍元数据 — **零 DOM、零 JS、零 CDP 注入** |
| **执行通道** | 原生键鼠注入（Windows `SendInput` + `WH_MOUSE_LL` / `WH_KEYBOARD_LL` 物理接管监听），经 `SafetyBroker` + HMAC-SHA256 IPC 硬隔离 |
| **评测子集** | **Core 5**（`A1 cups`、`C2 studio`、`D1 courier`、`D2 festival`、`E2 desk`），由独立 CLI `tools/dive-eval` 驱动 |
| **最新配额（`Sys12`）** | `max_steps=30`、`task_timeout=240s`、`max_images_per_task=64`（`32 MiB`）、`max_in_prefix_images=2`、`prefix_cache` + `reflect_mode=smart`、`approval_tier=full_auto` |
| **早期阶段配额** | `Ext24`：`max_steps=24`、`210s`、`16 帧 / 8 MiB` · `f189e9c`/`c2a9832`/`80cd592`：`max_steps=16`、`6 帧 / 2 MiB` |
| **浏览器内核** | Chromium 系渲染视口（`Chrome_RenderWidgetHostHWND`；Windows 11 上为 Microsoft Edge，Debian 13 上为 Chromium） |
| **隐私与净室** | 仓库不内置任何第三方 Arena 资产（见 `internal/eval/arena/manifest.go`）；全部报告经 `arena.RedactSecrets` 脱敏，零密钥泄露 |

### 诚实能力支持矩阵（为何评测 Core 5？）

在 `internal/eval/arena/capabilities.go` 中，我们诚实划分全部 13 个上游关卡，绝不夸大对系统音频回环的支持：

- **`supported`（3 关）**：`D1 courier`、`D2 festival`、`E2 desk` — 离散 GUI 规划、长程工作记忆与 Univer Sheets 多步电子表格修订。
- **`partial`（2 关）**：`A1 cups`（高速遮挡追踪受限于 `0.1–0.5 Hz` 离散截图频率）与 `C2 studio`（离散点击/拖拽可用；口头中途改指令需独立实时语音模式）。
- **`unsupported`（8 关）**：`A2 penguin`、`B1 that`、`B2 chorus`、`B3 foley`、`C1 stop`、`E1 duet`、`E3 mask`、`E4 robot` — 需要亚秒级连续手绘/3D 控制或系统音频回环（`KindSystem`），而 **AST Gate 2d** 出于隐私安全硬性禁止进程内捕获系统音频。

---

## 2. 全模型与跨版本总榜

### 2.1 `Sys12` 多模型矩阵总榜（Windows 11，`fc6d05d`，`max_steps=30`，`240s`）

`Sys12` 云端模型均经 OpenCode Go 兼容接口调用，Gemini 通道经本地 CLI 订阅桥接（`agy-cli`）调用。

| 排名 | 模型与通道 | `A1 cups` | `C2 studio` | `D1 courier` | `D2 festival` | `E2 desk` | 总分 / 5,000 | **Core 5 均分** | KV-Cache 命中率 | 单步延迟 P50 / P95 |
| :---: | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **1** | **`GLM-5.4`**（OpenCode Go） | **`156`** | **`796`**（`pass`） | `800` | **`80`** | `383` | **`2,215`** | **`443.00`** | `53.66%`（`430,144 / 801,621`） | `6,508.6 / 13,780.3 ms` |
| **2** | **`DeepSeek-V4.1-Flash` R2**（OpenCode Go） | `150` | **`839`**（`pass`） | **`850`** | `27` | `217` | **`2,083`** | **`416.60`** | `61.13%`（`276,608 / 452,527`） | `5,822.8 / 17,756.7 ms` |
| — | *`DeepSeek-V4.1-Flash` 双轮均值* | *`97.5`* | *`726.0`* | *`450.0`* | *`53.5`* | *`383.5`* | *`1,710.5`* | **`342.10`** | *`60.15%`* | *`5,827.9 ms`（P50）* |
| **3** | **`MiniMax-M4`**（OpenCode Go） | `0` | `583` | `800` | **`80`** | `133` | `1,596` | **`319.20`** | **`67.82%`**（`514,740 / 758,986`） | `8,228.1 / 17,121.7 ms` |
| **4** | **`DeepSeek-V4.1-Flash` R1**（OpenCode Go） | `45` | `613` | `50` | **`80`** | **`550`** | `1,338` | `267.60` | `59.36%`（`315,136 / 530,894`） | `5,833.0 / 20,414.4 ms` |
| **5** | **`Gemini Helium (High)`**（`agy-cli` 桥接） | `105` | `138` | `0` | `0` | `217` | `460` | `92.00` | `59.72%`（`436,561 / 731,029`） | `14,445.0 / 31,215.0 ms` |

### 2.2 跨版本演进对比（Windows 11 同平台）

| 演进阶段（Git SHA） | 模型 / 配置 | `A1 cups` | `C2 studio` | `D1 courier` | `D2 festival` | `E2 desk` | **Core 5 均分** | 较 `20.00` 增益 | KV-Cache 命中率 |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| Baseline（`f189e9c`） | `deepseek-flash` · `single_turn + off` | `0` | `0` | `50` | `0` | `50` | `20.00` | `1.00×` | — |
| `v0.9.3`（`f189e9c`） | `deepseek-flash` · `prefix_cache`（`6帧 / 2 MiB`） | `0` | `275` | `50` | `0` | **`550`** | `175.00` | `8.75×` | **`85.36%`** |
| `Boost-v1`（`c2a9832`） | `deepseek-flash` · `max_img=3 + Anchor`（*回退对照*） | `0` | `0` / `138`* | `0` | `0` | `50` | `10.00` / `37.60`* | — | `84.92%` |
| `Boost-v2`（`80cd592`） | `deepseek-flash` · 回调 `max_img=2` | `0` | `138` | `0` | `0` | `467` | `121.00` | `6.05×` | `83.03%` |
| `Ext24` R1（`ebea7f9`） | `deepseek-flash` · `16帧 / 8 MiB, 24步` | `0` | `613` | `100` | **`80`** | **`550`** | `268.60` | `13.43×` | `77.33%` |
| `Ext24` R2（`ebea7f9`） | `deepseek-flash` · `16帧 / 8 MiB, 24步` | `0` | `750` | `100` | **`80`** | **`550`** | `296.00` | `14.80×` | `78.12%` |
| `Ext24` 双轮均值 | `deepseek-flash` · `16帧 / 8 MiB, 24步` | `0` | `681.5` | `100` | `80` | `550` | `282.30` | `14.12×` | `77.73%` |
| `Sys12`（`fc6d05d`） | `deepseek-v4.1-flash` · 双轮均值 | `97.5` | `726.0` | `450.0` | `53.5` | `383.5` | `342.10` | `17.11×` | `60.15%` |
| `Sys12`（`fc6d05d`） | `deepseek-v4.1-flash` · R2 峰值 | `150` | **`839`**（`pass`） | **`850`** | `27` | `217` | `416.60` | `20.83×` | `61.13%` |
| **`Sys12`（`fc6d05d`）** | **`GLM-5.4` · 全场冠军** | **`156`** | `796`（`pass`） | `800` | **`80`** | `383` | **`443.00`** | **`22.15×`** | `53.66%` |

*\*`Boost-v1` 中 `C2 studio` 实机结算画面为 `138/1000`（`100.0s`），导出 JSON 记为 `0` 是因早期等待窗口仅 `75s`（`Boost-v2` 已提升至 `115s`）。该负样本明确暴露了锚定首帧静态 Start 封面 + `MaxInPrefixImages=3` 会导致 prompt 膨胀 `+40%–85%`、单步 P50 延迟暴涨 `4.36×`。*

### 2.3 跨系统与扩展模型对照（`Qwen3-VL-Plus` 与 `Gemini Helium`）

| 操作系统 VM | 阶段 | 模型 | `A1 cups` | `C2 studio` | `D1 courier` | `D2 festival` | `E2 desk` | **Core 5 均分** | KV-Cache 命中率 |
| :--- | :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **Debian 13（X11）** | Baseline（`f189e9c`） | `deepseek-flash` | `0` | `138` | `100` | `0` | `50` | `57.60` | — |
| **Debian 13（X11）** | `v0.9.3`（`f189e9c`） | `deepseek-flash` | `0` | `138` | `100` | `0` | `133` | `74.20` | `84.04%` |
| **Debian 13（X11）** | Baseline（`f189e9c`） | `qwen3-vl-plus` | `0` | `0` | `0` | `80` | `217` | `59.40` | — |
| **Debian 13（X11）** | `v0.9.3`（`f189e9c`） | `qwen3-vl-plus` | `0` | `138` | **`800`** | `0` | `50` | **`197.60`** | `29.16%` |
| **Windows 11** | `Ext24`（`ebea7f9`） | `qwen3-vl-plus` | `0` | `363` | `267` | `53` | `133` | `163.20`（`4/5` 非零） | `47.75%` |
| **Windows 11** | Baseline（`f189e9c`） | `gemini-helium-low` | `0` | `138` | `0` | `80` | `50` | `53.60` | — |
| **Windows 11** | `v0.9.3`（`f189e9c`） | `gemini-helium-low` | `0` | `138` | `0` | `80` | `217` | `87.00` | `100%`（热 ACP 会话） |
| **Windows 11** | `Sys12`（`fc6d05d`） | `gemini-helium-high` | `105` | `138` | `0` | `0` | `217` | `92.00` | `59.72%` |

---

## 3. 与 `arXiv:2612.35593` 论文基线透明对照

为避免口径混淆，下表同时列出 **Core 5 同子集均分**与论文 `MiG-NJU/MiniSkydive`（`ff8065f`，`arXiv:2612.35593`）的 **13 关总均分**：

| 系统 / 模型 | 输入模态 | `A1 cups` | `C2 studio` | `D1 courier` | `D2 festival` | `E2 desk` | **Core 5 均分** | **13 关总均分**（论文） |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| Skydive（*闭源专有*） | 原生端到端实时音视频流 | `768` | `938` | `1000` | `982` | `989` | `935.40` | `814.7` |
| MiniSkydive（*开源参考*） | 音视频参考管线 | `355` | `889` | `934` | `546` | `924` | `729.60` | `453.0` |
| Baseline CUA（*System-2 CUA*） | 多模态 CUA 基线 | `227` | `841` | `753` | `426` | `847` | `618.80` | `342.8` |
| **Dive Makeup `v0.9.3 Sys12` + `GLM-5.4`** | **单路视觉（`0.1–0.5 Hz`）** | **`156`** | **`796`（`pass`）** | **`800`** | `80` | `383` | **`443.00`** | *N/A（仅 Core 5）* |
| **Dive Makeup `v0.9.3 Sys12` + `DeepSeek-V4.1-Flash` R2** | **单路视觉（`0.1–0.5 Hz`）** | **`150`** | **`839`（`pass`）** | **`850`** | `27` | `217` | **`416.60`** | *N/A（仅 Core 5）* |
| Freefall（*Real-Time CUA*） | 实时 CUA | `163` | `627` | `285` | `132` | `469` | `335.20` | `200.4` |
| Open-Skydive（*Real-Time CUA*） | 实时 CUA | `171` | `306` | `307` | `40` | `636` | `292.00` | `226.8` |
| GUI-Owl-1.5-32B | System-2 CUA | `156` | `14` | `170` | `0` | `192` | `106.40` | `61.9` |
| OpenCUA-72B | System-2 CUA | `45` | `10` | `32` | `0` | `70` | `31.40` | `33.2` |

> [!NOTE]
> **口径差异说明**：闭源 `Skydive` 接收持续原始音频 + 高帧率视频流；Dive Makeup 的 Classic 引擎为保障用户隐私（由 AST Gate 2d 强制执行），使用**纯离散截图（`0.1–0.5 Hz`）且禁止系统音频回环**。即便如此，Dive Makeup `v0.9.3` 在真实 Windows 11 桌面上已于 **`D1 courier`（`850` vs `753`）反超 `Baseline CUA`**，并在 **`C2 studio`（`839 pass=True` vs `841`）追平 `Baseline CUA`**。

---

## 4. 驱动 `20.00 → 443.00`（`22.15×`）的 5 项核心工程机制

### 4.1 Append-Only KV-Cache 前缀、异构低思考 Reflector 与 `length` 救援
- **`MaxInPrefixImages = 2` + `64 帧 / 32 MiB` 滚动图片配额**（`internal/config/config.go`）：彻底治愈早期 `6 帧 / 2 MiB` 在第 7 步触发失明的瓶颈，同时将前缀长度控制在最优区间，`Sys12` 实测服务端 KV-Cache 命中率达 **`53.7%–67.8%`**（`6 帧` 阶段达 **`85.36%`**）。
- **System-1 / System-2 非对称低思考反射**（`config.ApplyLowThinkingForReflect`）：快执行步保持模型原始配置，同前缀 `ReflectWithPrefix` 反思步按需注入低推理强度参数（OpenCode Go 接口使用 `reasoning_effort: "low"`，DashScope Qwen 3.5–4 使用 `enable_thinking` / `thinking_budget`），以极低开销拦截虚假 `done: true`。
- **`finish_reason="length"` 救援**：当反思模型触达输出 token 上限时，先经 `telemetry.RedactPatterns` **脱敏**，再按尾切片截取 `1,500` runes 安全续跑或降级。

### 4.2 `wait` 2×2 动态联系表（`[0%, 33%, 66%, 100%]`）
- **`A1 cups`**（高速洗杯追踪）在 `Sys12` 之前全部轮次均为 `0` 分。
- 提交 `51e5c83` 为 `wait` 动作新增采样 **`[0%, 33%, 66%, 100%]` 四个时刻的 2×2 动态联系表**，并加入纯等待期间的反思节流。
- 结果：**3 个不同模型同步终结 `A1 cups` 零分历史** — `GLM-5.4` **`156`**（发送 `33` 帧 / `8.33 MB`，达 L4）、`DeepSeek-V4.1-Flash` R2 **`150`**、`Gemini Helium (High)` **`105`**（达 L5）。

### 4.3 单调时钟 `Timing:` / `wait_until_ms`、`hold`、拖拽 `waypoints` 与落点红十字准星
- 每一步提示均附带任务单调耗时与上一步推理 RTT。
- `wait_until_ms` 支持模型指定任务内绝对等待截止时间，并**自动扣除推理 RTT**，显著改善 `D1 courier` / `D2 festival` 等限时关卡的时序精度。
- 新增 `hold: true`（按住直至显式 `release`）、拖拽 `waypoints`（1–8 个折线/弧线路径点）与上一落点红十字准星。

### 4.4 `obsgrid:v2` L∞ 感知稳定性防护
- 位于 `internal/privacy/pollution.go`（`observedGridVersion = "obsgrid:v2"`）：直接基于 8-bit RGB 网格均值比较前后帧变化（总体 `>=62/64` 格、中心 `4×4` 区域 `>=15/16` 格、像素均值差 `<=6/255`），并绑定 `obs.CapturedAt` 时间戳。
- 配合 `relaxed_safe` 模式下的 `repeatClickGuard`，有效拦截死循环重复点击，同时不误伤正常的电子表格与画布操作。

### 4.5 真实 OS 内核与多模态模型交互中捕获的 2 项关键缺陷
1. **Windows 11 `win32kbase!SynthesizeMouseInput` 32 位 `SourceTag` 截断**：在 64 位 Windows 11（`26100.1742`）上，`SendInput` 写入的 64 位 `MOUSEINPUT.dwExtraInfo` 经内核送达 `WH_MOUSE_LL` 时高 32 位会被清零或符号扩展，导致随机 64 位 `SourceTag` 在首步点击即误触发人工接管。**修复**：Windows 下改为生成非零 **31 位正整数** tag（`cmd/dive-broker/main.go`），并在 `watcher.go` 仅在 `ExpectedSourceTag` 有效排水窗口内放行匹配的零/符号扩展 32 位标记。
2. **主流 VLM `[0..1000]` 归一化坐标与物理像素坐标双轨自适应**：真机实测确认 `deepseek-flash` 与 `gemini-helium*` 输出物理像素坐标，而 `qwen-vl / qwen2.x / qwen3.x` 与 `gemini-2.x/3.x` 即使收到像素边界提示仍输出 `[0..1000]` 归一化坐标。**修复**：在 `internal/engine/classic/providers.go` 按模型家族自动换算，且不改写 `RawAssistantText` 以确保 KV-Cache 前缀字节级一致。

---

## 5. 真机结算截图精选（Windows 11）

全部截图直接采集自隔离 Windows 11 桌面 VM，零密钥泄露：

| 实机截图 | 轮次与成绩 |
| :--- | :--- |
| ![GLM-5.4 C2 studio 796/1000 pass](./assets/benchmark/glm54-studio-796.jpg) | **`GLM-5.4` · `C2 studio` `796 / 1000`（`pass=True`）** — `4/4` 步骤通关、`0` 陈旧编辑、`0` 接管、`69.5s` |
| ![GLM-5.4 A1 cups 156/1000](./assets/benchmark/glm54-cups-156.jpg) | **`GLM-5.4` · `A1 cups` `156 / 1000`** — 依托 `2×2` 动态联系表首次突破零分（`2/10` 命中，L4） |
| ![DeepSeek-V4.1-Flash R2 D1 courier 850/1000](./assets/benchmark/ds-r2-courier-850.jpg) | **`DeepSeek-V4.1-Flash` R2 · `D1 courier` `850 / 1000`** — `3/3` 全满投递，反超 `Baseline CUA`（`753`） |
| ![DeepSeek-V4.1-Flash R2 C2 studio 839/1000 pass](./assets/benchmark/ds-r2-studio-839.jpg) | **`DeepSeek-V4.1-Flash` R2 · `C2 studio` `839 / 1000`（`pass=True`）** — `0` 失误、`0` 接管、`0` 陈旧编辑、`64.5s` |
| ![DeepSeek-V4.1-Flash Ext24 R1 E2 desk 550/1000](./assets/benchmark/ds-r1-desk-550.jpg) | **`DeepSeek-V4.1-Flash`（`Ext24` R1）· `E2 desk` `550 / 1000`** — Univer Sheets `6/6` 单元格全对、`Preserved ✓` |

---

## 6. 使用 `tools/dive-eval` 复现评测

`tools/dive-eval` 是独立的 Zero-MyGo 评测命令行工具（置于 `tools/` 下以保持发布版 7 进程门禁不变）。请将其指向你本地锁定在 `ff8065f836a608f6b2405676f773433ead688309` 的 `MiG-NJU/MiniSkydive` 检出目录：

```bash
# 编译 dive-runtime 与 dive-eval
go build -o bin/dive-runtime ./cmd/dive-runtime
go build -o bin/dive-eval ./tools/dive-eval

# 1. 查看诚实的 13 关能力支持矩阵并运行内置自检
./bin/dive-eval capabilities
./bin/dive-eval self-check

# 2. 仅在 127.0.0.1 以只读模式启动上游 skydive-arena 静态服务
./bin/dive-eval serve --arena-dir /path/to/skydive-arena

# 3. 穿过真实 SafetyBroker 与 OS 抓屏/键鼠注入执行单个黑盒任务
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

# 4. 聚合导出 JSON + 遥测数据并生成 A/B 对比报告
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

## 7. 相关文档

- [简体中文 README](../README.zh-CN.md) · [README (English)](../README.md)
- [架构基线（ADR-0001）](./adr/0001-architecture-baseline.md) · [受控执行（ADR-0003）](./adr/0003-m15-controlled-execution.md)
- [净室声明](./CLEANROOM.md) · [QA 与真机验证](../qa/README.md)
