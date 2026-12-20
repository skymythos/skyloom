#!/usr/bin/env sh
# 只在一次构建命令期间使用 Debian mirror 和保留下载；还原镜像内的原始源与 apt 配置。
# 缓存目录由 Dockerfile 的 BuildKit cache mount 提供，不能清空它们。
set -eu

mirror=${FUSION_APT_MIRROR:-}
case "$mirror" in
  *[!a-zA-Z0-9.-]*) echo 'FUSION_APT_MIRROR 必须是无凭据的镜像主机名' >&2; exit 2 ;;
esac
[ "$#" -gt 0 ] || { echo '用法: with-apt-network.sh <command> [args...]' >&2; exit 2; }

scratch=$(mktemp -d)
network_config=/etc/apt/apt.conf.d/99-fusion-build-network
cleanup() {
  rm -f "$network_config"
  if [ -f "$scratch/network-config" ]; then mv "$scratch/network-config" "$network_config"; fi
  if [ -f "$scratch/docker-clean" ]; then mv "$scratch/docker-clean" /etc/apt/apt.conf.d/docker-clean; fi
  rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [ -f "$network_config" ]; then mv "$network_config" "$scratch/network-config"; fi
# 官方 Debian 镜像的 docker-clean 会在安装后删掉 .deb，使 cache mount 失效。
if [ -f /etc/apt/apt.conf.d/docker-clean ]; then mv /etc/apt/apt.conf.d/docker-clean "$scratch/docker-clean"; fi
mkdir -p "$scratch/sources.list.d"
if [ -f /etc/apt/sources.list ]; then cp /etc/apt/sources.list "$scratch/sources.list"; else touch "$scratch/sources.list"; fi
if [ -d /etc/apt/sources.list.d ]; then cp -R /etc/apt/sources.list.d/. "$scratch/sources.list.d/"; fi
if [ -n "$mirror" ]; then
  for source in "$scratch/sources.list" "$scratch/sources.list.d/"*.list "$scratch/sources.list.d/"*.sources; do
    [ -f "$source" ] || continue
    sed -i "s|deb.debian.org|$mirror|g; s|security.debian.org|$mirror|g" "$source"
  done
fi
cat > "$network_config" <<EOF
Dir::Etc::sourcelist "$scratch/sources.list";
Dir::Etc::sourceparts "$scratch/sources.list.d";
Acquire::Retries "3";
Acquire::http::Timeout "30";
Acquire::https::Timeout "30";
Binary::apt::APT::Keep-Downloaded-Packages "true";
APT::Keep-Downloaded-Packages "true";
EOF
"$@"
