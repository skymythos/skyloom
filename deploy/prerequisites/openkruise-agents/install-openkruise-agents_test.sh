#!/usr/bin/env sh
# 回归测试 install-openkruise-agents.sh：密钥不得经 --set 命令行明文暴露，且临时 values 文件权限为 0600 并在退出后清理。
set -eu

root=$(cd "$(dirname "$0")" && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
mkdir -p "$fixture/bin" "$fixture/tmp"

cat > "$fixture/bin/kubectl" <<'MOCK'
#!/usr/bin/env sh
case "$*" in
  *"config get-contexts"*) printf 'orbstack\n'; exit 0 ;;
  *"get secret e2b-key-store"*)
    if [ -n "${MOCK_E2B_KEY_STORE_JSON:-}" ]; then
      printf '%s\n' "$MOCK_E2B_KEY_STORE_JSON"
      exit 0
    fi
    exit 1
    ;;
  *"get secret agents-sandbox-manager-runtime-config"*)
    if [ -n "${MOCK_RUNTIME_CONFIG_JSON:-}" ]; then
      printf '%s\n' "$MOCK_RUNTIME_CONFIG_JSON"
      exit 0
    fi
    exit 1
    ;;
  *) exit 0 ;;
esac
MOCK

cat > "$fixture/bin/helm" <<'MOCK'
#!/usr/bin/env sh
if [ "${1:-}" = "--kube-context" ]; then
  printf 'ARGS:%s\n' "$*" >> "$FAKE_HELM_LOG"
  prev=""
  for arg in "$@"; do
    if [ "$prev" = "-f" ]; then
      mode=$(stat -c '%a' "$arg" 2>/dev/null || stat -f '%Lp' "$arg")
      printf 'VALUES_FILE:%s\n' "$arg" >> "$FAKE_HELM_LOG"
      printf 'VALUES_MODE:%s\n' "$mode" >> "$FAKE_HELM_LOG"
      cat "$arg" >> "$FAKE_HELM_LOG"
    fi
    prev="$arg"
  done
fi
exit 0
MOCK

cat > "$fixture/bin/openssl" <<'MOCK'
#!/usr/bin/env sh
printf 'deadbeef\n'
MOCK

chmod +x "$fixture/bin/kubectl" "$fixture/bin/helm" "$fixture/bin/openssl"

export FAKE_HELM_LOG="$fixture/helm.log"
export TMPDIR="$fixture/tmp"
export E2B_ADMIN_API_KEY="super-secret-e2b-key"
export PATH="$fixture/bin:$PATH"

"$root/install-openkruise-agents.sh" --kube-context orbstack --e2b-domain e2b.example.test

if grep -q "super-secret-e2b-key" "$fixture/helm.log" && grep -q -- "ARGS:.*super-secret-e2b-key" "$fixture/helm.log"; then
  echo "adminApiKey leaked in helm CLI arguments" >&2
  exit 1
fi
if ! grep -q "VALUES_MODE:600" "$fixture/helm.log"; then
  echo "expected 0600 temporary values file mode" >&2
  cat "$fixture/helm.log" >&2
  exit 1
fi
if ! grep -q "adminApiKey: 'super-secret-e2b-key'" "$fixture/helm.log"; then
  echo "expected adminApiKey inside temporary values file" >&2
  cat "$fixture/helm.log" >&2
  exit 1
fi
if ! grep -q "domain: 'e2b.example.test'" "$fixture/helm.log"; then
  echo "expected domain inside temporary values file" >&2
  exit 1
fi
if ! grep -q 'cpu: "1"' "$fixture/helm.log"; then
  echo "expected integer cpu=1 for orbstack single-node Envoy concurrency" >&2
  cat "$fixture/helm.log" >&2
  exit 1
fi
if [ -n "$(ls -A "$fixture/tmp")" ]; then
  echo "temporary values file was not cleaned up on exit" >&2
  ls -la "$fixture/tmp" >&2
  exit 1
fi

store_payload=$(python3 - <<'PY'
import base64, json
entry = json.dumps({
    "id": "550e8400-e29b-41d4-a716-446655440000",
    "name": "admin",
    "key": "reused-store-admin-key",
    "team": {"id": "550e8400-e29b-41d4-a716-446655449999", "name": "admin"},
})
print(json.dumps({"data": {"550e8400-e29b-41d4-a716-446655440000": base64.b64encode(entry.encode()).decode()}}))
PY
)
: > "$fixture/helm.log"
env -u E2B_ADMIN_API_KEY MOCK_E2B_KEY_STORE_JSON="$store_payload" \
  "$root/install-openkruise-agents.sh" --kube-context orbstack --e2b-domain e2b.example.test
if ! grep -q "adminApiKey: 'reused-store-admin-key'" "$fixture/helm.log"; then
  echo "expected reused adminApiKey from e2b-key-store JSON" >&2
  cat "$fixture/helm.log" >&2
  exit 1
fi
if grep -q -- "ARGS:.*reused-store-admin-key" "$fixture/helm.log"; then
  echo "reused-store-admin-key leaked in helm CLI arguments" >&2
  exit 1
fi

runtime_payload=$(python3 - <<'PY'
import base64, json
print(json.dumps({"data": {"E2B_ADMIN_KEY": base64.b64encode(b"reused-runtime-admin-key").decode()}}))
PY
)
: > "$fixture/helm.log"
env -u E2B_ADMIN_API_KEY MOCK_RUNTIME_CONFIG_JSON="$runtime_payload" \
  "$root/install-openkruise-agents.sh" --kube-context orbstack --e2b-domain e2b.example.test
if ! grep -q "adminApiKey: 'reused-runtime-admin-key'" "$fixture/helm.log"; then
  echo "expected reused adminApiKey from agents-sandbox-manager-runtime-config" >&2
  cat "$fixture/helm.log" >&2
  exit 1
fi

echo "install-openkruise-agents.sh security regression passed"
