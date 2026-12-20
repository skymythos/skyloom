#!/usr/bin/env bash
# 结束本轮后集中检查；旧配置的 post-edit 保留为空操作。
set -euo pipefail
case "${1:-}" in
  post-edit) exit 0 ;;
  stop) ;;
  *) echo "用法：claude-hook.sh stop" >&2; exit 2 ;;
esac

payload=$(cat)
# hook 可能从主 checkout 启动，必须使用会话传入的 worktree。
session_cwd=$(jq -r '.cwd // empty' <<<"$payload")
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
cd "${session_cwd:-$PWD}"
cd "$(git rev-parse --show-toplevel)"
exec python3 scripts/quality/claude-stop-check.py <<<"$payload"
