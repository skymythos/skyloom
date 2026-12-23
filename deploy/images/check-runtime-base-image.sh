#!/usr/bin/env sh
# 上层镜像只能基于内容版本和角色都匹配的下层镜像构建，不能继承旧源码层或错误角色。
set -eu
usage() {
  echo "usage: $0 <image> <toolchain|control-plane-base|control-plane|runtime> [expected-toolchain-tag]" >&2
  exit 2
}
if [ "$#" -ne 2 ] && [ "$#" -ne 3 ]; then
  usage
fi
image=$1
role=$2
expected_toolchain_tag=${3-}
case "$role" in toolchain|control-plane-base|control-plane|runtime) ;; *) usage ;; esac
label() {
  docker image inspect "$image" --format "{{index .Config.Labels \"$1\"}}"
}
if [ "$(label io.fusion.runtime-content-version)" != 3 ] ||
  [ "$(label io.fusion.image-role)" != "$role" ]; then
  echo "镜像内容版本或角色不符，请完整重建：$image（需要 runtime-content-version=3、image-role=$role）" >&2
  exit 1
fi
if [ "$#" -eq 3 ] && [ "$(label io.fusion.toolchain-tag)" != "$expected_toolchain_tag" ]; then
  echo "镜像内容版本或角色不符，请完整重建：$image（需要 toolchain-tag=$expected_toolchain_tag）" >&2
  exit 1
fi
