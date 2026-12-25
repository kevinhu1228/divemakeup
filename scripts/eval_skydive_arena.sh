#!/usr/bin/env bash
set -euo pipefail

export GOTOOLCHAIN=local
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

UPSTREAM_REPO="MiG-NJU/MiniSkydive"
UPSTREAM_COMMIT="ff8065f836a608f6b2405676f773433ead688309"

MODE="serve"
ARENA_DIR=""
RESULTS_DIR=""
TELEMETRY_DIR=""
OUT_JSON=""
OUT_MD=""
BASE_JSON=""
CAND_JSON=""
GIT_SHA=""
CONV_MODE=""
REFLECT_MODE=""
MODEL=""
LANG_TRACK="en"
EDITION="classic"
SEED="live-01"
COOP_COEP=0

usage() {
  cat <<EOF
Usage: $(basename "$0") [options]

Modes (--mode):
  serve       Start read-only 127.0.0.1 Skydive-Arena server with isolated temp config (default)
  aggregate   Aggregate exported Arena JSONs (+ optional telemetry) via tools/dive-eval
  compare     Compare two aggregated report JSONs via tools/dive-eval
  self-check  Run zero-dependency dive-eval self-check

Options:
  --mode <serve|aggregate|compare|self-check>
  --arena-dir <path>         Path to local skydive-arena checkout (must contain index.html)
  --coop-coep                Enable COOP/COEP headers (for WASM/SharedArrayBuffer)
  --results-dir <dir>        Directory of exported Arena JSON files (aggregate mode)
  --telemetry-dir <dir>      Optional directory of per-task telemetry JSON files
  --out-json <path>          Output JSON report path
  --out-md <path>            Output Markdown report path
  --base <base.json>         Baseline report JSON (compare mode)
  --cand <cand.json>         Candidate report JSON (compare mode)
  --git-sha <sha>            Exact Git SHA recorded in report metadata
  --conversation-mode <m>    prefix_cache | single_turn
  --reflect-mode <r>         smart | always | off
  --model <m>                Planner model name
  --lang <en|zh>             Arena language track (default: en)
  --edition <classic|advanced>
  --seed <seed>              Task set seed (default: live-01)

Safety:
  - Never reads or modifies ~/.config/divemakeup/config.json.
  - Never enables full_auto or bypasses SafetyBroker/approval boundaries.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --mode) MODE="${2:-}"; shift 2 ;;
    --arena-dir) ARENA_DIR="${2:-}"; shift 2 ;;
    --coop-coep) COOP_COEP=1; shift ;;
    --results-dir) RESULTS_DIR="${2:-}"; shift 2 ;;
    --telemetry-dir) TELEMETRY_DIR="${2:-}"; shift 2 ;;
    --out-json) OUT_JSON="${2:-}"; shift 2 ;;
    --out-md) OUT_MD="${2:-}"; shift 2 ;;
    --base) BASE_JSON="${2:-}"; shift 2 ;;
    --cand) CAND_JSON="${2:-}"; shift 2 ;;
    --git-sha) GIT_SHA="${2:-}"; shift 2 ;;
    --conversation-mode) CONV_MODE="${2:-}"; shift 2 ;;
    --reflect-mode) REFLECT_MODE="${2:-}"; shift 2 ;;
    --model) MODEL="${2:-}"; shift 2 ;;
    --lang) LANG_TRACK="${2:-}"; shift 2 ;;
    --edition) EDITION="${2:-}"; shift 2 ;;
    --seed) SEED="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "ERROR: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

case "$MODE" in
  self-check)
    exec go run ./tools/dive-eval self-check
    ;;
  aggregate)
    if [[ -z "$RESULTS_DIR" || -z "$OUT_JSON" ]]; then
      echo "ERROR: --results-dir and --out-json are required for --mode aggregate" >&2
      exit 2
    fi
    cmd=(go run ./tools/dive-eval aggregate
      --results-dir "$RESULTS_DIR"
      --out-json "$OUT_JSON"
      --lang "$LANG_TRACK"
      --edition "$EDITION"
      --seed "$SEED")
    [[ -n "$TELEMETRY_DIR" ]] && cmd+=(--telemetry-dir "$TELEMETRY_DIR")
    [[ -n "$OUT_MD" ]] && cmd+=(--out-md "$OUT_MD")
    [[ -n "$GIT_SHA" ]] && cmd+=(--git-sha "$GIT_SHA")
    [[ -n "$CONV_MODE" ]] && cmd+=(--conversation-mode "$CONV_MODE")
    [[ -n "$REFLECT_MODE" ]] && cmd+=(--reflect-mode "$REFLECT_MODE")
    [[ -n "$MODEL" ]] && cmd+=(--model "$MODEL")
    exec "${cmd[@]}"
    ;;
  compare)
    if [[ -z "$BASE_JSON" || -z "$CAND_JSON" ]]; then
      echo "ERROR: --base and --cand are required for --mode compare" >&2
      exit 2
    fi
    cmd=(go run ./tools/dive-eval compare --base "$BASE_JSON" --cand "$CAND_JSON")
    [[ -n "$OUT_JSON" ]] && cmd+=(--out-json "$OUT_JSON")
    [[ -n "$OUT_MD" ]] && cmd+=(--out-md "$OUT_MD")
    exec "${cmd[@]}"
    ;;
  serve)
    if [[ -z "$ARENA_DIR" || ! -d "$ARENA_DIR" || ! -f "${ARENA_DIR}/index.html" ]]; then
      cat >&2 <<EOF
FAIL: --arena-dir is missing or does not contain index.html: '${ARENA_DIR}'

To fetch the pinned upstream Skydive-Arena checkout (outside this repo):
  git clone --filter=blob:none --no-checkout https://github.com/${UPSTREAM_REPO}.git /tmp/miniskydive-arena
  git -C /tmp/miniskydive-arena sparse-checkout init --cone
  git -C /tmp/miniskydive-arena sparse-checkout set skydive-arena
  git -C /tmp/miniskydive-arena checkout ${UPSTREAM_COMMIT}

Then re-run:
  $0 --mode serve --arena-dir /tmp/miniskydive-arena/skydive-arena
EOF
      exit 1
    fi

    EVAL_TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/dive-arena-eval.XXXXXX")"
    trap 'rm -rf -- "$EVAL_TMP_DIR"' EXIT
    ISOLATED_CFG="${EVAL_TMP_DIR}/config.json"
    cat >"$ISOLATED_CFG" <<'JSON'
{
  "schema_version": 1,
  "execution": {
    "startup_mode": "approval",
    "approval_tier": "standard"
  },
  "planner": {
    "conversation_mode": "prefix_cache",
    "reflect_mode": "smart",
    "max_in_prefix_images": 2
  }
}
JSON
    chmod 600 "$ISOLATED_CFG"

    cat <<EOF
=== Dive Makeup Skydive-Arena Offline Sandbox ===
Upstream commit : ${UPSTREAM_REPO}@${UPSTREAM_COMMIT}
Arena directory : ${ARENA_DIR}
Isolated config : ${ISOLATED_CFG} (schema_version=1, execution.startup_mode=approval, execution.approval_tier=standard; user ~/.config/divemakeup/config.json is untouched)

Core evaluable subset (Classic discrete engine):
  - D1 courier  (supported)
  - D2 festival (supported)
  - E2 desk     (supported)
  - A1 cups     (partial - discrete click, polling-rate limited)
  - C2 studio   (partial - discrete canvas mode)

Manual black-box steps:
  1. Open the printed ARENA_URL in your desktop browser (append ?lang=${LANG_TRACK}).
  2. In Arena settings, select Player=Agent, Edition=${EDITION}, Seed=${SEED}.
  3. Launch Dive Makeup with --config "${ISOLATED_CFG}" (keep real SafetyBroker & approval prompts).
  4. Save exported Arena JSON files into a results directory (e.g. ./arena-results).
  5. Aggregate:
     $0 --mode aggregate --results-dir ./arena-results --out-json ./report.json --out-md ./report.md --git-sha "$(git rev-parse --short HEAD 2>/dev/null || echo unknown)" --conversation-mode prefix_cache --reflect-mode smart --model <model>
  6. Compare A/B:
     $0 --mode compare --base ./base-report.json --cand ./report.json --out-md ./compare.md
=================================================
EOF

    serve_cmd=(go run ./tools/dive-eval serve --arena-dir "$ARENA_DIR")
    [[ "$COOP_COEP" -eq 1 ]] && serve_cmd+=(--coop-coep)
    "${serve_cmd[@]}"
    ;;
  *)
    echo "ERROR: unsupported --mode '$MODE'" >&2
    usage >&2
    exit 2
    ;;
esac
