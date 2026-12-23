#!/usr/bin/env bash
# 通过 mise 隔离初始化并定位锁定 SHA-256 的 tla2tools.jar@1.7.4 与 Java (>=17)。
# 不修改全局 shell 配置，不将 jar 写入仓库工作树。
set -euo pipefail

TLA_VERSION="1.7.4"
TLA_SHA256="936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88"
TLA_URL="https://github.com/tlaplus/tlaplus/releases/download/v${TLA_VERSION}/tla2tools.jar"
TLA_SPEC="http:tla2tools[url=${TLA_URL},checksum=sha256:${TLA_SHA256}]@${TLA_VERSION}"
JAVA_MISE_SPEC="java@temurin-25"

CHECK_ONLY=0
INSTALL_JAVA=0
for arg in "$@"; do
  case "$arg" in
    --check) CHECK_ONLY=1 ;;
    --install-java) INSTALL_JAVA=1 ;;
    -h|--help)
      echo "Usage: $0 [--check] [--install-java]"
      exit 0
      ;;
    *)
      echo "init_mise_tla: unknown option: $arg" >&2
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

java_major_version() {
  local bin="$1"
  local line
  line="$("$bin" -version 2>&1 | head -n 1 || true)"
  if [[ "$line" =~ \"([0-9]+) ]]; then
    printf '%s\n' "${BASH_REMATCH[1]}"
    return 0
  fi
  return 1
}

resolve_java() {
  if [[ -n "${JAVA:-}" && -x "${JAVA}" ]]; then
    printf '%s\n' "${JAVA}"
    return 0
  fi
  if command -v java >/dev/null 2>&1; then
    local sys_java major
    sys_java="$(command -v java)"
    major="$(java_major_version "$sys_java" || echo 0)"
    if [[ "$major" -ge 17 ]]; then
      printf '%s\n' "$sys_java"
      return 0
    fi
  fi
  if [[ -n "${MISE_BIN:-}" ]]; then
    local java_dir
    java_dir="$(MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" where "$JAVA_MISE_SPEC" 2>/dev/null || true)"
    if [[ -n "$java_dir" && -x "$java_dir/bin/java" ]]; then
      printf '%s\n' "$java_dir/bin/java"
      return 0
    fi
    if [[ "$CHECK_ONLY" -eq 0 ]]; then
      MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" install "$JAVA_MISE_SPEC" >&2
      java_dir="$(MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" where "$JAVA_MISE_SPEC")"
      if [[ -x "$java_dir/bin/java" ]]; then
        printf '%s\n' "$java_dir/bin/java"
        return 0
      fi
    fi
  fi
  return 1
}

MISE_BIN="$(find_mise || true)"
RESOLVED_JAR=""
if [[ -n "${TLA2TOOLS:-}" && -f "${TLA2TOOLS}" ]]; then
  RESOLVED_JAR="${TLA2TOOLS}"
else
  if [[ -z "$MISE_BIN" ]]; then
    echo "init_mise_tla: blocked — mise not found and TLA2TOOLS is not set. Install mise (e.g. 'brew install mise') or set TLA2TOOLS." >&2
    exit 1
  fi
  TLA_DIR="$(MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" where "$TLA_SPEC" 2>/dev/null || true)"
  if [[ -z "$TLA_DIR" || ! -f "$TLA_DIR/tla2tools.jar" ]]; then
    if [[ "$CHECK_ONLY" -eq 1 ]]; then
      echo "init_mise_tla: blocked — tla2tools@${TLA_VERSION} not installed in mise. Run 'make formal-tools'." >&2
      exit 1
    fi
    MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" install "$TLA_SPEC" >&2
    TLA_DIR="$(MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" where "$TLA_SPEC")"
  fi
  RESOLVED_JAR="${TLA_DIR}/tla2tools.jar"
fi

if [[ "$INSTALL_JAVA" -eq 1 && "$CHECK_ONLY" -eq 0 && -n "$MISE_BIN" ]]; then
  MISE_CEILING_PATHS="$REPO_ROOT" "$MISE_BIN" install "$JAVA_MISE_SPEC" >&2
fi

RESOLVED_JAVA="$(resolve_java || true)"
if [[ -z "$RESOLVED_JAVA" || ! -x "$RESOLVED_JAVA" ]]; then
  echo "init_mise_tla: blocked — Java >= 17 not found. Install OpenJDK >= 17, set JAVA, or run 'make formal-tools'." >&2
  exit 1
fi

if [[ ! -f "$RESOLVED_JAR" ]]; then
  echo "init_mise_tla: blocked — tla2tools.jar missing at $RESOLVED_JAR" >&2
  exit 1
fi

printf 'MISE_BIN=%s\n' "${MISE_BIN}"
printf 'JAVA=%s\n' "${RESOLVED_JAVA}"
printf 'TLA2TOOLS=%s\n' "${RESOLVED_JAR}"
