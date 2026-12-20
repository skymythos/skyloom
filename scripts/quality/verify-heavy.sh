#!/usr/bin/env bash
# 显式本地重型验证入口（make verify-heavy）：
# 供高危改动（认证/安全、计费、DB 迁移、发布配置）或合入前按需运行，不绑死在 git push hook 上。
# 用法：scripts/quality/verify-heavy.sh [all|gate-tests|reachability|go-verify|web-verify] [基点]
set -euo pipefail

project_root=$(git rev-parse --show-toplevel)
cd "$project_root"

target="${1:-all}"
base="${2:-$(git merge-base HEAD origin/main)}"

run_gate_tests() {
  python3 scripts/quality/check_cache.py --if-changed "$base" gate-tests gates -- make check-quality-gates
}

run_reachability() {
  python3 scripts/quality/check_cache.py --if-changed "$base" reachability reachability -- python3 scripts/quality/reachability.py check --go-targets linux/amd64
}

run_go_verify() {
  python3 scripts/quality/check_cache.py go-lint go -- scripts/quality/go-check.sh lint "$base"
  python3 scripts/quality/check_cache.py go-test go -- scripts/quality/go-check.sh test "$base"
  python3 scripts/quality/check_cache.py go-build go -- scripts/quality/go-check.sh build "$base"
}

run_web_verify() {
  scripts/quality/web-check.sh check "$base"
  scripts/quality/web-check.sh test "$base"
  scripts/quality/web-check.sh build "$base"
}

case "$target" in
  gate-tests)
    run_gate_tests
    ;;
  reachability)
    run_reachability
    ;;
  go-verify)
    run_go_verify
    ;;
  web-verify)
    run_web_verify
    ;;
  all)
    make check-quality-python
    pids=()
    names=()
    logs=()
    tmpdir=$(mktemp -d)
    trap 'rm -rf "$tmpdir"' EXIT

    for name in gate-tests reachability go-verify web-verify; do
      log="$tmpdir/$name.log"
      names+=("$name")
      logs+=("$log")
      case "$name" in
        gate-tests) run_gate_tests >"$log" 2>&1 & ;;
        reachability) run_reachability >"$log" 2>&1 & ;;
        go-verify) run_go_verify >"$log" 2>&1 & ;;
        web-verify) run_web_verify >"$log" 2>&1 & ;;
      esac
      pids+=("$!")
    done

    status=0
    for i in "${!pids[@]}"; do
      if wait "${pids[$i]}"; then
        echo "verify-heavy ${names[$i]}: PASS"
      else
        code=$?
        echo "verify-heavy ${names[$i]}: FAIL (exit=$code)" >&2
        cat "${logs[$i]}" >&2
        status="$code"
      fi
    done
    exit "$status"
    ;;
  *)
    echo "未知目标：$target（可选：all|gate-tests|reachability|go-verify|web-verify）" >&2
    exit 2
    ;;
esac
