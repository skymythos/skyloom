#!/usr/bin/env sh
set -eu

kube_context=${FUSION_KUBE_CONTEXT:-orbstack}
postgres_container=${FUSION_LOCAL_POSTGRES_CONTAINER:-platform-postgres}
namespace=fusion
confirmation=${FUSION_LOCAL_RESET_CONFIRM:-}

if [ "$kube_context" != orbstack ]; then
  echo "refusing to reset non-OrbStack context: $kube_context" >&2
  exit 1
fi
if ! kubectl --context "$kube_context" cluster-info >/dev/null 2>&1; then
  echo "Kubernetes context is unavailable: $kube_context" >&2
  exit 1
fi
# 该工具仅维护旧 Docker PostgreSQL 安装，不能清理 Helm 管理的数据与资源。
helm_release=$(kubectl --context "$kube_context" -n "$namespace" get deployment fusion-control-plane \
  --ignore-not-found -o 'jsonpath={.metadata.annotations.meta\.helm\.sh/release-name}')
if [ -n "$helm_release" ]; then
  echo "拒绝清理 Helm 安装；请按 deploy/helm/README.md 维护备份与数据。" >&2
  exit 1
fi
if ! docker container inspect "$postgres_container" >/dev/null 2>&1; then
  echo "local PostgreSQL container not found: $postgres_container" >&2
  exit 1
fi
if [ "$(docker container inspect "$postgres_container" --format '{{.State.Running}}')" != true ]; then
  echo "local PostgreSQL container is not running: $postgres_container" >&2
  exit 1
fi

echo "Fusion local business-data reset plan ($kube_context):"
echo "  delete PostgreSQL database: fusion"
echo "  delete roles fusion/lightrag only when no preserved database depends on them; otherwise rotate credentials during deploy"
echo "  preserve: legacy fusion_memory database and role for verified file-memory migration"
echo "  delete objects in S3 buckets: fusion-capabilities, fusion-knowledge"
echo "  delete Sandboxes selected by: fusion.io/installation-id=fusion-local"
echo "  delete Sandbox Secrets selected by: app.kubernetes.io/managed-by=fusion,fusion.io/installation-id=fusion-local"
echo "  delete Deployments: fusion-control-plane, fusion-sandbox-gateway, lightrag-data-plane"
echo "  delete Secrets: fusion-control-plane-secrets, fusion-platform-encryption-key, fusion-postgres-secrets, fusion-capability-s3, lightrag-data-plane-secrets"
echo "  delete Job: fusion-memory-database-migration"
echo "  preserve: all other PostgreSQL databases/roles, all other S3 buckets, local Registry/images, Git/worktrees"

echo "Current matching Kubernetes resources:"
kubectl --context "$kube_context" -n "$namespace" get sandbox \
  -l fusion.io/installation-id=fusion-local -o name 2>/dev/null || true
kubectl --context "$kube_context" -n "$namespace" get secret \
  -l app.kubernetes.io/managed-by=fusion,fusion.io/installation-id=fusion-local -o name 2>/dev/null || true
for resource in \
  deployment/fusion-control-plane \
  deployment/fusion-sandbox-gateway \
  deployment/lightrag-data-plane \
  job/fusion-memory-database-migration \
  secret/fusion-control-plane-secrets \
  secret/fusion-platform-encryption-key \
  secret/fusion-postgres-secrets \
  secret/fusion-capability-s3 \
  secret/lightrag-data-plane-secrets
do
  kubectl --context "$kube_context" -n "$namespace" get "$resource" -o name 2>/dev/null || true
done

if [ "$confirmation" != reset-fusion-local ]; then
  echo "Dry run only. Set FUSION_LOCAL_RESET_CONFIRM=reset-fusion-local to execute this exact plan."
  exit 0
fi

echo "==> Deleting Fusion workloads and credentials"
kubectl --context "$kube_context" -n "$namespace" delete job/fusion-memory-database-migration \
  --ignore-not-found --wait=true
kubectl --context "$kube_context" -n "$namespace" delete sandbox \
  -l fusion.io/installation-id=fusion-local --ignore-not-found --wait=true
kubectl --context "$kube_context" -n "$namespace" delete secret \
  -l app.kubernetes.io/managed-by=fusion,fusion.io/installation-id=fusion-local --ignore-not-found --wait=true
kubectl --context "$kube_context" -n "$namespace" delete deployment \
  fusion-control-plane fusion-sandbox-gateway lightrag-data-plane --ignore-not-found --wait=true
kubectl --context "$kube_context" -n "$namespace" delete secret \
  fusion-control-plane-secrets fusion-platform-encryption-key fusion-postgres-secrets fusion-capability-s3 lightrag-data-plane-secrets \
  --ignore-not-found --wait=true

echo "==> Emptying only the Fusion capability and Knowledge buckets"
ministack_pod=$(kubectl --context "$kube_context" -n tidemind get pods \
  -l app.kubernetes.io/name=ministack -o jsonpath='{.items[0].metadata.name}')
kubectl --context "$kube_context" -n tidemind exec "$ministack_pod" -- python -c \
  'import boto3; c=boto3.client("s3",endpoint_url="http://127.0.0.1:4566",aws_access_key_id="ministack-local",aws_secret_access_key="ministack-local",region_name="us-east-1")
for bucket in ("fusion-capabilities", "fusion-knowledge"):
 token=None
 if bucket not in [item["Name"] for item in c.list_buckets()["Buckets"]]: continue
 while True:
  args={"Bucket":bucket}; args.update({"KeyMarker":token[0],"VersionIdMarker":token[1]} if token else {})
  r=c.list_object_versions(**args)
  objects=[{"Key":item["Key"],"VersionId":item["VersionId"]} for group in ("Versions","DeleteMarkers") for item in r.get(group,[])]
  objects and c.delete_objects(Bucket=bucket,Delete={"Objects":objects,"Quiet":True})
  token=(r.get("NextKeyMarker"),r.get("NextVersionIdMarker")) if r.get("IsTruncated") else None
  if not token: break'

echo "==> Dropping only the Fusion databases and roles"
docker exec -i "$postgres_container" sh -c \
  'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
SELECT pg_terminate_backend(pid)
FROM pg_stat_activity
WHERE datname = 'fusion' AND pid <> pg_backend_pid();
DROP DATABASE IF EXISTS fusion;
SELECT 'DROP ROLE fusion'
WHERE EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'fusion')
  AND NOT EXISTS (
    SELECT 1 FROM pg_database
    WHERE datdba = (SELECT oid FROM pg_roles WHERE rolname = 'fusion')
  ) \gexec
SELECT 'DROP ROLE lightrag'
WHERE EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'lightrag')
  AND NOT EXISTS (
    SELECT 1 FROM pg_database
    WHERE datdba = (SELECT oid FROM pg_roles WHERE rolname = 'lightrag')
  ) \gexec
SQL

echo "Fusion local business data reset complete. 请按 deploy/helm/README.md 的存量环境迁移步骤恢复；本工具仅适用于旧 Docker PostgreSQL 安装。"
