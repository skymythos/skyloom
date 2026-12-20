#!/usr/bin/env sh
# 只读检查：命名切换不得意外创建一套没有旧数据的新环境。
set -eu
kube_context=${1:?usage: check-legacy-deployment.sh KUBE_CONTEXT [POSTGRES_CONTAINER]}
legacy_namespace=$(kubectl --context "$kube_context" get namespace dalqen --ignore-not-found -o name)
if [ -n "$legacy_namespace" ]; then
  echo "检测到旧 Dalqen namespace。请先按 Fusion 命名迁移 ADR 完成停写、备份、数据与凭据迁移及旧环境归档，再部署 Fusion。" >&2
  exit 1
fi
if [ -n "${2:-}" ]; then
  legacy_databases=$(docker exec "$2" sh -c 'psql -v ON_ERROR_STOP=1 -At -U "$POSTGRES_USER" -d postgres -c "SELECT datname FROM pg_database WHERE datname IN ('"'"'dalqen'"'"', '"'"'dalqen_memory'"'"')"')
  if [ -n "$legacy_databases" ]; then
    echo "检测到旧 Dalqen 数据库。必须先完成已备份数据的迁移与旧库归档，禁止直接初始化空 Fusion 数据库。" >&2
    exit 1
  fi
fi
