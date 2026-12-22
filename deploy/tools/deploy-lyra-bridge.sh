#!/usr/bin/env bash
# Bridge script to deploy upstream open-source Lyra (ai-gateway) Helm chart alongside Fusion.
set -euo pipefail

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
project_root=$(CDPATH= cd -- "$script_dir/../.." && pwd)

context=${FUSION_KUBE_CONTEXT:-minikube-ubuntu}
namespace=${FUSION_HELM_NAMESPACE:-fusion}
lyra_release=${FUSION_LYRA_RELEASE:-lyra}
lyra_chart=${FUSION_LYRA_CHART:-}
phase=
timeout=${FUSION_HELM_TIMEOUT:-10m}
private_values=
maas_secrets=
extra_values=()

usage() {
  cat <<'EOF'
Usage: deploy/tools/deploy-lyra-bridge.sh --phase pre-secrets|install|check [options]

Options:
  --context <ctx>           Kubernetes context (default: minikube-ubuntu)
  --namespace <ns>          Kubernetes namespace (default: fusion)
  --lyra-release <name>     Helm release name for Lyra (default: lyra)
  --lyra-chart <path>       Path to lyra-gateway/deploy/helm/ai-gateway
  --private-values <file>   Fusion private values file
  --maas-secrets <file>     Optional JSON file containing flat Lyra runtime secrets
  -f, --values <file>       Additional Fusion values file (repeatable)
  --timeout <duration>      Helm wait timeout (default: 10m)
  --phase <phase>           One of: pre-secrets, install, check
EOF
}

fail() {
  echo "deploy-lyra-bridge: $*" >&2
  exit 2
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --context) [ "$#" -ge 2 ] || fail "$1 requires value"; context=$2; shift 2 ;;
    --namespace) [ "$#" -ge 2 ] || fail "$1 requires value"; namespace=$2; shift 2 ;;
    --lyra-release) [ "$#" -ge 2 ] || fail "$1 requires value"; lyra_release=$2; shift 2 ;;
    --lyra-chart) [ "$#" -ge 2 ] || fail "$1 requires value"; lyra_chart=$2; shift 2 ;;
    --private-values) [ "$#" -ge 2 ] || fail "$1 requires value"; private_values=$2; shift 2 ;;
    --maas-secrets) [ "$#" -ge 2 ] || fail "$1 requires value"; maas_secrets=$2; shift 2 ;;
    -f|--values) [ "$#" -ge 2 ] || fail "$1 requires value"; extra_values+=("$2"); shift 2 ;;
    --timeout) [ "$#" -ge 2 ] || fail "$1 requires value"; timeout=$2; shift 2 ;;
    --phase) [ "$#" -ge 2 ] || fail "$1 requires value"; phase=$2; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) fail "unknown option: $1" ;;
  esac
done

case "$phase" in pre-secrets|install|check) ;; *) fail "invalid --phase: $phase" ;; esac
for tool in helm kubectl python3; do
  command -v "$tool" >/dev/null 2>&1 || fail "missing command: $tool"
done

if [ -z "$lyra_chart" ]; then
  for cand in \
    "$project_root/../lyra-gateway/deploy/helm/ai-gateway" \
    "$project_root/../../lyra-gateway/deploy/helm/ai-gateway" \
    "$project_root/../../../lyra-gateway/deploy/helm/ai-gateway" \
    "/Users/chuntao.liao/Github/apigo-oversea/enterprises/lyra-gateway/deploy/helm/ai-gateway"
  do
    if [ -f "$cand/Chart.yaml" ]; then
      lyra_chart=$cand
      break
    fi
  done
fi
[ -n "$lyra_chart" ] && [ -f "$lyra_chart/Chart.yaml" ] \
  || fail "Lyra Helm chart not found; pass --lyra-chart or set FUSION_LYRA_CHART"

val_files=()
if [ -n "$private_values" ]; then val_files+=("$private_values"); fi
if [ "${#extra_values[@]}" -gt 0 ]; then val_files+=("${extra_values[@]}"); fi

BRIDGE_ARGS=("$phase" "$context" "$namespace" "$lyra_release" "$lyra_chart" "$timeout" "${maas_secrets:-}")
if [ "${#val_files[@]}" -gt 0 ]; then BRIDGE_ARGS+=("${val_files[@]}"); fi

python3 - "${BRIDGE_ARGS[@]}" <<'PY'
import base64
import hashlib
import json
import os
import secrets
import subprocess
import sys
import tempfile
import urllib.parse
import yaml

phase, ctx, ns, release, chart, timeout, maas_secrets_file = sys.argv[1:8]
val_files = sys.argv[8:]

DEFAULT_IMAGES = {
    "controlPlane": os.environ.get(
        "FUSION_LYRA_CONTROL_PLANE_IMAGE",
        "ghcr.io/skymythos/lyra-control-plane:v1.0.0-ALPHA.1@sha256:18bf5a8fb9ac8093e452437905ce83dd6dba5dc14573b58f0c79946a1e6071dd",
    ),
    "gateway": os.environ.get(
        "FUSION_LYRA_GATEWAY_IMAGE",
        "ghcr.io/skymythos/lyra-gateway:v1.0.0-ALPHA.1@sha256:cc3c1a3567381209c37be1552223516292d3847acd4246ae1e71c22609fe66de",
    ),
    "migrations": os.environ.get(
        "FUSION_LYRA_MIGRATIONS_IMAGE",
        "ghcr.io/skymythos/lyra-migrations:v1.0.0-ALPHA.1@sha256:10f3344219b66274c8bd60c6744944d445264d6945ffef30777b4c416be1116b",
    ),
}
DEFAULT_REDIS_IMAGE = os.environ.get(
    "FUSION_LYRA_REDIS_IMAGE",
    "redis:7-alpine@sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe",
)


def deep_merge(dst, src):
    for k, v in (src or {}).items():
        if isinstance(v, dict) and isinstance(dst.get(k), dict):
            deep_merge(dst[k], v)
        else:
            dst[k] = v
    return dst


def load_values(paths):
    merged = {}
    for p in paths:
        if not p:
            continue
        with open(p, "r", encoding="utf-8") as f:
            data = yaml.safe_load(f) or {}
        if isinstance(data, dict):
            deep_merge(merged, data)
    return merged


def get_nested(d, *keys, default=None):
    cur = d
    for k in keys:
        if not isinstance(cur, dict) or k not in cur:
            return default
        cur = cur[k]
    return cur if cur is not None else default


def kubectl(*args, input_bytes=None, check=True):
    return subprocess.run(
        ["kubectl", "--context", ctx, "-n", ns, *args],
        input=input_bytes,
        capture_output=True,
        check=check,
    )


def read_secret_data(name):
    r = kubectl("get", "secret", name, "-o", "json", check=False)
    if r.returncode != 0:
        return {}
    raw = json.loads(r.stdout).get("data") or {}
    return {k: base64.b64decode(v).decode("utf-8") for k, v in raw.items()}


def orphan_helm_secret(name):
    r = kubectl("get", "secret", name, "-o", "json", check=False)
    if r.returncode != 0:
        return
    meta = (json.loads(r.stdout) or {}).get("metadata") or {}
    ann = meta.get("annotations") or {}
    lbl = meta.get("labels") or {}
    patch = {}
    new_ann = {}
    if ann.get("meta.helm.sh/release-name") or ann.get("meta.helm.sh/release-namespace"):
        new_ann["meta.helm.sh/release-name"] = None
        new_ann["meta.helm.sh/release-namespace"] = None
    if ann.get("helm.sh/resource-policy") != "keep":
        new_ann["helm.sh/resource-policy"] = "keep"
    if new_ann:
        patch.setdefault("metadata", {})["annotations"] = new_ann
    if lbl.get("app.kubernetes.io/managed-by") == "Helm":
        patch.setdefault("metadata", {})["labels"] = {"app.kubernetes.io/managed-by": None}
    if patch:
        kubectl("patch", "secret", name, "--type=merge", "-p", json.dumps(patch), check=True)


def apply_obj(obj):
    if obj.get("kind") == "Secret":
        orphan_helm_secret(obj["metadata"]["name"])
    kubectl("apply", "-f", "-", input_bytes=json.dumps(obj).encode("utf-8"), check=True)


def pvc_is_bound(name):
    r = kubectl("get", "pvc", name, "-o", "jsonpath={.status.phase}", check=False)
    return r.returncode == 0 and r.stdout.decode().strip() == "Bound"


def svc_exists(name):
    return kubectl("get", "svc", name, check=False).returncode == 0


def resolve_secrets(merged):
    file_sec = {}
    if maas_secrets_file:
        with open(maas_secrets_file, "r", encoding="utf-8") as f:
            file_sec = json.load(f) or {}
    val_sec = get_nested(merged, "lyra", "secrets", default={}) or get_nested(merged, "maas", "builtin", "secrets", default={}) or {}

    live_rt = read_secret_data("lyra-runtime")
    legacy_rt = read_secret_data("fusion-maas-runtime")
    live_db = read_secret_data("lyra-database")
    live_rd = read_secret_data("lyra-redis")
    live_int = read_secret_data("fusion-maas-integration")
    live_oidc = read_secret_data("lyra-oidc-client")
    legacy_oidc_clients = read_secret_data("fusion-maas-oidc-clients")

    legacy_oidc_secret = ""
    if legacy_oidc_clients.get("clients-json"):
        try:
            arr = json.loads(legacy_oidc_clients["clients-json"])
            if isinstance(arr, list) and arr and isinstance(arr[0], dict):
                legacy_oidc_secret = str(arr[0].get("client_secret") or "")
        except Exception:
            pass

    def pick(secret_key, json_key, sources, gen_fn):
        for src in sources:
            val = (src or {}).get(secret_key if src in (live_rt, legacy_rt, live_db, live_rd, live_int, live_oidc) else json_key)
            if val:
                return val
        return gen_fn()

    rt_keys = [
        ("jwt-secret", "jwtSecret"),
        ("internal-api-token", "internalApiToken"),
        ("encryption-key", "encryptionKey"),
        ("gateway-callback-token", "gatewayCallbackToken"),
        ("lyra-engine-token", "lyraEngineToken"),
        ("lyra-gateway-token", "lyraGatewayToken"),
        ("lyra-delegation-key", "lyraDelegationKey"),
    ]
    rt = {sk: pick(sk, jk, [live_rt, legacy_rt, file_sec, val_sec], lambda: secrets.token_hex(32)) for sk, jk in rt_keys}
    pg_pass = pick("postgres-password", "postgresPassword", [live_db, legacy_rt, file_sec, val_sec], lambda: secrets.token_hex(24))
    rd_pass = pick("redis-password", "redisPassword", [live_rd, legacy_rt, file_sec, val_sec], lambda: secrets.token_hex(24))
    int_tok = pick("integration-token", "integrationToken", [live_int, file_sec, val_sec], lambda: secrets.token_hex(32))
    oidc_sec = pick("client-secret", "oidcClientSecret", [live_oidc, {"client-secret": legacy_oidc_secret}, file_sec, val_sec], lambda: secrets.token_hex(32))
    return rt, pg_pass, rd_pass, int_tok, oidc_sec


def make_secret(name, data):
    return {
        "apiVersion": "v1",
        "kind": "Secret",
        "metadata": {
            "name": name,
            "namespace": ns,
            "labels": {"app.kubernetes.io/part-of": "fusion", "app.kubernetes.io/component": "lyra-bridge"},
        },
        "type": "Opaque",
        "stringData": data,
    }


def extract_bridge_config(merged):
    public_url = str(get_nested(merged, "publicURL", default="")).rstrip("/")
    console_url = str(get_nested(merged, "maas", "consoleURL", default="")).rstrip("/")
    issuer = str(get_nested(merged, "maas", "issuer", default="") or (f"{public_url}/oidc" if public_url else ""))
    install_id = str(get_nested(merged, "sandbox", "installationID", default="fusion-local"))
    storage_class = str(get_nested(merged, "postgresql", "storageClass", default=""))
    obs_enabled = bool(get_nested(merged, "observability", "enabled", default=True))
    tls_trust = get_nested(merged, "tlsTrust", default={}) or {}
    pull_secrets = get_nested(merged, "images", "pullSecrets", default=[]) or []
    return public_url, console_url, issuer, install_id, storage_class, obs_enabled, tls_trust, pull_secrets


def resolve_lyra_images(merged):
    cfg = get_nested(merged, "lyra", "images", default={}) or {}
    env_map = {
        "controlPlane": "FUSION_LYRA_CONTROL_PLANE_IMAGE",
        "gateway": "FUSION_LYRA_GATEWAY_IMAGE",
        "migrations": "FUSION_LYRA_MIGRATIONS_IMAGE",
    }
    dep_map = {
        "controlPlane": f"{release}-ai-gateway-control-plane",
        "gateway": f"{release}-ai-gateway-gateway",
    }
    last_deployed = {}
    hist_r = subprocess.run(
        ["helm", "--kube-context", ctx, "-n", ns, "history", release, "-o", "json"],
        capture_output=True, check=False,
    )
    if hist_r.returncode == 0:
        try:
            hist = json.loads(hist_r.stdout) or []
            deployed = [h for h in hist if h.get("status") == "deployed"]
            if deployed:
                rev = str(deployed[-1]["revision"])
                val_r = subprocess.run(
                    ["helm", "--kube-context", ctx, "-n", ns, "get", "values", release, "--revision", rev, "-o", "json"],
                    capture_output=True, check=False,
                )
                if val_r.returncode == 0:
                    last_deployed = get_nested(json.loads(val_r.stdout) or {}, "images", default={}) or {}
        except Exception:
            last_deployed = {}

    resolved = {}
    for key in ("controlPlane", "gateway", "migrations"):
        val = os.environ.get(env_map[key]) or cfg.get(key) or last_deployed.get(key)
        if not val and key in dep_map:
            dr = kubectl("get", "deploy", dep_map[key], "-o", "jsonpath={.spec.template.spec.containers[0].image}", check=False)
            if dr.returncode == 0 and dr.stdout.decode().strip():
                val = dr.stdout.decode().strip()
        resolved[key] = str(val or DEFAULT_IMAGES[key])
    return resolved


def recover_pending_lyra_release():
    st_r = subprocess.run(
        ["helm", "--kube-context", ctx, "-n", ns, "status", release, "-o", "json"],
        capture_output=True, check=False,
    )
    if st_r.returncode != 0:
        return
    try:
        status = (json.loads(st_r.stdout) or {}).get("info", {}).get("status", "")
    except Exception:
        return
    if status not in ("pending-upgrade", "pending-install", "pending-rollback"):
        return
    print(f"Recovering {release} from stuck status={status}")
    kubectl("delete", "job", f"{release}-ai-gateway-migrate", "--ignore-not-found", "--wait=false", check=False)
    hist_r = subprocess.run(
        ["helm", "--kube-context", ctx, "-n", ns, "history", release, "-o", "json"],
        capture_output=True, check=False,
    )
    deployed = []
    if hist_r.returncode == 0:
        try:
            deployed = [h for h in (json.loads(hist_r.stdout) or []) if h.get("status") == "deployed"]
        except Exception:
            deployed = []
    if deployed:
        target_rev = str(deployed[-1]["revision"])
        subprocess.run(
            ["helm", "--kube-context", ctx, "-n", ns, "rollback", release, target_rev, "--wait", "--timeout", timeout],
            check=True,
        )
        print(f"Rolled back {release} to deployed revision {target_rev}")
    else:
        subprocess.run(["helm", "--kube-context", ctx, "-n", ns, "uninstall", release, "--wait"], check=False)


def build_lyra_values(merged, migration_mode, use_greptime, reports_claim):
    _, console_url, issuer, install_id, storage_class, obs_enabled, tls_trust, pull_secrets = extract_bridge_config(merged)
    if not console_url or not issuer:
        raise SystemExit("deploy-lyra-bridge: maas.consoleURL and publicURL/maas.issuer are required")
    images = resolve_lyra_images(merged)

    vals = {
        "layout": "split",
        "images": {
            "controlPlane": images["controlPlane"],
            "gateway": images["gateway"],
            "migrations": images["migrations"],
            "pullPolicy": "IfNotPresent",
            "pullSecrets": pull_secrets,
        },
        "existingSecret": "lyra-runtime",
        "consoleOrigin": console_url,
        "postgresql": {"existingSecret": "lyra-database", "dsnKey": "database-url"},
        "redis": {"address": f"lyra-redis.{ns}.svc:6379", "existingSecret": "lyra-redis", "passwordKey": "redis-password", "db": 0, "tls": False},
        "integration": {"enabled": True, "installationID": install_id, "issuer": issuer, "existingSecret": "fusion-maas-integration", "tokenKey": "integration-token"},
        "oidc": {"enabled": True, "issuer": issuer, "clientID": "maas", "redirectURL": f"{console_url}/api/v1/auth/oidc/callback", "existingSecret": "lyra-oidc-client", "clientSecretKey": "client-secret", "allowHTTP": False},
        "migration": {"enabled": True, "mode": migration_mode},
        "persistence": {"existingClaim": reports_claim} if reports_claim else ({"storageClass": storage_class, "size": "5Gi"} if storage_class else {"size": "5Gi"}),
        "controlPlane": {},
        "gateway": {},
        "engine": {},
    }
    if obs_enabled:
        otlp = f"http://fusion-otel-collector.{ns}.svc:4318"
        vals["controlPlane"]["otlpTracesEndpoint"] = otlp
        vals["gateway"]["otlpTracesEndpoint"] = otlp
        vals["engine"]["otlpTracesEndpoint"] = otlp
    if use_greptime:
        vals["controlPlane"]["prometheusURL"] = f"http://fusion-greptimedb.{ns}.svc:4000/v1/prometheus"
    cm_name = str(tls_trust.get("configMapName") or "")
    host_aliases = tls_trust.get("hostAliases") or []
    if cm_name or host_aliases:
        vals["tlsTrust"] = {"configMapName": cm_name, "key": str(tls_trust.get("key") or "ca-bundle.crt"), "hostAliases": host_aliases}
    return vals


def run_helm(vals, dry_run=False):
    with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False) as tf:
        os.chmod(tf.name, 0o600)
        json.dump(vals, tf)
        path = tf.name
    try:
        cmd = [
            "helm", "upgrade", "--install", release, chart,
            "--kube-context", ctx, "--namespace", ns, "--create-namespace",
            "-f", path, "--wait", "--wait-for-jobs", "--timeout", timeout,
        ]
        if dry_run:
            cmd += ["--dry-run=server", "--hide-secret"]
            subprocess.run(cmd, stdout=subprocess.DEVNULL, check=True)
            print(f"Lyra preflight OK (context={ctx} namespace={ns} release={release})")
        else:
            subprocess.run(cmd, check=True)
            print(f"Lyra release ready (context={ctx} namespace={ns} release={release})")
    finally:
        os.unlink(path)


def ensure_postgres_and_detect_mode(pg_pass):
    sql = (
        "SELECT format('CREATE ROLE ai_gateway LOGIN PASSWORD %L', :'pw') "
        "WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ai_gateway')\\gexec\n"
        "ALTER ROLE ai_gateway WITH LOGIN PASSWORD :'pw';\n"
        "SELECT 'CREATE DATABASE ai_gateway OWNER ai_gateway' "
        "WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'ai_gateway')\\gexec\n"
        "GRANT ALL PRIVILEGES ON DATABASE ai_gateway TO ai_gateway;\n"
    )
    script = f"\\set pw '{pg_pass.replace(chr(39), chr(39)*2)}'\n{sql}"
    kubectl("exec", "-i", "fusion-postgresql-0", "--", "psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "fusion", "-d", "fusion", input_bytes=script.encode("utf-8"), check=True)
    # Ensure role owns public schema and check whether users table already exists
    kubectl("exec", "-i", "fusion-postgresql-0", "--", "psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "fusion", "-d", "ai_gateway", input_bytes=b"GRANT ALL ON SCHEMA public TO ai_gateway;\n", check=True)
    res = kubectl("exec", "fusion-postgresql-0", "--", "psql", "-X", "-U", "fusion", "-d", "ai_gateway", "-Atc", "SELECT to_regclass('public.users') IS NOT NULL;", check=True)
    return "upgrade" if res.stdout.decode().strip() == "t" else "initialize"


def resolve_redis_image(merged):
    explicit = os.environ.get("FUSION_LYRA_REDIS_IMAGE") or get_nested(merged, "lyra", "images", "redis")
    if explicit:
        return str(explicit)
    cur = kubectl("get", "statefulset", "lyra-redis", "-o", "jsonpath={.spec.template.spec.containers[0].image}", check=False)
    if cur.returncode == 0:
        existing = cur.stdout.decode().strip()
        if existing:
            return existing
    return DEFAULT_REDIS_IMAGE


def migrate_legacy_managed_maas(merged):
    _, _, issuer, _, _, _, _, _ = extract_bridge_config(merged)
    gw_url = str(get_nested(merged, "maas", "gatewayURL", default="")).strip()
    cp_url = str(get_nested(merged, "maas", "controlPlaneURL", default="")).strip()
    legacy_urls = {f"http://fusion-maas-gateway.{ns}.svc.cluster.local:8080/v1", f"http://fusion-maas-gateway.{ns}.svc:8080/v1", "http://fusion-maas-gateway:8080/v1"}
    if not gw_url or not cp_url or not issuer or gw_url in legacy_urls:
        return
    probe = kubectl("exec", "fusion-postgresql-0", "--", "psql", "-X", "-U", "fusion", "-d", "fusion", "-Atc", "SELECT CASE WHEN to_regclass('public.llm_gateways') IS NOT NULL THEN COALESCE((SELECT base_url FROM llm_gateways WHERE id = 'managed-maas'), '') ELSE '' END;", check=False)
    if probe.returncode != 0 or probe.stdout.decode().strip() not in legacy_urls:
        return
    binding = hashlib.sha256(f"{issuer}\x00{cp_url}\x00{gw_url}".encode("utf-8")).hexdigest()
    esc_gw, esc_binding = gw_url.replace("'", "''"), binding.replace("'", "''")
    sql = (
        f"\\set gw_url '{esc_gw}'\n\\set binding '{esc_binding}'\n"
        "BEGIN;\n"
        "UPDATE llm_gateways SET base_url = :'gw_url', revision = revision + 1 WHERE id = 'managed-maas';\n"
        "DELETE FROM platform_llm_credentials WHERE gateway_id = 'managed-maas' AND revision = COALESCE((SELECT credential_revision FROM maas_integration_selection WHERE id), 0);\n"
        "DELETE FROM user_llm_credentials u USING maas_integration_accounts a WHERE u.gateway_id = 'managed-maas' AND u.user_id::text = a.user_id AND u.revision = a.credential_revision;\n"
        "UPDATE maas_integration_selection SET binding = :'binding', ready = false, credential_revision = 0, last_error = '' WHERE id AND selected;\n"
        "UPDATE maas_integration_accounts SET state = 'pending', credential_revision = 0, last_error = '' WHERE state <> 'suspended';\n"
        "COMMIT;\n"
    )
    kubectl("exec", "-i", "fusion-postgresql-0", "--", "psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "fusion", "-d", "fusion", input_bytes=sql.encode("utf-8"), check=True)
    print(f"Migrated legacy managed-maas gateway endpoint to {gw_url} (binding={binding[:12]}...)")


def ensure_redis(merged, storage_class):
    use_existing = pvc_is_bound("data-fusion-maas-redis-0")
    svc = {
        "apiVersion": "v1",
        "kind": "Service",
        "metadata": {"name": "lyra-redis", "namespace": ns, "labels": {"app.kubernetes.io/name": "lyra-redis", "app.kubernetes.io/part-of": "fusion"}},
        "spec": {"clusterIP": "None", "selector": {"app.kubernetes.io/name": "lyra-redis"}, "ports": [{"name": "redis", "port": 6379, "targetPort": "redis"}]},
    }
    np = {
        "apiVersion": "networking.k8s.io/v1",
        "kind": "NetworkPolicy",
        "metadata": {"name": "lyra-redis", "namespace": ns},
        "spec": {
            "podSelector": {"matchLabels": {"app.kubernetes.io/name": "lyra-redis"}},
            "policyTypes": ["Ingress"],
            "ingress": [{"from": [{"podSelector": {"matchLabels": {"app.kubernetes.io/name": "ai-gateway"}}}], "ports": [{"protocol": "TCP", "port": 6379}]}],
        },
    }
    pod_spec = {
        "automountServiceAccountToken": False,
        "enableServiceLinks": False,
        "securityContext": {"fsGroup": 999, "fsGroupChangePolicy": "OnRootMismatch", "runAsNonRoot": True, "runAsUser": 999, "runAsGroup": 999},
        "containers": [{
            "name": "redis",
            "image": resolve_redis_image(merged),
            "imagePullPolicy": "IfNotPresent",
            "command": ["sh", "-ec"],
            "args": ['exec redis-server --appendonly yes --dir /data --requirepass "$REDIS_PASSWORD"'],
            "env": [
                {"name": "REDIS_PASSWORD", "valueFrom": {"secretKeyRef": {"name": "lyra-redis", "key": "redis-password"}}},
                {"name": "REDISCLI_AUTH", "valueFrom": {"secretKeyRef": {"name": "lyra-redis", "key": "redis-password"}}},
            ],
            "ports": [{"name": "redis", "containerPort": 6379}],
            "startupProbe": {"exec": {"command": ["redis-cli", "ping"]}, "periodSeconds": 2, "failureThreshold": 30},
            "readinessProbe": {"exec": {"command": ["redis-cli", "ping"]}, "periodSeconds": 5, "timeoutSeconds": 3},
            "livenessProbe": {"exec": {"command": ["redis-cli", "ping"]}, "periodSeconds": 15, "timeoutSeconds": 3},
            "resources": {"requests": {"cpu": "50m", "memory": "64Mi"}, "limits": {"cpu": "2", "memory": "4Gi"}},
            "securityContext": {"allowPrivilegeEscalation": False, "capabilities": {"drop": ["ALL"]}, "readOnlyRootFilesystem": True},
            "volumeMounts": [{"name": "data", "mountPath": "/data"}],
        }],
    }
    sts_spec = {
        "serviceName": "lyra-redis",
        "replicas": 1,
        "persistentVolumeClaimRetentionPolicy": {"whenDeleted": "Retain", "whenScaled": "Retain"},
        "selector": {"matchLabels": {"app.kubernetes.io/name": "lyra-redis"}},
        "template": {"metadata": {"labels": {"app.kubernetes.io/name": "lyra-redis", "app.kubernetes.io/part-of": "fusion"}}, "spec": pod_spec},
    }
    if use_existing:
        pod_spec["volumes"] = [{"name": "data", "persistentVolumeClaim": {"claimName": "data-fusion-maas-redis-0"}}]
    else:
        pvc_spec = {"accessModes": ["ReadWriteOnce"], "resources": {"requests": {"storage": "1Gi"}}}
        if storage_class:
            pvc_spec["storageClassName"] = storage_class
        sts_spec["volumeClaimTemplates"] = [{"metadata": {"name": "data"}, "spec": pvc_spec}]
    sts = {"apiVersion": "apps/v1", "kind": "StatefulSet", "metadata": {"name": "lyra-redis", "namespace": ns, "labels": {"app.kubernetes.io/name": "lyra-redis", "app.kubernetes.io/part-of": "fusion"}}, "spec": sts_spec}
    for obj in (svc, sts, np):
        apply_obj(obj)
    kubectl("rollout", "status", "statefulset/lyra-redis", "--timeout=180s", check=True)


merged = load_values(val_files)
if phase == "pre-secrets":
    _, console_url, _, _, _, _, _, _ = extract_bridge_config(merged)
    rt, pg_pass, rd_pass, int_tok, oidc_sec = resolve_secrets(merged)
    enc_pw = urllib.parse.quote(pg_pass, safe="")
    dsn = f"postgres://ai_gateway:{enc_pw}@fusion-postgresql:5432/ai_gateway?sslmode=disable"
    clients_json = json.dumps([{"client_id": "maas", "client_secret": oidc_sec, "redirect_uris": [f"{console_url}/api/v1/auth/oidc/callback"]}])
    for s in (
        make_secret("lyra-runtime", rt),
        make_secret("lyra-database", {"database-url": dsn, "postgres-password": pg_pass}),
        make_secret("lyra-redis", {"redis-password": rd_pass}),
        make_secret("fusion-maas-integration", {"integration-token": int_tok}),
        make_secret("lyra-oidc-client", {"client-secret": oidc_sec}),
        make_secret("fusion-maas-oidc-clients", {"clients-json": clients_json}),
    ):
        apply_obj(s)
    print(f"Lyra bridge secrets ensured (context={ctx} namespace={ns})")
elif phase == "check":
    reports_claim = "fusion-maas-reports" if pvc_is_bound("fusion-maas-reports") else ""
    run_helm(build_lyra_values(merged, "upgrade", svc_exists("fusion-greptimedb"), reports_claim), dry_run=True)
elif phase == "install":
    _, _, _, _, storage_class, _, _, _ = extract_bridge_config(merged)
    db_data = read_secret_data("lyra-database")
    pg_pass = db_data.get("postgres-password")
    if not pg_pass:
        raise SystemExit("deploy-lyra-bridge: missing lyra-database secret; run --phase pre-secrets first")
    mode = ensure_postgres_and_detect_mode(pg_pass)
    migrate_legacy_managed_maas(merged)
    ensure_redis(merged, storage_class)
    recover_pending_lyra_release()
    reports_claim = "fusion-maas-reports" if pvc_is_bound("fusion-maas-reports") else ""
    run_helm(build_lyra_values(merged, mode, svc_exists("fusion-greptimedb"), reports_claim), dry_run=False)
PY
