#!/usr/bin/env bash
# 只在 Console 或共享门禁输入变化时运行前端检查、完整测试和构建。
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
action=$1
base=$2
changed=$({ git diff --name-only "$base"; git ls-files --others --exclude-standard; } | grep -vE '(^|/)AGENTS\.md$' | sort -u || true)
if ! grep -qE '^(components/console/web/|package\.json$|pnpm-lock\.yaml$|pnpm-workspace\.yaml$|\.npmrc$|\.nvmrc$|\.node-version$|lefthook\.yml$|scripts/quality/(web-check\.sh|run_web_test\.py|check_cache\.py|workers\.py|worktree_slots\.py)$)' <<<"$changed"; then
  exit 0
fi
case "$action" in
  check) exec python3 scripts/quality/check_cache.py web-check web -- pnpm --dir components/console/web check ;;
  test) exec python3 scripts/quality/check_cache.py web-test web -- python3 scripts/quality/run_web_test.py "$base" ;;
  build)
    if python3 - <<'PY'
import json, sys
from pathlib import Path
sys.path.insert(0, "scripts/quality")
import check_cache
pkg = json.loads(Path("components/console/web/package.json").read_text())
has_bundle = isinstance(pkg.get("scripts"), dict) and "build:bundle" in pkg["scripts"]
raise SystemExit(0 if (has_bundle and check_cache.is_cached_pass("web-check", "web", ["pnpm", "--dir", "components/console/web", "check"])) else 1)
PY
    then
      exec python3 scripts/quality/check_cache.py web-build web -- pnpm --dir components/console/web run build:bundle
    else
      exec python3 scripts/quality/check_cache.py web-build web -- pnpm --dir components/console/web build
    fi
    ;;
  *) echo "未知的检查：$action" >&2; exit 2 ;;
esac
