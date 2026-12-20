#!/usr/bin/env bash
# Deterministic single-command minikube-ubuntu release & live upgrade pipeline.
# Builds linux/amd64 artifacts from a clean detached git worktree, imports them
# incrementally into containerd, updates application-images.json atomically,
# runs deploy-local.sh --check then live upgrade (no backups), cleans up all
# temporary state via trap, and optionally runs post-deploy-probe.py.
set -euo pipefail

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
project_root=$(CDPATH= cd -- "$script_dir/../.." && pwd)

commit=
kube_context=${FUSION_KUBE_CONTEXT:-minikube-ubuntu}
namespace=${FUSION_HELM_NAMESPACE:-fusion}
config_dir=${FUSION_MINIKUBE_CONFIG_DIR:-$HOME/.config/fusion/minikube-ubuntu}
public_url=${FUSION_PUBLIC_URL:-https://harness.dev.skymythos.ai}
skip_probe=0
check_only=0

usage() {
  cat <<'EOF'
Usage: deploy/tools/release-minikube.sh [options]

Options:
  --commit <sha>        Git commit to build (default: HEAD in repo)
  --context <ctx>       Kubernetes context (default: minikube-ubuntu)
  --namespace <ns>      Kubernetes namespace (default: fusion)
  --config-dir <dir>    Installation config directory (default: ~/.config/fusion/minikube-ubuntu)
  --public-url <url>    Public HTTPS URL for post-deploy probe (default: https://harness.dev.skymythos.ai)
  --skip-probe          Skip post-deploy-probe.py after upgrade
  --check-only          Validate parameters, toolchain tags, and config layout without modifying cluster
  -h, --help            Show help and exit
EOF
}

fail() {
  echo "release-minikube: $*" >&2
  exit 2
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --commit) [ "$#" -ge 2 ] || fail "$1 requires a value"; commit=$2; shift 2 ;;
    --context) [ "$#" -ge 2 ] || fail "$1 requires a value"; kube_context=$2; shift 2 ;;
    --namespace) [ "$#" -ge 2 ] || fail "$1 requires a value"; namespace=$2; shift 2 ;;
    --config-dir) [ "$#" -ge 2 ] || fail "$1 requires a value"; config_dir=$2; shift 2 ;;
    --public-url) [ "$#" -ge 2 ] || fail "$1 requires a value"; public_url=$2; shift 2 ;;
    --skip-probe) skip_probe=1; shift ;;
    --check-only) check_only=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) fail "unknown option: $1" ;;
  esac
done

for tool in git docker kubectl helm jq python3 pnpm go; do
  command -v "$tool" >/dev/null 2>&1 || fail "missing required tool: $tool"
done

commit=${commit:-$(git -C "$project_root" rev-parse HEAD)}
tag="local-${commit:0:9}-$(date -u +%Y%m%d%H%M%S)"
import_pod="fusion-release-${commit:0:9}-import"

site_values="$config_dir/site.private.json"
comp_values="$config_dir/component-images.json"
app_values="$config_dir/application-images.json"
maas_secrets="$config_dir/maas-secrets.private.json"
ca_cert="$config_dir/tls/ca.crt"
import_script="$config_dir/scripts/import-images.py"
import_template="$config_dir/scripts/import-pod.template.json"

for req in "$site_values" "$comp_values" "$app_values" "$maas_secrets" "$ca_cert" "$import_script" "$import_template"; do
  [ -r "$req" ] || fail "missing readable required file: $req"
done

tc_tag=$("$project_root/deploy/images/build-release.sh" toolchain-tag --platform linux/amd64)
toolchain_image="fusion-toolchain:$tc_tag"

assert_no_backups() {
  if [ -d "$config_dir/deployments" ] || find "$config_dir" -maxdepth 2 \( -name '*.dump' -o -name '*-before.*' \) | grep -q .; then
    fail "unexpected backup files found under $config_dir"
  fi
}

update_app_images_json() {
  target_file=$1
  cp_ref=$2
  rt_ref=$3
  mcp_ref=$4
  tmp_app=$(mktemp "${TMPDIR:-/tmp}/app-images-XXXXXX.json")
  chmod 0600 "$tmp_app"
  jq \
    --arg cp "$cp_ref" \
    --arg rt "$rt_ref" \
    --arg mcp "$mcp_ref" \
    '.images.controlPlane = $cp
     | .images.runtime = $rt
     | .images.developmentEnvironment = $rt
     | .mcpGateway.image = $mcp
     | .controlPlane.workspaceSource.runnerImages = ((.controlPlane.workspaceSource.runnerImages // []) + [$rt] | unique)' \
    "$target_file" > "$tmp_app"
  mv "$tmp_app" "$target_file"
  chmod 0600 "$target_file"
}

if [ "$check_only" = 1 ]; then
  assert_no_backups
  jq empty "$site_values" "$comp_values" "$app_values" "$maas_secrets" "$import_template"
  printf 'release-minikube CHECK_OK commit=%s tag=%s toolchain=%s context=%s namespace=%s\n' \
    "$commit" "$tag" "$toolchain_image" "$kube_context" "$namespace"
  exit 0
fi

build_wt=$(mktemp -d "${TMPDIR:-/tmp}/fusion-build-XXXXXX")
tmp_import=$(mktemp -d "${TMPDIR:-/tmp}/fusion-import-XXXXXX")
tmp_maas=$(mktemp "${TMPDIR:-/tmp}/maas-XXXXXX.json")
chmod 0600 "$tmp_maas"

cleanup() {
  kubectl --context "$kube_context" -n "$namespace" delete pod "$import_pod" --ignore-not-found --wait=false >/dev/null 2>&1 || true
  rm -f "$tmp_maas"
  rm -rf "$tmp_import"
  git -C "$project_root" worktree remove --force "$build_wt" >/dev/null 2>&1 || rm -rf "$build_wt"
}
trap cleanup EXIT HUP INT TERM

git -C "$project_root" worktree add --detach "$build_wt" "$commit"

eval "$("$build_wt/deploy/images/build-network.sh" env)"
export FUSION_IMAGES_AUTO_MIRRORS=0

overlay_dir="$build_wt/deploy/images/.local-overlay/$commit"
mkdir -p "$overlay_dir"

pnpm --dir "$build_wt/components/console/web" install --frozen-lockfile --offline || pnpm --dir "$build_wt/components/console/web" install --frozen-lockfile
pnpm --dir "$build_wt/components/console/web" build
rm -rf "$overlay_dir/web-dist"
cp -R "$build_wt/components/console/web/dist" "$overlay_dir/web-dist"

(cd "$build_wt/components/control-plane" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-control-plane" ./cmd/control-plane)
(cd "$build_wt/components/control-plane" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-agent-bot" ./cmd/agent-bot-server)
(cd "$build_wt/components/control-plane" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-agent-bot-smoke" ./cmd/agent-bot-smoke)
(cd "$build_wt/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-harness" ./cmd/fusion-harness)
(cd "$build_wt/components/sandbox-gateway" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-sandbox-gateway" ./cmd/sandbox-gateway)
(cd "$build_wt/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-agent-bridge" ./cmd/agent-bridge)
(cd "$build_wt/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-ide-host" ./cmd/ide-host)
(cd "$build_wt/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-acp-stdio-shim" ./cmd/acp-stdio-shim)
(cd "$build_wt/components/helpers" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-capability-materializer" ./capability-materializer/cmd/capability-materializer)
(cd "$build_wt/components/helpers" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/fusion-mcp-proxy" ./mcp-proxy/cmd/mcp-proxy)
(cd "$build_wt/components/agent-runner" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$overlay_dir/skymythos" ./cmd/skymythos)

"$build_wt/deploy/images/check-runtime-base-image.sh" "$toolchain_image" toolchain "$tc_tag"

"$build_wt/deploy/images/build-with-network.sh" --platform linux/amd64 \
  --build-arg FUSION_ARTIFACTS=local-artifacts \
  --build-arg FUSION_SOURCE_COMMIT="$commit" \
  --target control-plane -t "fusion-control-plane:$tag" "$build_wt"

"$build_wt/deploy/images/build-with-network.sh" --platform linux/amd64 \
  --build-arg FUSION_ARTIFACTS=local-artifacts \
  --build-arg FUSION_RUNTIME_ARTIFACTS=local-artifacts \
  --build-arg FUSION_SOURCE_COMMIT="$commit" \
  --build-arg "FUSION_TOOLCHAIN_IMAGE=$toolchain_image" \
  --target runtime -t "fusion-runtime:$tag" "$build_wt"

"$build_wt/deploy/images/check-runtime-base-image.sh" "fusion-runtime:$tag" runtime "$tc_tag"

"$build_wt/deploy/images/build-with-network.sh" --platform linux/amd64 \
  -f "$build_wt/components/mcp-gateway/Dockerfile" \
  --label "io.fusion.source-commit=$commit" \
  --label "org.opencontainers.image.revision=$commit" \
  --label "io.fusion.image-role=mcp-gateway" \
  -t "fusion-mcp-gateway:$tag" "$build_wt"

cp "$import_script" "$tmp_import/import-images.py"
node_name=$(kubectl --context "$kube_context" get nodes -o jsonpath='{.items[0].metadata.name}')
cur_cp_image=$(jq -r '.images.controlPlane' "$app_values")

jq -n --arg commit "$commit" --arg tag "$tag" --arg ctx "$kube_context" --arg ns "$namespace" --arg pod "$import_pod" \
  '{commit: $commit, tag: $tag, context: $ctx, namespace: $ns, importPod: $pod}' > "$tmp_import/paths.json"
jq --arg pod "$import_pod" --arg node "$node_name" --arg img "$cur_cp_image" \
  '.metadata.name = $pod | .spec.nodeName = $node | .spec.containers[0].image = $img' \
  "$import_template" > "$tmp_import/import-pod.json"

kubectl --context "$kube_context" -n "$namespace" delete pod "$import_pod" --ignore-not-found --wait=true
kubectl --context "$kube_context" -n "$namespace" apply -f "$tmp_import/import-pod.json"
kubectl --context "$kube_context" -n "$namespace" wait --for=condition=Ready "pod/$import_pod" --timeout=180s

python3 "$tmp_import/import-images.py" controlPlane runtime mcpGateway

cp_ref=$(jq -r '.images.controlPlane' "$tmp_import/image-references.json")
rt_ref=$(jq -r '.images.runtime' "$tmp_import/image-references.json")
mcp_ref=$(jq -r '.images.mcpGateway' "$tmp_import/image-references.json")

kubectl --context "$kube_context" -n "$namespace" delete pod "$import_pod" --wait=true

update_app_images_json "$app_values" "$cp_ref" "$rt_ref" "$mcp_ref"
jq '{maas: {builtin: {secrets: .}}}' "$maas_secrets" > "$tmp_maas"

FUSION_KUBE_CONTEXT="$kube_context" FUSION_HELM_NAMESPACE="$namespace" \
  "$project_root/deploy/helm/deploy-local.sh" "$site_values" -f "$comp_values" -f "$app_values" -f "$tmp_maas" --check
FUSION_KUBE_CONTEXT="$kube_context" FUSION_HELM_NAMESPACE="$namespace" \
  "$project_root/deploy/helm/deploy-local.sh" "$site_values" -f "$comp_values" -f "$app_values" -f "$tmp_maas"

assert_no_backups

if [ "$skip_probe" != 1 ]; then
  python3 "$script_dir/post-deploy-probe.py" \
    --context "$kube_context" \
    --namespace "$namespace" \
    --public-url "$public_url" \
    --cacert "$ca_cert" \
    --control-plane-image "$cp_ref" \
    --mcp-gateway-image "$mcp_ref"
fi
