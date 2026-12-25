<div align="center">

<p>
  <a href="./README.md">English</a> ·
  <a href="./README.zh-CN.md">简体中文</a> ·
  <a href="./README.zh-TW.md">繁體中文</a> ·
  <a href="./README.ja.md">日本語</a> ·
  <strong>한국어</strong> ·
  <a href="./README.de.md">Deutsch</a> ·
  <a href="./README.es.md">Español</a> ·
  <a href="./README.fr.md">Français</a>
</p>

<img src="./packaging/assets/logo.svg" width="68" height="68" alt="Dive Makeup 로고" />

<h1>Dive Makeup</h1>

<p>
  <strong>한마디로 시키고, 완료되는 과정을 지켜보세요.</strong><br />
  오픈소스 크로스플랫폼 실시간 시각 데스크톱 튜터 &amp; 제어 가능한 AI Computer Use 동반자 — 100% Pure Go + MyGo 네이티브 GPU(~30 MB RAM, Electron 없음).
</p>

<p>
  <a href="https://dive.makeup/ko"><img src="https://img.shields.io/badge/Website-dive.makeup-1B5CFF?style=flat-square&labelColor=ECEAE4" alt="공식 웹사이트" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat-square&label=Release&labelColor=ECEAE4&color=1B5CFF" alt="최신 릴리스" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat-square&label=CI&labelColor=ECEAE4&color=0F6B3E" alt="CI 상태" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-141821?style=flat-square&labelColor=ECEAE4" alt="Apache-2.0 라이선스" /></a>
</p>

<p>
  <a href="https://www.aat.ee/projects/dive-makeup" target="_blank" rel="noopener" title="aat.ee Top 1 Daily Winner"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.aat.ee/images/badges/top1-dark.svg" /><img src="https://www.aat.ee/images/badges/top1-light.svg" alt="aat.ee Top 1 Daily Winner" height="44" /></picture></a>&nbsp;&nbsp;<a href="https://hicyou.com" target="_blank" rel="dofollow" title="Featured on HiCyou"><picture><source media="(prefers-color-scheme: dark)" srcset="https://hicyou.com/badge/featured-dark.svg" /><img src="https://hicyou.com/badge/featured-light.svg" alt="Featured on HiCyou" height="44" /></picture></a>
</p>

<p>
  <a href="#주요-화면">주요 화면</a> ·
  <a href="#왜-dive-makeup인가요">핵심 강점</a> ·
  <a href="#다운로드">다운로드</a> ·
  <a href="#빠른-시작">빠른 시작</a> ·
  <a href="#보안-및-아키텍처">아키텍처</a> ·
  <a href="https://dive.makeup/ko/skills">스킬 카탈로그</a>
</p>

<br />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/readme/ko/hero-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="./docs/assets/readme/ko/hero-light.png" />
  <img src="./docs/assets/readme/ko/hero-light.png" width="100%" alt="Dive Makeup v0.9.0 Nordic Sculpted Ceramic UI" />
</picture>

</div>

> [!NOTE]
> **공식 배포처 안내**: **[dive.makeup](https://dive.makeup)** 와 **[github.com/web-casa/divemakeup](https://github.com/web-casa/divemakeup)** 만이 유일한 공식 채널입니다. 유사 도메인(`divemakeup.cn`, `divemakeup.com` 등)은 무관하며, 다운로드 시 반드시 `SHA256SUMS.txt`를 확인하세요.

---

## v0.9.0 새로운 기능

- **Nordic Sculpted Ceramic 디자인(라이트/다크)** — 매트 라임스톤 &amp; 옵시디언 세라믹 서피스와 클라인 코발트(`#1B5CFF`) 포인트, 전 토큰 WCAG AA 충족, 클린룸 일러스트 12종 전면 교체.
- **3상태 컴팩트 플로팅 아일랜드** — 차분한 대기 캡슐, 실시간 클라인 블루 음성 파형, 실행 중 발광 보더 + `N단계` 배지 + 즉시 중지 버튼.
- **460px 통합 작업 패널** — 실시간 진행 단계, 최근 작업 원클릭 **다시 실행** 및 **0-LLM 실행 취소**, 하단 안전 모드·음성 토글.
- **3-탭 제어 센터 &amp; 3단계 온보딩** — 7개 탭을 **AI 및 음성**, **안전 및 권한**, **일반**으로 간소화; 온보딩도 `1 권한 → 2 AI 연결 → 3 한 번 해보기`(일상 칩 4종)로 단순화.

전체 변경 이력은 **[`CHANGELOG.md`](./CHANGELOG.md)** 또는 **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)**에서 확인하세요.

---

## 주요 화면

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/task-panel-showcase.png" width="100%" alt="3상태 플로팅 아일랜드와 통합 작업 패널" />
      <br /><sub><strong>플로팅 아일랜드 &amp; 통합 작업 패널</strong><br />대기 · 음성 파형 · 실행 단계 배지 · 원클릭 다시 실행 &amp; 실행 취소</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/macos-real-desktop.png" width="100%" alt="macOS 3-탭 제어 센터" />
      <br /><sub><strong>3-탭 제어 센터 (macOS)</strong><br />활성 AI 카드와 음성 토글 중심, 고급 모델 라우팅은 필요할 때 펼침</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/onboarding-models.png" width="100%" alt="3단계 온보딩과 2+2 AI 설정" />
      <br /><sub><strong>3단계 온보딩 &amp; 2+2 AI 설정</strong><br />멀티모델 플랫폼, CLI 브리지, 5-백엔드 로컬 엔진, API 키</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/macos-dark-desktop.png" width="100%" alt="macOS 다크 모드 실기 스크린샷" />
      <br /><sub><strong>옵시디언 세라믹 다크 모드 (macOS)</strong><br />매트 옵시디언 서피스 + 클라인 코발트, 전 토큰 WCAG AA 충족</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>더 보기 (13개 데스크톱 스킬, 5-백엔드 로컬 엔진, 격리 보안 승인 창, 네이티브 리플레이)</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/skills-practice.png" width="100%" alt="13개 공식 데스크톱 스킬" />
      <br /><sub><strong>13개 공식 데스크톱 스킬</strong> — Ed25519 서명 읽기 전용 시각 가이드</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/control-center-local-engine.png" width="100%" alt="5-백엔드 로컬 엔진" />
      <br /><sub><strong>5-백엔드 로컬 엔진</strong> — 내장 <code>llama-server</code>, Ollama, LM Studio, Lemonade, oMLX</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/isolated-approval.png" width="100%" alt="격리 보안 승인 창" />
      <br /><sub><strong>격리 보안 승인 창</strong> — 별도 OS 프로세스 + 350ms 물리 클릭 확인</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/replay-timeline.png" width="100%" alt="네이티브 GPU 리플레이 타임라인" />
      <br /><sub><strong>네이티브 GPU 리플레이</strong> — 민감정보 마스킹 단계별 감사 재생</sub>
    </td>
  </tr>
</table>

</details>

---

## 왜 Dive Makeup인가요

| 항목 | Dive Makeup `v0.9.0` | 폐쇄형 데스크톱 도우미 |
| :--- | :--- | :--- |
| **운영체제** | **macOS 14+**, **Windows 10/11**, **Linux(Wayland &amp; X11)** (`arm64` / `amd64`) | 단일 OS / 최신 버전 한정 |
| **성능** | **100% Pure Go + MyGo GPU** (~30 MB RAM, `CGO_ENABLED=0`) | 무거운 브라우저 런타임 |
| **모델 자유도** | **BYOK + 5-백엔드 무료 로컬 엔진 + CLI 브리지** (Qwen, Gemini, OpenAI, MOSS, Ollama 등) | 단일 클라우드 종속 |
| **안전 제어** | **4단계 안전 모드**, 격리 승인 프로세스, `<15ms` 즉시 제어권 회수, **0-LLM 실행 취소** | 불투명한 권한 |
| **생태계** | **13개 서명 시각 스킬** ([`dive.makeup/ko/skills`](https://dive.makeup/ko/skills)) + **MCP 2.0** | 폐쇄형 플러그인 |
| **라이선스** | **클린룸 `Apache-2.0`** | 독점 상용 |

---

## `Skydive-Arena` 실기 블랙박스 벤치마크

격리된 실제 **Windows 11 LTSC 2024(`26100.1742`)** 데스크톱에서 순수 스크린샷, 네이티브 `SendInput`, `SafetyBroker`만으로 측정했습니다(**DOM/CDP 주입 0건**, 업스트림 `MiG-NJU/MiniSkydive` @ `ff8065f`):

<p align="center">
  <img src="./docs/assets/readme/en/benchmark.svg" width="100%" alt="Dive Makeup v0.9.3 Skydive-Arena Windows 11 Core 5 벤치마크" />
</p>

| 실행 / 참조 기준선 | 채널 · 모드 | Core 5 평균 | `20.0` 대비 | KV-Cache 적중률 |
| :--- | :--- | :---: | :---: | :---: |
| **`GLM-5.4`** (`Sys12`) | OpenCode Go · `prefix_cache` (`64프레임`) | **`443.0`** | **`22.15×`** | `53.7%` |
| **`DeepSeek-V4.1-Flash` R2** (`Sys12`) | OpenCode Go · `prefix_cache` (`64프레임`) | **`416.6`** | **`20.83×`** | `61.1%` |
| **`MiniMax-M4`** (`Sys12`) | OpenCode Go · `prefix_cache` (`64프레임`) | **`319.2`** | **`15.96×`** | **`67.8%`** |
| `Baseline CUA` (*논문 Core 5 참조*) | `arXiv:2612.35593` 멀티모달 기준 | `618.8` | — | — |
| `v0.9.3 초기 기준선` | `deepseek-flash` · `single_turn + off` | `20.0` | `1.00×` | — |

<sub>단일 스트림 이산 시각(`0.1–0.5 Hz`) 환경에서 Core 5 기준 논문 참조 `Open-Skydive`(`292.0`) 및 `Freefall`(`335.2`)을 상회했습니다. 전체 결과·스크린샷·재현 명령: **[`docs/SKYDIVE_ARENA_BENCHMARK.md`](./docs/SKYDIVE_ARENA_BENCHMARK.md)**.</sub>

---

## 작동 방식

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="4단계 안전 시각 안내 및 제어 루프" />
</p>

---

## 다운로드

**[GitHub Releases](https://github.com/web-casa/divemakeup/releases/latest)** 또는 **[dive.makeup/ko](https://dive.makeup/ko)** 에서 설치 파일을 받으세요.

| 플랫폼 | 아키텍처 | 패키지 | 비고 |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | Apple Developer ID 서명 및 공증 |
| **Windows 10/11** | `amd64`, `arm64` | `-portable.zip`, `.msix` | DXGI, HDR 톤매핑, UIA 지원 ([서명 정책](docs/CODE_SIGNING_POLICY.md)) |
| **Linux** | `amd64`, `arm64` | `.deb`, `.rpm`, `.pkg.tar.zst`, `.tar.gz`, AUR `divemakeup-bin` | Wayland Portal/PipeWire &amp; X11 (`purego`, `CGO_ENABLED=0`) |

---

## 빠른 시작

**Go 1.27.5** (`GOTOOLCHAIN=local`)가 필요하며 항상 `dive-launcher`로 실행합니다:

```bash
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang ko

# MCP 2.0 설정 출력 (antigravity | claude | cursor | codex | opencode | all)
./bin/dive-launcher --print-mcp-config --mcp-host claude
```

<details>
<summary><strong>개발자 검증 게이트, 진단 및 로컬 패키징</strong></summary>

```bash
./bin/dive-launcher --doctor --json
./bin/dive-launcher --eval
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
```

</details>

---

## 보안 및 아키텍처

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Dive Makeup 멀티 프로세스 격리 아키텍처" />
</p>

<details>
<summary><strong>설계 문서 (ADR) 및 규정 준수</strong></summary>

- [Skydive-Arena 벤치마크](docs/SKYDIVE_ARENA_BENCHMARK.md) · [디자인 시스템 (`v0.9.0`)](docs/DESIGN.md) · [변경 이력](CHANGELOG.md) · [로드맵](docs/ROADMAP.md) · [QA &amp; E2E](qa/README.md)
- [ADR-0001](docs/adr/0001-architecture-baseline.md) · [ADR-0002](docs/adr/0002-m1-readonly-boundaries.md) · [ADR-0003](docs/adr/0003-m15-controlled-execution.md) · [ADR-0004](docs/adr/0004-unified-launcher-roleui-ipc.md) · [ADR-0005](docs/adr/0005-m15-optional-accessibility-boundaries.md) · [ADR-0006](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [클린룸 증명](docs/CLEANROOM.md) · [개인정보처리방침](https://dive.makeup/ko/privacy) · [Apache-2.0](LICENSE)

</details>

---

<p align="center">
  <sub>클린룸 <a href="LICENSE">Apache-2.0</a> 오픈소스 · OpenAI 및 Skydive와 무관한 독립 프로젝트입니다.</sub>
</p>
