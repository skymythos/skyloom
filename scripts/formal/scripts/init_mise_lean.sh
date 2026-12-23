#!/usr/bin/env bash
# 通过 mise 隔离初始化并定位固定版本的 Lean 4（不修改全局 shell 配置）。
set -euo pipefail

LEAN_VERSION="4.36.0"
LEAN_MISE_SPEC="lean@${LEAN_VERSION}"

CHECK_ONLY=0
for arg in "$@"; do
  case "$arg" in
    --check) CHECK_ONLY=1 ;;
    -h|--help)
      echo "Usage: $0 [--check]"
      exit 0
      ;;
    *)
      echo "init_mise_lean: unknown option: $arg" >&2
      exit 2
      ;;
  esac
done

REPO_ROOT="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"

find_mise() {
  if command -v mise >/dev/null 2>&1; then
    command -v mise
    return 0
  fi
  for candidate in /opt/homebrew/bin/mise /usr/local/bin/mise "$HOME/.local/bin/mise"; do
    if [[ -x "$candidate" ]]; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done
  return 1
}

MISE_BIN="$(find_mise || true)"
RESOLVED_LEAN=""
RESOLVED_LAKE=""

if [[ -n "${LEAN_BIN:-}" && -x "${LEAN_BIN}" ]]; then
  RESOLVED_LEAN="${LEAN_BIN}"
  candidate_lake="$(dirname "$RESOLVED_LEAN")/lake"
  [[ -x "$candidate_lake" ]] && RESOLVED_LAKE="$candidate_lake"
else
  if [[ -z "$MISE_BIN" ]]; then
    echo "init_mise_lean: blocked — mise not found and LEAN_BIN is not set. Install mise ('brew install mise') or set LEAN_BIN." >&2
    exit 1
  fi
  LEAN_DIR="$(MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" where "$LEAN_MISE_SPEC" 2>/dev/null || true)"
  if [[ -z "$LEAN_DIR" || ! -x "$LEAN_DIR/bin/lean" ]]; then
    if [[ "$CHECK_ONLY" -eq 1 ]]; then
      echo "init_mise_lean: blocked — ${LEAN_MISE_SPEC} not installed in mise. Run 'make formal-lean-tools'." >&2
      exit 1
    fi
    MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" install "$LEAN_MISE_SPEC" >&2
    LEAN_DIR="$(MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" where "$LEAN_MISE_SPEC")"
  fi
  RESOLVED_LEAN="${LEAN_DIR}/bin/lean"
  [[ -x "${LEAN_DIR}/bin/lake" ]] && RESOLVED_LAKE="${LEAN_DIR}/bin/lake"
fi

if [[ ! -x "$RESOLVED_LEAN" ]]; then
  echo "init_mise_lean: blocked — lean binary missing at $RESOLVED_LEAN" >&2
  exit 1
fi

printf 'MISE_BIN=%s\n' "${MISE_BIN}"
printf 'LEAN_BIN=%s\n' "${RESOLVED_LEAN}"
printf 'LAKE_BIN=%s\n' "${RESOLVED_LAKE}"
