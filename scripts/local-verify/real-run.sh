#!/usr/bin/env bash
# 在云端 Ubuntu VM（无 Docker、无 systemd、无线上凭据）上准备“真实执行 Flow Run”的最小环境，并跑通每日简报。
# 幂等：已存在的 Docker / kind 集群 / 镜像会复用。全部本地：假 LLM（fake_llm.py）+ 模拟数据源和频道（brief_server.py）+ 假飞书（fake_lark.py）。
# 用法：real-run.sh [setup|build|deploy|fake-llm|brief-e2e|all]   默认 all
set -euo pipefail

root=$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)
e2e="$root/tests/e2e/agents/agents_e2e"
export FUSION_KUBE_CONTEXT=kind-fusion

step_docker() {
  command -v docker >/dev/null || { curl -fsSL https://get.docker.com | sudo sh; }
  if ! docker info >/dev/null 2>&1; then
    pgrep dockerd >/dev/null || { sudo nohup dockerd >/tmp/dockerd.log 2>&1 & }
    for _ in $(seq 30); do [ -S /var/run/docker.sock ] && break; sleep 1; done
    sudo chmod 666 /var/run/docker.sock
  fi
  # dockerd 同时写 iptables-legacy 和 nft：legacy 的 FORWARD 默认 DROP 会丢掉 kind 网桥的出站流量（节点无法拉镜像）。
  command -v iptables-legacy >/dev/null && sudo iptables-legacy -P FORWARD ACCEPT || true
}

step_tools() {
  if ! command -v kind >/dev/null; then
    sudo curl -fsSLo /usr/local/bin/kind https://kind.sigs.k8s.io/dl/v0.27.0/kind-linux-amd64 && sudo chmod +x /usr/local/bin/kind
  fi
  if ! command -v kubectl >/dev/null; then
    v=$(curl -fsSL https://dl.k8s.io/release/stable.txt)
    sudo curl -fsSLo /usr/local/bin/kubectl "https://dl.k8s.io/release/$v/bin/linux/amd64/kubectl" && sudo chmod +x /usr/local/bin/kubectl
  fi
  command -v helm >/dev/null || curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | sudo bash
  command -v jq >/dev/null || sudo apt-get install -y jq
}

step_cluster() {
  if ! kind get clusters 2>/dev/null | grep -qx fusion; then
    kind create cluster --name fusion --wait 120s --config - <<'EOF'
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
containerdConfigPatches:
  - |-
    [plugins."io.containerd.grpc.v1.cri".registry]
      config_path = "/etc/containerd/certs.d"
EOF
  fi
  # 只把 kind-fusion 上下文合并进现有 kubeconfig，不覆盖其他上下文；之后的 kubectl 都显式指定上下文。
  kind export kubeconfig --name fusion
  # 本机没有 xt_statistic：kube-proxy 对多端点 Service 的规则写入失败，DNS 不通。CoreDNS 只留 1 个副本。
  kubectl --context "$FUSION_KUBE_CONTEXT" -n kube-system scale deploy/coredns --replicas=1
  kubectl --context "$FUSION_KUBE_CONTEXT" apply -f - <<'EOF'
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: local-path}
provisioner: rancher.io/local-path
reclaimPolicy: Delete
volumeBindingMode: WaitForFirstConsumer
EOF
  docker inspect fusion-local-registry >/dev/null 2>&1 \
    || docker run -d --restart unless-stopped --name fusion-local-registry -p 127.0.0.1:5001:5000 --network kind registry:3 >/dev/null
  docker network connect kind fusion-local-registry 2>/dev/null || true
  for node in $(kind get nodes --name fusion); do
    docker exec "$node" mkdir -p /etc/containerd/certs.d/localhost:5001
    printf 'server = "http://fusion-local-registry:5000"\n[host."http://fusion-local-registry:5000"]\n  capabilities = ["pull", "resolve"]\n' \
      | docker exec -i "$node" tee /etc/containerd/certs.d/localhost:5001/hosts.toml >/dev/null
  done
  if ! kubectl --context "$FUSION_KUBE_CONTEXT" get crd sandboxes.agents.x-k8s.io >/dev/null 2>&1; then
    (cd "$root" && deploy/prerequisites/agent-sandbox/install-controller.sh) || true
  fi
  # kube-network-policies 在本机内核上同步 nft 规则失败并 fail-closed，丢掉全部 Pod 流量；本环境不验证网络隔离，删除它。
  kubectl --context "$FUSION_KUBE_CONTEXT" delete -f "$root/deploy/prerequisites/agent-sandbox/network-policy-controller.yaml" --ignore-not-found
  kubectl --context "$FUSION_KUBE_CONTEXT" -n agent-sandbox-system rollout status deploy/agent-sandbox-controller --timeout=180s
}

step_build() {
  docker image inspect fusion-control-plane:local >/dev/null 2>&1 && docker image inspect fusion-runtime:local >/dev/null 2>&1 && return
  (cd "$root" && deploy/images/build-local.sh)
}

step_deploy() {
  mkdir -p ~/Downloads
  [ -s ~/.config/fusion/llm-api-key ] || printf 'sk-fake-local-only' > ~/.config/fusion/llm-api-key
  (cd "$root" && ./tests/e2e/agents/deploy-agents-e2e.sh)
}

step_fake_llm() { python3 "$e2e/use_fake_llm.py"; }
step_brief_e2e() { (cd "$e2e" && python3 run.py daily-brief); }

case "${1:-all}" in
  setup) step_docker; step_tools; step_cluster ;;
  build) step_build ;;
  deploy) step_deploy ;;
  fake-llm) step_fake_llm ;;
  brief-e2e) step_brief_e2e ;;
  all)
    step_docker; step_tools; step_cluster; step_build; step_deploy; step_fake_llm; step_brief_e2e
    ;;
  *) echo "usage: $0 [setup|build|deploy|fake-llm|brief-e2e|all]" >&2; exit 2 ;;
esac
