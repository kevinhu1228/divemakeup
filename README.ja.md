<div align="center">

<p>
  <a href="./README.md">English</a> ·
  <a href="./README.zh-CN.md">简体中文</a> ·
  <a href="./README.zh-TW.md">繁體中文</a> ·
  <strong>日本語</strong> ·
  <a href="./README.ko.md">한국어</a> ·
  <a href="./README.de.md">Deutsch</a> ·
  <a href="./README.es.md">Español</a> ·
  <a href="./README.fr.md">Français</a>
</p>

<img src="./packaging/assets/logo.svg" width="68" height="68" alt="Dive Makeup ロゴ" />

<h1>Dive Makeup</h1>

<p>
  <strong>ひと言で依頼、そのまま完了を見守る。</strong><br />
  オープンソース＆クロスプラットフォームのリアルタイム視覚デスクトップ案内・制御可能 AI 操作コンパニオン — 100% Pure Go + MyGo ネイティブ GPU（約 30 MB RAM・Electron 不使用）。
</p>

<p>
  <a href="https://dive.makeup/ja"><img src="https://img.shields.io/badge/Website-dive.makeup-1B5CFF?style=flat-square&labelColor=ECEAE4" alt="公式サイト" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat-square&label=Release&labelColor=ECEAE4&color=1B5CFF" alt="最新リリース" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat-square&label=CI&labelColor=ECEAE4&color=0F6B3E" alt="CI ステータス" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-141821?style=flat-square&labelColor=ECEAE4" alt="Apache-2.0 ライセンス" /></a>
</p>

<p>
  <a href="https://www.aat.ee/projects/dive-makeup" target="_blank" rel="noopener" title="aat.ee Top 1 Daily Winner"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.aat.ee/images/badges/top1-dark.svg" /><img src="https://www.aat.ee/images/badges/top1-light.svg" alt="aat.ee Top 1 Daily Winner" height="44" /></picture></a>&nbsp;&nbsp;<a href="https://hicyou.com" target="_blank" rel="dofollow" title="Featured on HiCyou"><picture><source media="(prefers-color-scheme: dark)" srcset="https://hicyou.com/badge/featured-dark.svg" /><img src="https://hicyou.com/badge/featured-light.svg" alt="Featured on HiCyou" height="44" /></picture></a>
</p>

<p>
  <a href="#スクリーンショット">スクリーンショット</a> ·
  <a href="#選ばれる理由">選ばれる理由</a> ·
  <a href="#ダウンロード">ダウンロード</a> ·
  <a href="#クイックスタート">クイックスタート</a> ·
  <a href="#セキュリティとアーキテクチャ">アーキテクチャ</a> ·
  <a href="https://dive.makeup/ja/skills">スキル一覧</a>
</p>

<br />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/readme/ja/hero-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="./docs/assets/readme/ja/hero-light.png" />
  <img src="./docs/assets/readme/ja/hero-light.png" width="100%" alt="Dive Makeup v0.9.0 Nordic Sculpted Ceramic インターフェース" />
</picture>

</div>

> [!NOTE]
> **公式チャネルのご案内**：**[dive.makeup](https://dive.makeup)** と **[github.com/web-casa/divemakeup](https://github.com/web-casa/divemakeup)** が唯一の公式配布元です。類似ドメイン（`divemakeup.cn` / `divemakeup.com` 等）とは一切関係ありません。ダウンロード時は `SHA256SUMS.txt` をご確認ください。

---

## v0.9.0 の主な進化

- **Nordic Sculpted Ceramic（ライト／ダーク）** — マットなライムストーンとオブシディアン陶磁サーフェスにクラインコバルト（`#1B5CFF`）を配し、全トークンで WCAG AA を達成。12 点のイラストもクリーンルームで刷新。
- **3 状態コンパクト・フローティングアイランド** — 待機時の穏やかなカプセル、音声入力中のリアルタイム波形、実行中の発光ボーダー＋`ステップ N` バッジ＋即時停止ボタン。
- **460px 統合タスクパネル** — 進行中の実ステップ表示、最近のタスクからのワンクリック**再実行**と **0-LLM 元に戻す**、下部の安全モード＆音声トグル。
- **3 タブ・コントロールセンター &amp; 3 ステップ導入** — 7 タブを「**AI と音声**」「**安全と権限**」「**一般**」へ整理。導入も `1 権限 → 2 AI 接続 → 3 ひと言試す`（日常チップ 4 種）へ簡潔化。

全バージョンの履歴は **[`CHANGELOG.md`](./CHANGELOG.md)** または **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)** をご覧ください。

---

## スクリーンショット

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/task-panel-showcase.png" width="100%" alt="3 状態フローティングアイランドと統合タスクパネル" />
      <br /><sub><strong>フローティングアイランド &amp; 統合タスクパネル</strong><br />待機・音声波形・実行ステップ・ワンクリック再実行＆元に戻す</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/macos-real-desktop.png" width="100%" alt="macOS 3 タブ・コントロールセンター" />
      <br /><sub><strong>3 タブ・コントロールセンター（macOS）</strong><br />現在の AI と音声を最優先表示、詳細ルーティングは必要時のみ展開</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/onboarding-models.png" width="100%" alt="3 ステップ導入と 2+2 AI セットアップ" />
      <br /><sub><strong>3 ステップ導入 &amp; 2+2 AI 選択</strong><br />マルチモデル基盤・CLI ブリッジ・5 バックエンドローカル LLM・API キー</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/macos-dark-desktop.png" width="100%" alt="macOS ダークモード実機スクリーンショット" />
      <br /><sub><strong>オブシディアン陶磁ダークモード（macOS）</strong><br />マットな暗色サーフェス＋クラインコバルト、全トークン WCAG AA 対応</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>さらに見る（デスクトップスキル・ローカルエンジン・独立承認ウィンドウ・リプレイ）</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/skills-practice.png" width="100%" alt="13 公式デスクトップスキル" />
      <br /><sub><strong>13 公式デスクトップスキル</strong> — Ed25519 署名付き視覚ガイド</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/control-center-local-engine.png" width="100%" alt="5 バックエンドローカルエンジン" />
      <br /><sub><strong>5 バックエンドローカルエンジン</strong> — 内蔵 <code>llama-server</code> / Ollama / LM Studio / Lemonade / oMLX</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/isolated-approval.png" width="100%" alt="独立セキュリティ承認ウィンドウ" />
      <br /><sub><strong>独立セキュリティ承認</strong> — 別プロセス＋350ms 物理クリック確認</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/replay-timeline.png" width="100%" alt="ネイティブ GPU リプレイタイムライン" />
      <br /><sub><strong>ネイティブ GPU リプレイ</strong> — マスク済み監査ステップ再生</sub>
    </td>
  </tr>
</table>

</details>

---

## 選ばれる理由

| 比較項目 | Dive Makeup `v0.9.0` | クローズド製品 |
| :--- | :--- | :--- |
| **対応 OS** | **macOS 14+**・**Windows 10/11**・**Linux（Wayland &amp; X11）**（`arm64` / `amd64`） | 単一 OS・最新版限定 |
| **軽量性** | **100% Pure Go + MyGo GPU**（約 30 MB RAM・`CGO_ENABLED=0`） | 重い WebView / Electron |
| **モデル選択** | **BYOK + 5 バックエンド無料ローカル + CLI ブリッジ**（Qwen / Gemini / OpenAI / MOSS / Ollama 等） | 単一クラウド固定 |
| **安全性** | **4 段階安全モード**・独立承認プロセス・`<15ms` 即時引き継ぎ・**0-LLM 元に戻す** | 不透明な権限 |
| **エコシステム** | **13 署名済み視覚スキル**（[`dive.makeup/ja/skills`](https://dive.makeup/ja/skills)）+ **MCP 2.0** | 非公開プラグイン |
| **ライセンス** | **クリーンルーム `Apache-2.0`** | プロプライエタリ |

---

## `Skydive-Arena` 実機ブラックボックスベンチマーク

隔離された実機 **Windows 11 LTSC 2024（`26100.1742`）** デスクトップ上で、純粋なスクリーンショット・ネイティブ `SendInput`・`SafetyBroker` 経由のみで計測（**DOM/CDP 注入ゼロ**、上流 `MiG-NJU/MiniSkydive` @ `ff8065f`）：

<p align="center">
  <img src="./docs/assets/readme/en/benchmark.svg" width="100%" alt="Dive Makeup v0.9.3 Skydive-Arena Windows 11 Core 5 ベンチマーク" />
</p>

| 実行 / 参照ベースライン | チャネル・モード | Core 5 平均 | `20.0` 比 | KV-Cache ヒット率 |
| :--- | :--- | :---: | :---: | :---: |
| **`GLM-5.4`**（`Sys12`） | OpenCode Go · `prefix_cache`（`64枚`） | **`443.0`** | **`22.15×`** | `53.7%` |
| **`DeepSeek-V4.1-Flash` R2**（`Sys12`） | OpenCode Go · `prefix_cache`（`64枚`） | **`416.6`** | **`20.83×`** | `61.1%` |
| **`MiniMax-M4`**（`Sys12`） | OpenCode Go · `prefix_cache`（`64枚`） | **`319.2`** | **`15.96×`** | **`67.8%`** |
| `Baseline CUA`（*論文 Core 5 参照*） | `arXiv:2612.35593` マルチモーダル | `618.8` | — | — |
| `v0.9.3 初期ベースライン` | `deepseek-flash` · `single_turn + off` | `20.0` | `1.00×` | — |

<sub>単一ストリーム離散視覚（`0.1–0.5 Hz`）ながら Core 5 で論文参照の `Open-Skydive`（`292.0`）および `Freefall`（`335.2`）を上回りました。詳細スコア・スクリーンショット・再現手順：**[`docs/SKYDIVE_ARENA_BENCHMARK.md`](./docs/SKYDIVE_ARENA_BENCHMARK.md)**。</sub>

---

## 仕組み

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="4 ステップの安全な視覚ガイド＆実行フロー" />
</p>

---

## ダウンロード

**[GitHub Releases](https://github.com/web-casa/divemakeup/releases/latest)** または **[dive.makeup/ja](https://dive.makeup/ja)** から入手できます。

| プラットフォーム | アーキテクチャ | パッケージ | 備考 |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | Apple Developer ID 署名・公証済み |
| **Windows 10/11** | `amd64`, `arm64` | `-portable.zip`, `.msix` | DXGI・HDR トーンマッピング・UIA 対応（[署名ポリシー](docs/CODE_SIGNING_POLICY.md)） |
| **Linux** | `amd64`, `arm64` | `.deb`, `.rpm`, `.pkg.tar.zst`, `.tar.gz`, AUR `divemakeup-bin` | Wayland Portal/PipeWire &amp; X11（`purego`・`CGO_ENABLED=0`） |

---

## クイックスタート

**Go 1.27.5**（`GOTOOLCHAIN=local`）が必要です。起動は常に `dive-launcher` 経由で行います：

```bash
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang ja

# MCP 2.0 設定出力（antigravity | claude | cursor | codex | opencode | all）
./bin/dive-launcher --print-mcp-config --mcp-host claude
```

<details>
<summary><strong>開発者向け検証ゲート・診断・ビルドコマンド</strong></summary>

```bash
./bin/dive-launcher --doctor --json
./bin/dive-launcher --eval
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
```

</details>

---

## セキュリティとアーキテクチャ

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Dive Makeup マルチプロセス分離アーキテクチャ" />
</p>

<details>
<summary><strong>設計ドキュメント（ADR）とコンプライアンス</strong></summary>

- [Skydive-Arena ベンチマーク](docs/SKYDIVE_ARENA_BENCHMARK.md) · [デザイン仕様（`v0.9.0`）](docs/DESIGN.md) · [変更履歴](CHANGELOG.md) · [ロードマップ](docs/ROADMAP.md) · [QA &amp; E2E](qa/README.md)
- [ADR-0001](docs/adr/0001-architecture-baseline.md) · [ADR-0002](docs/adr/0002-m1-readonly-boundaries.md) · [ADR-0003](docs/adr/0003-m15-controlled-execution.md) · [ADR-0004](docs/adr/0004-unified-launcher-roleui-ipc.md) · [ADR-0005](docs/adr/0005-m15-optional-accessibility-boundaries.md) · [ADR-0006](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [クリーンルーム声明](docs/CLEANROOM.md) · [プライバシーポリシー](https://dive.makeup/ja/privacy) · [Apache-2.0](LICENSE)

</details>

---

<p align="center">
  <sub>クリーンルーム <a href="LICENSE">Apache-2.0</a> オープンソース · OpenAI / Skydive とは無関係の独立プロジェクトです。</sub>
</p>
