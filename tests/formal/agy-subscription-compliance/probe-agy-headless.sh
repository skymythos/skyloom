#!/usr/bin/env bash
# Phase 0 (Gate 0) headless Linux container probe for official Antigravity (agy) CLI.
# Verifies whether `agy` works in a clean headless environment without D-Bus/keyring
# or inherited Gemini/Google API keys before enabling Phase 2 (`agy acp`) managed chat.
set -euo pipefail

AGY_BIN="${AGY_BIN:-agy}"
PROBE_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/fusion-agy-probe.XXXXXX")"
trap 'rm -rf "$PROBE_ROOT"' EXIT

chmod 700 "$PROBE_ROOT"
mkdir -p "$PROBE_ROOT/home" "$PROBE_ROOT/config" "$PROBE_ROOT/state" "$PROBE_ROOT/cache"
chmod 700 "$PROBE_ROOT/home" "$PROBE_ROOT/config" "$PROBE_ROOT/state" "$PROBE_ROOT/cache"

echo "[1/5] Checking binary: $AGY_BIN"
if ! command -v "$AGY_BIN" >/dev/null 2>&1; then
  echo "BLOCKED: '$AGY_BIN' not found in PATH. Install official Antigravity CLI inside the target Linux sandbox image first." >&2
  exit 2
fi

run_isolated() {
  env -i \
    PATH="${PATH:-/usr/local/bin:/usr/bin:/bin}" \
    HOME="$PROBE_ROOT/home" \
    XDG_CONFIG_HOME="$PROBE_ROOT/config" \
    XDG_STATE_HOME="$PROBE_ROOT/state" \
    XDG_CACHE_HOME="$PROBE_ROOT/cache" \
    TERM="${TERM:-xterm-256color}" \
    NO_COLOR=1 \
    "$@"
}

echo "[2/5] Checking version under stripped environment (no GEMINI_API_KEY / GOOGLE_API_KEY / DBUS)"
run_isolated "$AGY_BIN" --version

echo "[3/5] Checking auth status without keyring/D-Bus"
if run_isolated "$AGY_BIN" auth status --help >/dev/null 2>&1; then
  run_isolated "$AGY_BIN" auth status || true
else
  echo "INFO: 'agy auth status' subcommand unavailable; inspect 'agy --help' output below."
  run_isolated "$AGY_BIN" --help | head -n 40
fi

echo "[4/5] Checking ACP subcommand availability (Phase 2 prerequisite)"
if run_isolated "$AGY_BIN" acp --help >/dev/null 2>&1; then
  echo "PASS: 'agy acp --help' succeeded."
else
  echo "FAIL: 'agy acp' is not supported by this CLI build. Keep Phase 1 terminal-only mode." >&2
  exit 3
fi

echo "[5/5] Verifying probe directory permissions (expect 700)"
ls -ld "$PROBE_ROOT/config"
echo "Gate 0 static binary & headless env probe completed. Perform interactive OAuth login + ACP initialize handshake manually inside the sandbox before enabling Phase 2."
