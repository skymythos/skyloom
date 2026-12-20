#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
cat > "$fixture/docker" <<'MOCK'
#!/usr/bin/env sh
case "$*" in
  *runtime-content-version*) printf '%s\n' "$TEST_CONTENT_VERSION" ;;
  *image-role*) printf '%s\n' "$TEST_IMAGE_ROLE" ;;
  *toolchain-tag*) printf '%s\n' "${TEST_TOOLCHAIN_TAG-}" ;;
  *) exit 3 ;;
esac
MOCK
chmod +x "$fixture/docker"
export PATH="$fixture:$PATH"
export TEST_CONTENT_VERSION=3 TEST_TOOLCHAIN_TAG=tc-0123456789abcdef0123
check() {
  "$root/check-runtime-base-image.sh" "$@"
}
expect_rejected() {
  local message=$1
  shift
  if check "$@" >/dev/null 2>&1; then
    echo "$message" >&2
    exit 1
  fi
}
for role in toolchain control-plane-base control-plane runtime; do
  TEST_IMAGE_ROLE=$role check fixture "$role"
done
TEST_IMAGE_ROLE=runtime check fixture runtime tc-0123456789abcdef0123

export TEST_IMAGE_ROLE=toolchain
TEST_CONTENT_VERSION=2 expect_rejected '旧内容版本的镜像被错误接受' fixture toolchain
TEST_CONTENT_VERSION='' expect_rejected '缺少版本标签的镜像被错误接受' fixture toolchain
TEST_IMAGE_ROLE=runtime expect_rejected '运行时镜像被错误接受为工具链' fixture toolchain
TEST_IMAGE_ROLE=control-plane expect_rejected '控制面镜像被错误接受为运行时镜像' fixture runtime
expect_rejected '工具链标签不一致的镜像被错误接受' fixture toolchain tc-ffffffffffffffffffff
TEST_TOOLCHAIN_TAG='' expect_rejected '缺少工具链标签的镜像被错误接受' fixture toolchain tc-0123456789abcdef0123

set +e
TEST_IMAGE_ROLE=sandbox check fixture sandbox >/dev/null 2>&1
status=$?
check fixture >/dev/null 2>&1
missing_status=$?
check fixture toolchain tc-0123456789abcdef0123 extra >/dev/null 2>&1
extra_status=$?
set -e
if [ "$status" -ne 2 ]; then
  echo "退役的 sandbox 角色应作为非法参数拒绝（exit 2），实际 $status" >&2
  exit 1
fi
if [ "$missing_status" -ne 2 ] || [ "$extra_status" -ne 2 ]; then
  echo "参数个数错误应 exit 2，实际 $missing_status/$extra_status" >&2
  exit 1
fi
echo '镜像基础层版本、角色与工具链标签回归通过'
