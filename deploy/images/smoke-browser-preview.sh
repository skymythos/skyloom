#!/usr/bin/env sh
# 真实development/HTTP/Chrome/noVNC验收；默认使用镜像预装浏览器。
set -eu
if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  echo 'usage: smoke-browser-preview.sh <runtime-image> [verified-chrome-zip]' >&2
  exit 2
fi
image=$1
archive=
if [ "$#" -eq 2 ]; then
  if [ ! -f "$2" ]; then
    echo 'browser archive not found' >&2
    exit 2
  fi
  archive=$(CDPATH= cd -- "$(dirname -- "$2")" && pwd)/$(basename -- "$2")
fi
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd)
evidence=${FUSION_BROWSER_PREVIEW_EVIDENCE_DIR:-"$repo_root/.fusion/local-verify/browser-preview-smoke"}
mkdir -p "$evidence"
evidence=$(CDPATH= cd -- "$evidence" && pwd)
architecture=$(docker image inspect "$image" --format '{{.Architecture}}')
case "$architecture" in amd64|arm64) ;; *) echo 'unsupported image architecture' >&2; exit 2;; esac
(
  cd "$repo_root/components/agent-runner"
  CGO_ENABLED=0 GOOS=linux GOARCH="$architecture" go test -c -tags browser_preview_smoke -o "$evidence/preview-smoke.test" ./internal/browserpreview
)
container="fusion-browser-preview-smoke-$$"
cleanup() { docker logs "$container" > "$evidence/development.log" 2>&1 || true; docker rm -f "$container" >/dev/null 2>&1 || true; }
trap cleanup EXIT HUP INT TERM
set -- -d --init --name "$container" --network none --user 10001:10001 --read-only \
  --cpus 2 --memory 6144m --pids-limit 768 --cap-drop ALL --security-opt no-new-privileges \
  --tmpfs /tmp:rw,exec,mode=1777 --tmpfs /workspace:rw,uid=10001,gid=10001,mode=0755 \
  --tmpfs /var/lib/fusion:rw,uid=10001,gid=10001,mode=0700 \
  --tmpfs /home/fusion:rw,exec,uid=10001,gid=10001,mode=0700 \
  --tmpfs /var/run/fusion-agent:rw,uid=10001,gid=10001,mode=0700 \
  --tmpfs /var/run/fusion-owner:rw,uid=10001,gid=10001,mode=0700
if [ -n "$archive" ]; then
  set -- "$@" --mount "type=bind,source=$archive,target=/browser.zip,readonly"
fi
set -- "$@" \
  --mount "type=bind,source=$evidence,target=/evidence" \
  --mount "type=bind,source=$script_dir/browser-preview-smoke.mjs,target=/preview-smoke.mjs,readonly" \
  -e FUSION_DEVELOPMENT_USER_ID=preview-smoke-user \
  -e FUSION_DEVELOPMENT_ENVIRONMENT_ID=preview-smoke-environment \
  -e FUSION_RUNTIME_GENERATION=1 -e FUSION_PROJECT_MEMORY_URL=http://127.0.0.1:8085 \
  -e FUSION_PROJECT_MEMORY_TOKEN=preview-smoke-isolated-fixture-token-v1 \
  "$image"
docker run "$@" >/dev/null

if [ -n "$archive" ]; then
  docker exec "$container" sh -ceu 'mkdir -p "$FUSION_RUNTIME_FEATURE_ROOT"; cp /browser.zip "$FUSION_RUNTIME_FEATURE_ROOT/download.zip.part"'
fi
docker exec -i "$container" python3 - <<'PY'
import time
import urllib.request
limit = time.monotonic() + 60
while True:
    try:
        with urllib.request.urlopen("http://127.0.0.1:8081/healthz", timeout=2) as response:
            assert response.status == 200
            break
    except Exception:
        if time.monotonic() >= limit:
            raise
        time.sleep(0.2)
PY
docker exec "$container" /evidence/preview-smoke.test -test.run '^TestBrowserPreviewRuntimeSmoke$' -test.v -test.timeout 180s > "$evidence/smoke.log" 2>&1 || { cat "$evidence/smoke.log" >&2; exit 1; }
cat "$evidence/smoke.log"
echo "browser preview runtime smoke passed: $evidence"
