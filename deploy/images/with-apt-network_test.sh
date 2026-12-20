#!/usr/bin/env bash
# 在真实 Debian 容器内验证临时 apt 源、失败清理与缓存保留，不下载或安装软件。
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
image=${1:-node:24-bookworm}
docker run --rm --user root -i \
  -v "$root/with-apt-network.sh:/tmp/with-apt-network.sh:ro" \
  --entrypoint sh "$image" -s <<'CHECK'
set -eu
sha256sum /etc/apt/sources.list.d/debian.sources /etc/apt/apt.conf.d/docker-clean > /tmp/original-sha
mkdir -p /var/cache/apt/archives /var/lib/apt/lists
touch /var/cache/apt/archives/fusion-cache-sentinel /var/lib/apt/lists/fusion-cache-sentinel
FUSION_APT_MIRROR=mirrors.aliyun.com sh /tmp/with-apt-network.sh sh -ec '
  test ! -e /etc/apt/apt.conf.d/docker-clean
  eval "$(apt-config shell source Dir::Etc::sourceparts)"
  grep -q mirrors.aliyun.com "$source/debian.sources"
  ! grep -q mirrors.aliyun.com /etc/apt/sources.list.d/debian.sources
'
sha256sum -c /tmp/original-sha
if sh /tmp/with-apt-network.sh sh -c 'exit 17'; then exit 1; else result=$?; fi
test "$result" = 17
sha256sum -c /tmp/original-sha
test ! -e /etc/apt/apt.conf.d/99-fusion-build-network
test -f /var/cache/apt/archives/fusion-cache-sentinel
test -f /var/lib/apt/lists/fusion-cache-sentinel
if FUSION_APT_MIRROR='user:secret@mirror.example' sh /tmp/with-apt-network.sh true; then exit 1; fi
echo 'with-apt-network_test: PASS'
CHECK
