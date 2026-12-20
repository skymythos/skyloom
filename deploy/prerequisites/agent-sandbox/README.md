# Agent Sandbox 本地运行模式

该目录属于 Chart 之外的 Kubernetes 前置安装层；Go Adapter 实现位于 `components/sandbox/agent-sandbox`。安装脚本会装配 CRD、Controller、Runtime 与网络策略，因此不放入某个 Go Module。

本地当前默认目标为 `minikube-ubuntu`，使用 Agent Sandbox `v0.5.4` Controller 和节点默认普通 OCI runtime。`install-controller.sh` 安装固定摘要的 CRD/Controller 与 SIG Network reference NetworkPolicy 执行器，不修改托管节点 CRI；`smoke-runtime.sh` 会创建真实 Sandbox CR，确认 Controller 生成的 Pod Ready 且省略 `runtimeClassName`。存储与域名入口见 [Minikube 前置说明](../local-minikube.md)。

```sh
FUSION_KUBE_CONTEXT=minikube-ubuntu FUSION_SANDBOX_RUNTIME_CLASS=default \
  deploy/prerequisites/agent-sandbox/install-controller.sh
FUSION_KUBE_CONTEXT=minikube-ubuntu FUSION_SANDBOX_RUNTIME_CLASS=default \
  deploy/prerequisites/agent-sandbox/smoke-runtime.sh
```

OrbStack 当前虽然公开 `RuntimeClass/crun` 对象，但真实 Pod 会返回 `RuntimeHandler "crun" not supported`，因此本地普通运行时使用显式配置值 `default`；Fusion 会省略 Pod 的 `runtimeClassName`，而不是假定一个不可执行的 handler。

OrbStack 内置网络默认只接受 `NetworkPolicy` 对象而不执行规则。安装流程因此部署固定为 v1.1.1 OCI digest 的 Kubernetes SIG Network reference implementation；缺少它时，未授权的 Sandbox Egress smoke 会失败，部署不得标记完成。

## Agent Sandbox + gVisor（OrbStack Docker / Kind）

该目录创建一个独立的 KinD 集群 `kind-fusion-agent-sandbox`，在 OrbStack 的 Linux Docker 引擎内注册 `runsc`，并安装固定为 `v0.5.4` 的 Kubernetes SIG Apps Agent Sandbox Controller。它不会把 RuntimeClass 写进 OrbStack 内置 Kubernetes：内置节点若没有 `runsc` handler，创建同名 RuntimeClass 没有任何隔离效果。

Kind 默认 kindnet 不执行 NetworkPolicy。安装流程同时部署 Kubernetes SIG Network 的 `kube-network-policies` v1.1.1 reference implementation，镜像固定为多架构 OCI index digest，使 Fusion Task 的 Ingress/Egress 策略在本地真实生效；只创建 NetworkPolicy 对象不算验收。

`install.sh` 只会创建或启动既有的 `fusion-local-registry`，不会删除它；随后把 KinD 节点 containerd 的 `localhost:5000` mirror 指向该 registry。使用 `deploy/images/build-local.sh` 构建并导入本地镜像后，Helm 可以从该 registry 拉取。

运行：

```sh
deploy/prerequisites/agent-sandbox/install.sh
deploy/prerequisites/agent-sandbox/smoke.sh
deploy/prerequisites/agent-sandbox/smoke-network-policy.sh
```

安装脚本固定 Agent Sandbox `v0.5.4` release manifest 的 SHA-256，也固定 gVisor `20260803.0` 的 release URL、Linux `aarch64`/`x86_64` archive SHA-512。二进制只缓存至用户的 XDG cache，不进入仓库，也不生成或存储 Secret。smoke 创建真正的 `agents.x-k8s.io/v1beta1 Sandbox`，等待其控制器创建的 Pod，就绪后同时断言 Pod 的 `runtimeClassName: gvisor` 与 node containerd 的 `runsc` shim 元数据。

`smoke-network-policy.sh` 要在 Fusion Helm 安装后运行。它创建带 Task label、使用所选 runtime 的临时 Pod，证明到 Control Plane 代理路径可达、到未列入规则的 Kubernetes API TCP 端点被拒绝，并自动删除探针。

需要显式使用 Kind + gVisor 时：

```sh
FUSION_KUBE_CONTEXT=kind-fusion-agent-sandbox \
FUSION_SANDBOX_RUNTIME_CLASS=gvisor \
  make deploy-local
```

显式清理 smoke 资源：

```sh
kubectl --context kind-fusion-agent-sandbox delete -f deploy/prerequisites/agent-sandbox/smoke-sandbox.yaml
```
