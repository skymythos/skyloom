#!/usr/bin/env sh
# Exercises the image-content gate without starting Docker containers.
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
smoke_script="$script_dir/smoke-development-environment-image.sh"
test_dir=$(mktemp -d "${TMPDIR:-/tmp}/fusion-development-image-smoke-test.XXXXXX")

cleanup() {
  rm -rf "$test_dir"
}
trap cleanup EXIT HUP INT TERM

mkdir -p "$test_dir/bin"

cat > "$test_dir/bin/docker" <<'EOF'
#!/usr/bin/env sh
set -eu

printf '%s\n' "$*" >> "$FAKE_DOCKER_LOG"
if [ "$1 $2" = 'image inspect' ]; then
  echo runtime
  exit 0
fi
if [ "$1" = run ]; then
  case "$*" in
    *'browser base: bundled; disabled by default; no download or browser process required'*)
      if [ "${FAKE_IMAGE_CONTENT_CASE:?}" = browser-failed ]; then
        echo "browser base unexpectedly requires an installation" >&2
        exit 1
      fi
      ;;
    *'preinstalled browser rendering smoke passed'*)
      if [ "${FAKE_IMAGE_CONTENT_CASE:?}" = browser-render-failed ]; then
        echo "preinstalled browser rendering smoke failed" >&2
        exit 1
      fi
      ;;
  esac
  case " $* " in
    *' --entrypoint sh '*)
      case "${FAKE_IMAGE_CONTENT_CASE:?}" in
        valid|browser-failed|browser-render-failed) exit 0 ;;
        missing-required)
          echo "Development Environment image is missing required executable: /app/fusion-harness" >&2
          exit 1
          ;;
        prohibited-path)
          echo "Development Environment image contains prohibited path: /app/repository-seed" >&2
          exit 1
          ;;
      esac
      ;;
  esac
fi
EOF

chmod 755 "$test_dir/bin/docker"

run_case() {
  case_name=$1
  expected_status=$2
  log_file="$test_dir/$case_name.docker.log"
  output_file="$test_dir/$case_name.stdout"
  error_file="$test_dir/$case_name.stderr"

  set +e
  PATH="$test_dir/bin:$PATH" \
    FAKE_DOCKER_LOG="$log_file" \
    FAKE_IMAGE_CONTENT_CASE="$case_name" \
    "$smoke_script" test-image >"$output_file" 2>"$error_file"
  actual_status=$?
  set -e

  test "$actual_status" -eq "$expected_status"
  grep -q -- '--entrypoint sh' "$log_file"

  case "$case_name" in
    valid)
      grep -q 'Development Environment image smoke passed: test-image' "$output_file"
      grep -q -- ' -d ' "$log_file"
      grep -q -- '--read-only' "$log_file"
      grep -q -- 'rustup toolchain link fusion-smoke' "$log_file"
      grep -q -- '-e FUSION_RUNTIME_GENERATION=1' "$log_file"
      grep -q -- '-e FUSION_PROJECT_MEMORY_URL=http://127.0.0.1:8085' "$log_file"
      grep -q -- '-e FUSION_SANDBOX_DAEMON_TOKEN=' "$log_file"
      ! grep -q -- 'FUSION_SSH_' "$log_file"
      grep -q -- 'browser base: bundled; disabled by default' "$log_file"
      grep -q -- '/opt/fusion/browser/smoke.mjs' "$log_file"
      grep -q -- 'preinstalled browser rendering smoke passed' "$log_file"
      ;;
    browser-failed)
      grep -q 'browser base unexpectedly requires an installation' "$error_file"
      ! grep -q -- ' -d ' "$log_file"
      ! grep -q 'Development Environment image smoke passed' "$output_file"
      ;;
    browser-render-failed)
      grep -q 'preinstalled browser rendering smoke failed' "$error_file"
      ! grep -q -- ' -d ' "$log_file"
      ! grep -q 'Development Environment image smoke passed' "$output_file"
      ;;
    missing-required)
      grep -q 'missing required executable: /app/fusion-harness' "$error_file"
      ! grep -q -- ' -d ' "$log_file"
      ;;
    prohibited-path)
      grep -q 'contains prohibited path: /app/repository-seed' "$error_file"
      ! grep -q -- ' -d ' "$log_file"
      ;;
  esac
}

run_case valid 0
run_case missing-required 1
run_case prohibited-path 1
run_case browser-failed 1
run_case browser-render-failed 1

echo "Development Environment image-content smoke regression passed"
