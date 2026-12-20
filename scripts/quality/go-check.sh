#!/usr/bin/env bash
# lint 检查改动的包；测试和构建覆盖受影响模块，每个模块运行一次。
# 用法：go-check.sh lint|test|build <基点> [文件...]
#   lint：golangci-lint，只报告相对基点的新问题。
#   test/build：受影响模块完整 go test -race ./... 或 go build ./...。
# 不给文件时，检查相对基点的全部改动，包括还没提交和还没跟踪的文件。
set -euo pipefail

project_root=$(git rev-parse --show-toplevel)
cd "$project_root"
# 清除 hook 的目录覆盖，让子模块中的 Git 命令从当前位置查找当前 worktree。
unset GIT_DIR GIT_WORK_TREE
case "${GIT_INDEX_FILE:-}" in "" | /*) ;; *) export GIT_INDEX_FILE="$project_root/$GIT_INDEX_FILE" ;; esac
action="$1"
base="$2"
shift 2
case "$action" in lint | test | build) ;; *) echo "未知的检查：$action" >&2; exit 2 ;; esac
git rev-parse --verify "$base^{commit}" >/dev/null

files=("$@")
if [ "${#files[@]}" -eq 0 ]; then
  while IFS= read -r path; do files+=("$path"); done < <(
    { git diff --name-only "$base"; git ls-files --others --exclude-standard; } | sort -u
  )
fi

# 输出“模块 包”，每行一个。忽略已经删除的文件、生成文件和不在任何模块中的文件。
packages() {
  # macOS 自带 bash 3.2 在 set -u 下把空数组展开当作未定义变量，这里用 + 形式兼容。
  for path in ${files[@]+"${files[@]}"}; do
    case "$path" in AGENTS.md | */AGENTS.md) continue ;; esac
    if [ "$action" = lint ]; then
      case "$path" in *.go) ;; *) continue ;; esac
      [ -f "$path" ] || continue
      case "$path" in *.pb.go | third_party/*) continue ;; esac
    fi
    dir=$(dirname "$path")
    module=$dir
    while [ "$module" != . ] && [ ! -f "$module/go.mod" ]; do module=$(dirname "$module"); done
    [ "$module" != . ] || continue
    if [ "$action" != lint ]; then echo "$module ./..."
    elif [ "$dir" = "$module" ]; then echo "$module ."
    else echo "$module ./${dir#"$module"/}"; fi
  done | sort -u
}

# lefthook 的非交互 PATH 通常不含 GOPATH/bin，所以依次查找固定位置。
resolve_golangci_lint() {
  local gobin="" gopath="" candidate
  if command -v go >/dev/null 2>&1; then
    gobin=$(go env GOBIN 2>/dev/null || true)
    gopath=$(go env GOPATH 2>/dev/null || true)
    gopath=${gopath%%:*}
  fi
  for candidate in \
    "${GOLANGCI_LINT:-}" \
    "${gobin:+$gobin/golangci-lint}" \
    "${gopath:+$gopath/bin/golangci-lint}" \
    "$(command -v golangci-lint || true)"; do
    if [ -n "$candidate" ] && [ -x "$candidate" ]; then
      echo "$candidate"
      return 0
    fi
  done
  echo "未找到 golangci-lint。请运行 make quality-tools 安装。" >&2
  return 1
}

# 共享合同、依赖与 workspace 变动影响消费者，不能只测声明所在的包。
shared=0
shared_full=0
shared_files=()
if [ "$action" != lint ]; then
  for path in ${files[@]+"${files[@]}"}; do
    case "$path" in AGENTS.md | */AGENTS.md) continue ;; esac
    case "$path" in
      go.work* | third_party/acp-go-sdk/* | */go.mod | */go.sum)
        shared=1
        shared_full=1
        ;;
      contracts/* | libraries/*)
        shared=1
        shared_files+=("$path")
        ;;
    esac
  done
fi

shared_imports=()
if [ "$action" = test ] && [ "$shared" = 1 ] && [ "$shared_full" = 0 ] && [ "${FUSION_FULL_TEST:-0}" != "1" ]; then
  for path in ${shared_files[@]+"${shared_files[@]}"}; do
    case "$path" in
      *.go) ;;
      *) shared_full=1; break ;;
    esac
    [ -f "$path" ] || { shared_full=1; break; }
    dir=$(dirname "$path")
    mod=$dir
    while [ "$mod" != . ] && [ ! -f "$mod/go.mod" ]; do mod=$(dirname "$mod"); done
    if [ "$mod" = . ]; then
      shared_full=1
      break
    fi
    if [ "$dir" = "$mod" ]; then rel="."; else rel="./${dir#"$mod"/}"; fi
    imp=$(cd "$mod" && go list -f '{{.ImportPath}}' "$rel" 2>/dev/null || true)
    if [ -z "$imp" ] || [[ "$imp" == *" "* ]] || [[ "$imp" == /* ]] || [[ "$imp" == *$'\n'* ]]; then
      shared_full=1
      break
    fi
    shared_imports+=("$imp")
  done
fi

if [ "$shared" = 1 ]; then
  pairs=$(go list -m -f '{{.Dir}}' | while IFS= read -r module; do
    echo "${module#"$project_root"/} ./..."
  done)
else
  pairs=$(packages)
fi
[ -n "$pairs" ] || exit 0
if [ "$action" = lint ]; then
  linter=$(resolve_golangci_lint) || exit 1
fi

if [ "$action" = test ] || [ "$action" = build ]; then
  workers=$(python3 "$project_root/scripts/quality/workers.py")
  pkg_workers=$(python3 "$project_root/scripts/quality/workers.py" go-pkg)
  shard_workers=$(python3 "$project_root/scripts/quality/workers.py" go-shard)
  module_workers=$(python3 "$project_root/scripts/quality/workers.py" go-module)
elif [ "$action" = lint ]; then
  module_workers=$(python3 "$project_root/scripts/quality/workers.py" go-module)
fi

run_one_module() {
  local module="$1"
  local effective_pkg_p="$2"
  local targets=()
  # shellcheck disable=SC2207 # 包路径不含空格。
  targets=($(echo "$pairs" | awk -v m="$module" '$1 == m { print $2 }'))
  case "$action" in
    lint) (cd "$module" && GOWORK=off "$linter" run --allow-parallel-runners --new-from-rev="$base" "${targets[@]}") ;;
    test|build) (
      # 测试可能创建独立 Git 仓库，不能继承 hook 的当前仓库环境。
      while IFS= read -r git_variable; do unset "$git_variable"; done < <(git rev-parse --local-env-vars)
      cd "$module"
      if [ "$action" = test ]; then
        local mod_args=() path
        for path in ${files[@]+"${files[@]}"}; do
          case "$path" in AGENTS.md | */AGENTS.md) continue ;; esac
          case "$path" in
            "$module"/*) mod_args+=("--changed-file" "${path#"$module"/}") ;;
          esac
        done
        if [ "$shared" = 1 ]; then
          if [ "$shared_full" = 1 ] || [ "${FUSION_FULL_TEST:-0}" = "1" ] || [ "${#shared_imports[@]}" -eq 0 ]; then
            mod_args+=("--shared")
          else
            for imp in "${shared_imports[@]}"; do
              mod_args+=("--shared-import" "$imp")
            done
          fi
        fi
        python3 "$project_root/scripts/quality/run_go_module_test.py" \
          --module-dir "." \
          --pkg-p "$effective_pkg_p" \
          --parallel "$workers" \
          --shards "$shard_workers" \
          --timeout "20m" \
          ${mod_args[@]+"${mod_args[@]}"} \
          "${targets[@]}"
      else
        go build -trimpath -p "$effective_pkg_p" -o /dev/null "${targets[@]}"
      fi
    ) ;;
    *) echo "未知的检查：$action" >&2; exit 2 ;;
  esac
}

modules=($(echo "$pairs" | cut -d' ' -f1 | sort -u))
failed=0
if [ "${#modules[@]}" -le 1 ] || [ "$module_workers" -le 1 ]; then
  if [ "$action" = build ]; then
    eff_p="$workers"
  else
    eff_p="${pkg_workers:-2}"
  fi
  for module in "${modules[@]}"; do
    run_one_module "$module" "$eff_p" || failed=1
  done
  exit "$failed"
fi

# 多模块有限并行：各自缓冲输出并按模块顺序打印，测试包间并发收敛到 2 避免编译争抢。
tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/fusion-go-check-XXXXXX")
trap 'rm -rf "$tmp_dir"' EXIT

if [ "$action" = test ]; then
  eff_p=2
elif [ "$action" = build ]; then
  eff_p="$workers"
else
  eff_p=2
fi

pids=()
logs=()
active=0
for idx in "${!modules[@]}"; do
  module="${modules[$idx]}"
  log_file="$tmp_dir/mod-$idx.log"
  logs+=("$log_file")
  run_one_module "$module" "$eff_p" >"$log_file" 2>&1 &
  pids+=("$!")
  active=$((active + 1))
  if [ "$active" -ge "$module_workers" ]; then
    wait "${pids[0]}" || failed=1
    pids=("${pids[@]:1}")
    active=$((active - 1))
  fi
done
for pid in ${pids[@]+"${pids[@]}"}; do
  wait "$pid" || failed=1
done
for log_file in "${logs[@]}"; do
  if [ -s "$log_file" ]; then
    cat "$log_file"
  fi
done
exit "$failed"
