#!/usr/bin/env sh
# 只读核对已部署控制面是否向 Skill 能力物化器传入可复现镜像。
set -eu

usage() {
  cat >&2 <<'EOF'
用法：check-capability-materializer-deployment.sh --context KUBE_CONTEXT [--namespace NAMESPACE] [--release NAME] [--deployment NAME]

只读取一个 Deployment 及其 Pods，绝不读取 Secret、不会创建、更新或重启 Kubernetes 资源。
检查 control-plane 容器镜像及唯一的 -capability-materializer-image 参数均为非空、
digest 固定的 OCI 镜像，并检查 Helm release 注解及所有 Ready Pod 的实际参数和镜像。
默认 namespace、release、Deployment 分别为 fusion、fusion、fusion-control-plane。
通过本检查仅证明已部署配置可支持 Skill 物化，不证明 Task、对象存储或业务 E2E 成功。
EOF
}

kube_context=''
namespace='fusion'
release='fusion'
deployment='fusion-control-plane'

while [ "$#" -gt 0 ]; do
  case "$1" in
    --context)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      kube_context=$2
      shift 2
      ;;
    --namespace)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      namespace=$2
      shift 2
      ;;
    --release)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      release=$2
      shift 2
      ;;
    --deployment)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      deployment=$2
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      usage
      exit 2
      ;;
  esac
done

[ -n "$kube_context" ] || { echo '必须显式指定 --context。' >&2; usage; exit 2; }
command -v kubectl >/dev/null 2>&1 || { echo '缺少 kubectl。' >&2; exit 2; }
command -v jq >/dev/null 2>&1 || { echo '缺少 jq。' >&2; exit 2; }

deployment_json=$(kubectl --context "$kube_context" -n "$namespace" get deployment "$deployment" -o json)
actual_release=$(printf '%s' "$deployment_json" | jq -r '.metadata.annotations["meta.helm.sh/release-name"] // empty')
[ "$actual_release" = "$release" ] || {
  echo "Deployment $namespace/$deployment 的 Helm release 注解为 ${actual_release:-<empty>}，期望 $release。" >&2
  exit 1
}
control_plane_count=$(printf '%s' "$deployment_json" | jq '[.spec.template.spec.containers[] | select(.name == "control-plane")] | length')
[ "$control_plane_count" = '1' ] || {
  echo "Deployment $namespace/$deployment 的 control-plane 容器数量为 $control_plane_count，期望恰好 1 个。" >&2
  exit 1
}
control_plane_image=$(printf '%s' "$deployment_json" | jq -r '.spec.template.spec.containers[] | select(.name == "control-plane") | .image')
materializer_args=$(printf '%s' "$deployment_json" | jq -r '.spec.template.spec.containers[] | select(.name == "control-plane") | (.args // [])[] | select(test("^-{1,2}capability-materializer-image(=|$)"))')
materializer_arg_count=$(printf '%s\n' "$materializer_args" | sed '/^$/d' | wc -l | tr -d ' ')

[ "$materializer_arg_count" = '1' ] || {
  echo "Deployment $namespace/$deployment 的 -capability-materializer-image 参数数量为 $materializer_arg_count，期望恰好 1 个。" >&2
  exit 1
}
materializer_image=${materializer_args#*=}

is_digest_pinned() {
  printf '%s\n' "$1" | grep -Eq '^[^[:space:]]+@sha256:[a-f0-9]{64}$'
}

[ -n "$control_plane_image" ] && is_digest_pinned "$control_plane_image" || {
  echo "Deployment $namespace/$deployment 的 control-plane 镜像不是非空 digest 固定镜像。" >&2
  exit 1
}
[ -n "$materializer_image" ] && is_digest_pinned "$materializer_image" || {
  echo "Deployment $namespace/$deployment 的 capability materializer 镜像不是非空 digest 固定镜像。" >&2
  exit 1
}

selector=$(printf '%s' "$deployment_json" | jq -r '.spec.selector.matchLabels | to_entries | map("\(.key)=\(.value)") | join(",")')
[ -n "$selector" ] || {
  echo "Deployment $namespace/$deployment 缺少 matchLabels selector。" >&2
  exit 1
}
deployment_args=$(printf '%s' "$deployment_json" | jq -c '.spec.template.spec.containers[] | select(.name == "control-plane") | (.args // [])')
pod_json=$(kubectl --context "$kube_context" -n "$namespace" get pods -l "$selector" -o json)
if ! printf '%s' "$pod_json" | jq -e --argjson deployment_args "$deployment_args" --arg deployment_image "$control_plane_image" '
  [.items[] | select(any(.status.conditions[]?; .type == "Ready" and .status == "True"))] as $ready
  | ($ready | length > 0)
    and all($ready[];
      ([.spec.containers[] | select(.name == "control-plane")] | length == 1)
      and (([.spec.containers[] | select(.name == "control-plane")][0].args // []) == $deployment_args)
      and ([.spec.containers[] | select(.name == "control-plane")][0].image == $deployment_image)
    )
' >/dev/null; then
  echo "Deployment $namespace/$deployment 没有 Ready Pod，或 Ready Pod 的 control-plane 参数/镜像与 Deployment 模板不一致。" >&2
  exit 1
fi

printf '配置检查通过：context=%s namespace=%s release=%s deployment=%s\n' "$kube_context" "$namespace" "$release" "$deployment"
printf 'control-plane image: %s\n' "$control_plane_image"
printf 'capability materializer image: %s\n' "$materializer_image"
printf '以上为 Deployment 配置证据；未执行 Skill Task、对象存储或业务 E2E。\n'
