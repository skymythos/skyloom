---
type: Technical Research
title: Agent Sandbox 与 gVisor 在 OrbStack ARM64 的部署调研
description: 记录 Agent Sandbox、共享 workload 与 gVisor 的调研和实证。
tags:
- agent-sandbox
- gvisor
- kubernetes
- orbstack
- arm64
status: stable
links:
- architecture-overview
- sandbox-local-dag-runtime
updated: 2026-11-27
evidence_count: 18
---

# Agent Sandbox 与 gVisor 在 OrbStack ARM64 的部署调研

## 结论

`kubernetes-sigs/agent-sandbox` 是 Kubernetes SIG Apps 下的 Sandbox CRD 与控制器，不是低层隔离运行时。它通过 `Sandbox` 创建一个稳定身份的 Pod；gVisor 是否真正隔离该 Pod，完全取决于节点 CRI 已注册 `runsc` handler，并且 Pod 明确声明 `runtimeClassName: gvisor`。因此仅安装 Agent Sandbox CRD/控制器，不会让 Fusion Task 获得 gVisor 隔离。[官方项目说明](https://github.com/kubernetes-sigs/agent-sandbox#readme)

OrbStack 内置 Kubernetes 实测为单节点 `linux/arm64`、Kubernetes `v1.34.8+orb1`、节点运行时 `docker://29.4.0`，且没有 `RuntimeClass/gvisor`。本次没有修改该受管节点，而是在 OrbStack Docker 上创建独立的 ARM64 Kind 集群 `fusion-agent-sandbox`，给 Kind containerd 注册 `runsc` 后安装 Agent Sandbox Controller。这条路径已经真实跑通，避免用一个没有 CRI handler 的同名 RuntimeClass 冒充隔离。

gVisor 官方支持 x86_64 和 ARM64，且要求 Linux `>= 4.14.77`，所以 ARM64 本身不是障碍；与 CubeSandbox 不同，它不要求 KVM、PVM、XFS 或 MicroVM Host。官方 Kubernetes 路径要求节点安装 `runsc` 与 `containerd-shim-runsc-v1`、将 `runsc` 注册为 CRI handler、重启 CRI 后创建 `RuntimeClass`。本地脚本固定 gVisor `20260803.0` 及 SHA-512，并从实际 Sandbox 容器的 containerd metadata 证明 `Runtime.Name=io.containerd.runsc.v1`。[gVisor 安装说明](https://gvisor.dev/docs/user_guide/install/)；[containerd 集成](https://gvisor.dev/docs/user_guide/containerd/quick_start/)

## 2026-08-12 实施结果

- `components/sandbox/agent-sandbox` 通过窄化的 Kubernetes REST 接口实现 `Create/Get/List/Bind/Delete`、Secret sealing 与终态保留标记；生命周期 Interface 位于 `libraries/sandbox-lifecycle`，Control Plane 只在组合根选择内置 Adapter。
- 个人开发机与群沙箱 Provider 保持 `agent-sandbox`（Task Flow 与 Automations 已统一收敛到标准 E2B，不再使用内置 `agent-sandbox`）。生产与可控节点默认 `-sandbox-runtime-class=gvisor`；OrbStack 内置 Kubernetes 本地开发显式使用 `-sandbox-runtime-class=default`，由 Adapter 省略 `runtimeClassName` 并走节点默认普通 OCI runtime。独立 `kubernetes` 选项已退役；历史直接 Pod 只恢复和排空，不作为故障回退。见 [Provider 收敛决定](adr/sandbox-provider-plugin-architecture.md#2026-09-29-kubernetes-provider-收敛)。
- `deploy/prerequisites/agent-sandbox/install.sh` 创建/复用 `kind-fusion-agent-sandbox`，固定 Agent Sandbox `v0.5.4` 与 gVisor `20260803.0`，配置 `fusion-local-registry` mirror，并拒绝替换 Kind 节点内非本方案管理的 runsc。
- 真实 smoke 已得到 `Sandbox Ready=True`、后端 Pod Ready、`runtimeClassName=gvisor`，以及 node containerd 的 `Runtime.Name=io.containerd.runsc.v1`。Fusion Control Plane 也已部署至同一集群并通过 `/healthz`。
- 尚未完成的不是 Provider、runsc 或网络策略基座，而是需要现有用户登录会话与有效 Gateway/Model 的真实 Agent Task。Kind 默认 kindnet 不执行 NetworkPolicy；本地安装因此加入固定 digest 的 [Kubernetes SIG Network reference implementation](https://github.com/kubernetes-sigs/kube-network-policies)，并用真实 gVisor Pod 证明 Control Plane 路径允许、未授权 Kubernetes API TCP 连接拒绝。

## 2026-08-14 OrbStack 最新 main 部署证据

- 最终代码提交 `f9a5e04cb3fc` 已从干净工作树重新构建并推送为 `localhost:5000/fusion-control-plane@sha256:51eda0af5d80bd214f92583ad2e490cf7b49f5b45848fc2de6f90de60c0b030b`；部署与本地 registry 回读的 RepoDigest 一致。
- Control Plane Deployment 的 Ready、Updated、Available 都为 1，新 Pod 为 Running、Ready 且 0 重启；Control Plane、`-runner-image` 与 `-capability-materializer-image` 固定到同一摘要。`http://fusion.localhost/healthz` 返回 `{"status":"ok"}`，线上 HTML 引用本次构建的 `index-CuVvSkvV.js` 与 `index-xh1iVpK-.css`。
- Agent Sandbox Controller `v0.5.4` 为 1/1 Ready。部署脚本创建真实 `agents.x-k8s.io/v1beta1 Sandbox/default-smoke`，其后端 Pod Ready；NetworkPolicy smoke 实际得到 Control Plane 允许与未授权 Kubernetes API TCP 连接拒绝，临时 Sandbox 已清理且全局残留为 0。
- 此次目标是 OrbStack 内置 Kubernetes，显式使用 `sandbox-runtime-class=default`。上述证据只证明 Agent Sandbox 生命周期与普通 OCI runtime、网络策略链路，不作为 gVisor 隔离证据；gVisor 仍以独立 `kind-fusion-agent-sandbox` 的 runsc metadata 证明为准。

## 默认多语言 Toolchain 基线

默认 Runner 镜像采用 Debian/glibc 基线，并在同一 digest 中冻结一组经过 ARM64 构建验证的工具链：Temurin JDK 17.0.19、21.0.11、25.0.3（无显式选择时使用 21）、Maven 3.9.11、Gradle 9.0.0、Go 1.26.5、Rust/Cargo 1.89.0、Python 3.13.15、Node.js 24.19.0、npm 11.17.0 与 pnpm 9.15.9。镜像构建会实际执行每个版本命令，失败则不产生 Runner；`/etc/fusion/toolchains.json` 保存 `javaVersions`、`javaHomes`、默认 Java 版本、其它工具版本与默认开源源。Task Snapshot 已冻结 Runner image digest，因此默认工具链随该 digest 可追溯，Runtime Profile 后续修改不改变现有 Task。

默认依赖源为 Maven Central、Gradle Services/Plugin Portal、Go Proxy/SumDB、crates.io、PyPI、npm Registry 及其必要的官方重定向主机。它们不是 unrestricted Internet：Sandbox NetworkPolicy 仍只允许 DNS 与 Control Plane 8080/8082，Runner 使用 Task-scoped CONNECT Token 经控制面代理访问固定 authority allow-list；任意其它 authority 返回拒绝。Go、Cargo、pip 与 npm 使用显式公共源环境，Maven/Gradle 使用 Task Runtime HOME 下权限 `0600` 的代理配置。代理密码不能放入 `JAVA_TOOL_OPTIONS`，因为 JVM 会在启动时打印该环境变量。

真实验收创建了 `agents.x-k8s.io/v1beta1 Sandbox/jdk-matrix-final`，不是绕过 Provider 的普通 Pod。后端 Pod 回读 `runtimeClassName=gvisor`，node containerd 回读 `Runtime.Name=io.containerd.runsc.v1`；在非 root、只读根文件系统和 Task 风格 `emptyDir` 下，JDK 17/21/25 分别编译出 class major 61/65/69，默认 Maven/Gradle 使用 JDK 21，并从 Maven Central 解析 `commons-lang3`。此前同一基线还验证了 Go `google/uuid`、Python `idna`、npm `is-number` 与 Cargo `serde` 索引。临时 Sandbox 完成后已删除。部署镜像固定为 `localhost:5000/fusion-control-plane@sha256:302b966d5c58c4a011a2e9b453bf1d1c2c9cdabb920503d1f9c9f2d666981b7e`，Control Plane 1/1 Ready、零重启，NetworkPolicy 正负路径通过。

这个切片解决“默认 gVisor Sandbox 开箱可编译并能从主流开源源下载依赖”，不等同于任意项目版本矩阵已经完成。仓库级 `.java-version`、`go.mod toolchain`、`rust-toolchain.toml`、`.python-version`、`.nvmrc` 和 Wrapper 解析到独立 `ToolchainLock`，以及多版本 materializer/cache，仍是后续 Preflight 能力；当前非默认版本应通过显式 Runner image revision 管理，不能由 Agent 在线选择 `latest`。

企业自定义不应等价于允许 Agent 在运行时执行任意安装脚本。推荐把管理面拆成三个不可变资源：企业 `Toolchain Catalog` 登记语言版本、平台、OCI 制品 digest、校验摘要与 `JAVA_HOME` 等激活信息；`Dependency Source Profile` 登记 Maven/NPM/PyPI/Go/Cargo 镜像地址、CA 与独立 Secret 引用；`Runner Profile` 只负责基础 Runner image、资源和 gVisor 策略。Task Preflight 根据管理员策略、仓库版本文件和 Wrapper 解析出精确 `ToolchainLock`，冻结进 Task Snapshot 后由非特权 materializer 装配只读工具链。企业可以禁用公共源、设置允许版本范围或批准自定义 Runner 镜像，但镜像必须固定 digest 并经过签名、SBOM/漏洞扫描和平台兼容检查；凭据只通过 Task-scoped Secret Lease 下发，不进入 Lock、Snapshot 或日志。当前代码只支持管理员通过全局 `SandboxRuntimeProfile.runnerImage` 替换整套 digest-pinned Runner，Catalog、Source Profile 与按 Task ToolchainLock 仍是待实现能力。

## 当前环境证据

以下命令是 2026-08-12 对 OrbStack **内置 Kubernetes** 的初始只读基线；它解释了为何另建 Kind，而不是最终交付状态：

```text
$ kubectl --context orbstack get nodes -o wide
orbstack  Ready  control-plane,master  ...  v1.34.8+orb1  ...  OrbStack  ...  docker://29.4.0

$ kubectl --context orbstack get node orbstack -o jsonpath='{.status.nodeInfo.architecture}'
arm64

$ kubectl --context orbstack get runtimeclass
crun, lunatic, nvidia, nvidia-experimental, slight, spin, wasmedge, wasmer, wasmtime, wws
# 没有 gvisor

$ kubectl --context orbstack get runtimeclass gvisor
Error from server (NotFound): runtimeclasses.node.k8s.io "gvisor" not found

$ docker info --format 'DefaultRuntime={{.DefaultRuntime}} Runtimes={{json .Runtimes}}'
DefaultRuntime=runc
# Runtimes 仅报告 runc / io.containerd.runc.v2，没有 runsc
```

已确认：Kubernetes `RuntimeClass` 是稳定 API；其 `handler` 必须和节点 CRI 的 runtime handler 对应，且可附带只调度到已安装该 runtime 节点的 `nodeSelector`、toleration 与 Pod 开销。[Kubernetes RuntimeClass](https://kubernetes.io/docs/concepts/containers/runtime-class/)

未验证：OrbStack 节点内是否可持久安装二进制、是否可编辑其 Docker/CRI 的 runtime 配置、其 `docker://` CRI 实现是否可向 kubelet 暴露自定义 `runsc` handler。这些是本机真实交付的阻塞条件，不应通过只创建同名 RuntimeClass 绕过。

## 官方 API 与 Fusion 映射

### 已确认的 CRD/API

Agent Sandbox `v0.5.4` 的核心 API 为命名空间级 `agents.x-k8s.io/v1beta1` `Sandbox`。`spec.podTemplate` 内嵌 Kubernetes `PodSpec`，所以包含 `runtimeClassName`、`initContainers`、多容器、`securityContext`、Secret `envFrom`、volume、资源与探针；`volumeClaimTemplates` 可以创建每 Sandbox 持久化 PVC；`operatingMode` 为 `Running|Suspended`；`lifecycle.shutdownTime` 与 `shutdownPolicy=Delete|Retain` 管理到期行为。服务创建是 opt-in：`spec.service: true` 才让控制器创建 headless Service，不能假定新 Sandbox 自动获得 Service。[核心类型源码](https://github.com/kubernetes-sigs/agent-sandbox/blob/v0.5.4/api/v1beta1/sandbox_types.go)；[v0.5.4 CRD](https://github.com/kubernetes-sigs/agent-sandbox/blob/v0.5.4/helm/crds/agents.x-k8s.io_sandboxes.yaml)

可选 Extensions CRD 为：

| API | 已确认作用 | Fusion 首次接入建议 |
| --- | --- | --- |
| `SandboxTemplate` | 固定可复用的 Pod Blueprint，并可由控制器管理 NetworkPolicy。默认安全策略为：Ingress 只允许 Sandbox Router，Egress 允许公网并阻止 RFC1918/metadata；自定义 policy 可覆盖。 | 将批准的 Fusion Runner digest、`runtimeClassName: gvisor`、init/materializer、SecurityContext、资源和精确 NetworkPolicy 固定在 Template。 |
| `SandboxWarmPool` | 对引用同一 Template 的 Sandbox 预热，供 Claim 快速领用。 | POC 不开 WarmPool，避免预热 Pod 继承或泄漏 Task 凭据；后续只能预热无 Task Secret、无 Repository 的空 Runner。 |
| `SandboxClaim` | 从 WarmPool 领用 Sandbox。Template 能限制 Claim 注入环境变量和 PVC 的范围。 | 只在无凭据、不可变 Template 预热模型完成审计后再使用。 |

上述 Extensions API 与其 NetworkPolicy/环境变量注入约束由[扩展类型源码](https://github.com/kubernetes-sigs/agent-sandbox/blob/v0.5.4/extensions/api/v1beta1/sandboxtemplate_types.go)定义。官方项目文档也明确控制器创建 Pod、RuntimeClass 决定低层 runtime；它本身不实现 kernel 隔离。[项目架构](https://github.com/kubernetes-sigs/agent-sandbox#architecture)

### 对现有 Fusion Kubernetes Adapter 的影响

这条路线比 CubeSandbox 更贴合当前 Provider：`components/sandbox/agent-sandbox/internal/kubeworkload` 统一生成包含 repository clone initContainer、capability materializer initContainer、runner、Local MCP sidecar、Remote MCP proxy sidecar、task Secret 和 `emptyDir` 的 Pod workload；Agent Sandbox Adapter 使用该内部 lowering 生成 `Sandbox.spec.podTemplate.spec`。因此不需要为了单 VM API 将 Local MCP 或最小接收者 Secret 降级。2026-09-30 已按用户要求删除旧直接 Pod 恢复与排空实现，不保留历史兼容。

但这仍是新的 Provider API，不是把现有 Pod manifest 改名：

1. 新 Adapter 应使用 Kubernetes dynamic/client-go 对 `sandboxes.agents.x-k8s.io/v1beta1` 创建、读取、列举、删除和观察 Ready/Finished Condition，并把 `Sandbox.status` 映射到 Fusion `sandbox.Provider`。
2. Task 私有 Secret、CapabilityLock、Pod 的 owner/finalizer、Service 是否需要、`shutdownTime` 与 Fusion retention 的精确对应必须有合同测试；不能依赖控制器的 suspend 等同于现有 Task 完成归档。
3. `SandboxTemplate` 是共享、可变的 Kubernetes 资源。Fusion Task 必须冻结 Template 名称、UID/资源版本与 Runner image digest；若用 Claim/WarmPool，Claim 绝不能注入 Git/LLM/MCP 明文凭据。
4. 现有 `fusion-sandbox-runner-ingress` NetworkPolicy 需和 Template 管理的 NetworkPolicy 做唯一所有者设计。两个默认拒绝策略会求交集，若未显式允许 Control Plane、Git CONNECT、LLM Gateway、知识 API、DNS 与必要 MCP 流量，Runner 会 Ready 失败。

上述映射已经由 `components/sandbox/agent-sandbox` 实现，并通过 fake Kubernetes API 合同测试及真实 Agent Sandbox CR/runsc smoke 验证。Extensions、Template UID 冻结与 WarmPool 仍未启用。

## OrbStack Docker 承载 Kind 的本地目标路径

当前 OrbStack 内置 Kubernetes 节点的 Docker CRI 没有 `runsc` handler，不能直接在该节点创建 `RuntimeClass/gvisor` 后期待生效。对于本机验证，改用 **OrbStack Docker 中的 Linux/ARM64 Kind 节点**：把 Linux/ARM64 的 gVisor 完整发行目录挂载到 Kind node 容器，使用 Kind 的 `containerdConfigPatches` 注册 `runsc`。这是 Agent Sandbox 官方 Kind 示例采用的集成模型；其示例挂载 `runsc` 与 `containerd-shim-runsc-v1` 并在 Kind 的 containerd 注册 `io.containerd.runsc.v1`。[官方示例源码](https://github.com/kubernetes-sigs/agent-sandbox/blob/v0.5.4/examples/quickstart/gvisor.md)

**已确认：** gVisor 官方发行包目前还要求 `runsc` 旁的 `gvisor-bin/` sidecar 目录。因而本地 Kind 应挂载完整 `gvisor-bin`，不能只复用 Agent Sandbox 示例中较早的两个单文件挂载形式。[gVisor 安装说明](https://gvisor.dev/docs/user_guide/install/#install-latest-release)

**已验证：** OrbStack Docker 允许 Kind node 执行该 ARM64 `runsc` 布局；验收不是只看 CRD，而是创建真实 Sandbox，并从 node containerd 回读该容器使用 `io.containerd.runsc.v1`。

### Kind + gVisor 的可执行 POC 步骤

以下命令不在当前 Fusion 部署上执行；它们创建独立 Kind 集群，避免修改正在运行的 `kubectl --context orbstack` 集群。所有 tag/digest 都应在执行前固定。

```bash
# 1. 在 OrbStack Docker 中准备 Linux/ARM64 gVisor bundle。
# Mac 主机不执行此 Linux binary；它将被挂载到 Linux Kind node 内执行。
export GV_DATE="<reviewed-YYYYMMDD>"
export GV_ARCH="aarch64"
export GV_DIR="$PWD/.local/gvisor-$GV_DATE-$GV_ARCH"
mkdir -p "$GV_DIR"
docker run --rm --platform linux/arm64 \
  -v "$GV_DIR:/out" -w /out alpine:3.21 sh -ec '
    apk add --no-cache wget coreutils;
    url="https://storage.googleapis.com/gvisor/releases/release/'"$GV_DATE"'/'"$GV_ARCH"'";
    wget "$url/gvisor.tar.bz2" "$url/gvisor.tar.bz2.sha512";
    sha512sum -c gvisor.tar.bz2.sha512;
    tar -xjf gvisor.tar.bz2;
    test -x runsc && test -x containerd-shim-runsc-v1 && test -d gvisor-bin
  '

# 2. 选择明确支持 linux/arm64 的 Kind node image；先检查 manifest。
export KIND_NODE_IMAGE="kindest/node:<reviewed-tag>"
docker buildx imagetools inspect "$KIND_NODE_IMAGE"

# 3. 创建隔离的 Kind 集群。完整挂载 bundle 保证 runsc 能找到 gvisor-bin/。
cat > kind-gvisor.yaml <<EOF
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
  image: ${KIND_NODE_IMAGE}
  extraMounts:
  - hostPath: ${GV_DIR}/runsc
    containerPath: /usr/local/bin/runsc
  - hostPath: ${GV_DIR}/containerd-shim-runsc-v1
    containerPath: /usr/local/bin/containerd-shim-runsc-v1
  - hostPath: ${GV_DIR}/gvisor-bin
    containerPath: /usr/local/bin/gvisor-bin
containerdConfigPatches:
- |-
  [plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runsc]
    runtime_type = "io.containerd.runsc.v1"
EOF
kind create cluster --name fusion-gvisor --config kind-gvisor.yaml

# 4. RuntimeClass 与最小运行时证明。
kubectl --context kind-fusion-gvisor apply -f - <<'EOF'
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: gvisor
handler: runsc
EOF
kubectl --context kind-fusion-gvisor apply -f - <<'EOF'
apiVersion: v1
kind: Pod
metadata: {name: runsc-smoke}
spec:
  runtimeClassName: gvisor
  restartPolicy: Never
  containers:
  - name: smoke
    image: busybox:1.37
    command: ["sh", "-c", "uname -m; dmesg | head -5"]
EOF
kubectl --context kind-fusion-gvisor wait --for=jsonpath='{.status.phase}'=Succeeded pod/runsc-smoke --timeout=90s
kubectl --context kind-fusion-gvisor logs runsc-smoke
```

若第 4 步出现 `RuntimeHandler "runsc" not supported`，说明问题在 Kind node 的 containerd/挂载，而非 Agent Sandbox CRD；应收集 `docker exec fusion-gvisor-control-plane crictl info`、`containerd config dump` 与 node container 日志后再继续。gVisor 官方 FAQ 将此错误定义为 Kubernetes CRI 没有配置对应 handler。[FAQ](https://gvisor.dev/docs/user_guide/faq/#im-getting-an-error-like-runtimehandler-runsc-not-supported)

通过 `runsc-smoke` 后再执行本页的 Agent Sandbox `v0.5.4` 安装与 Fusion Template POC；本地目标的交付证据应同时包含 Kind 运行时证明、Agent Sandbox controller/CRD Ready、Sandbox Ready、Runner HTTP/WS、NetworkPolicy 拒绝与允许路径，而不能用当前 OrbStack 原生集群的 runc Pod 代替。

## gVisor 的确切节点前提与安装顺序

### 已确认前提

1. Linux 节点；gVisor 支持 x86_64、ARM64。gVisor 容器内程序必须是 AMD64 或 AArch64 Linux ELF。当前 OrbStack 节点为 ARM64，Fusion Runner 镜像也必须提供 ARM64 manifest 或在 ARM64 Builder 上构建。[gVisor 安装](https://gvisor.dev/docs/user_guide/install/)；[gVisor FAQ](https://gvisor.dev/docs/user_guide/faq/)
2. 节点侧有 `runsc`、`containerd-shim-runsc-v1` 以及新版发行包要求与 `runsc` 相邻的 `gvisor-bin/`。只复制 `runsc` 会在新版发行物中不完整。[安装包组成](https://gvisor.dev/docs/user_guide/install/#install-latest-release)
3. Kubernetes 节点实际使用的 CRI 必须配置 handler `runsc`，典型 containerd 配置的 runtime type 为 `io.containerd.runsc.v1`；重启 containerd 后，才可创建 `handler: runsc` 的 RuntimeClass。[gVisor containerd 快速开始](https://gvisor.dev/docs/user_guide/containerd/quick_start/)
4. Agent Sandbox controller/CRD 与 gVisor 是两个独立安装面。官方推荐标准安装 `sandbox-with-extensions.yaml`；只装 `sandbox.yaml` 则没有 Template/Claim/WarmPool。Sandbox Router 是 SDK 的访问通道要求，不是创建 CRD 或 Fusion Control Plane 代理 Runner 的必需组件。[安装文档](https://agent-sandbox.sigs.k8s.io/docs/getting_started/install_prerequisites/)；[v0.5.4 release](https://github.com/kubernetes-sigs/agent-sandbox/releases/tag/v0.5.4)

### 有资格执行时的安装步骤

以下步骤是对**可修改 Linux Kubernetes 节点、且确认 kubelet 经支持的 containerd CRI 工作**的标准路径；不可直接用于当前 OrbStack，除非先证明该前提。

```bash
# 0. 节点：安装固定 gVisor release（示例遵循官方校验流程；不要用 latest 进入正式环境）
ARCH="$(uname -m)"                 # 当前目标应为 aarch64/arm64
DATE="<已评审的 YYYYMMDD release>"
URL="https://storage.googleapis.com/gvisor/releases/release/${DATE}/${ARCH}"
wget "${URL}/gvisor.tar.bz2" "${URL}/gvisor.tar.bz2.sha512"
sha512sum -c gvisor.tar.bz2.sha512
sudo tar -xjf gvisor.tar.bz2 -C /usr/local/bin

# 1. 节点：将 runsc handler 注册给 kubelet 所用 containerd CRI（配置位置取决于发行版）
# /etc/containerd/config.toml 必须包含等价配置：
# [plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runsc]
#   runtime_type = "io.containerd.runsc.v1"
sudo systemctl restart containerd

# 2. 控制面：RuntimeClass 只在 handler 已存在后创建
kubectl apply -f - <<'EOF'
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: gvisor
handler: runsc
EOF

# 3. 先用无状态 ARM64 test Pod 验证 CRI，再安装 Agent Sandbox
kubectl apply -f - <<'EOF'
apiVersion: v1
kind: Pod
metadata: {name: runsc-smoke}
spec:
  runtimeClassName: gvisor
  restartPolicy: Never
  containers:
  - name: smoke
    image: busybox:1.37
    command: ["sh", "-c", "uname -m; dmesg | head -5"]
EOF
kubectl wait --for=jsonpath='{.status.phase}'=Succeeded pod/runsc-smoke --timeout=90s

# 4. 安装固定 Agent Sandbox release（Extensions 供 Template/Claim 使用）
VERSION=v0.5.4
kubectl apply -f "https://github.com/kubernetes-sigs/agent-sandbox/releases/download/${VERSION}/sandbox-with-extensions.yaml"
kubectl -n agent-sandbox-system rollout status deploy/agent-sandbox-controller --timeout=120s
kubectl api-resources | grep -E 'sandbox|sandboxtemplate|sandboxclaim|sandboxwarmpool'
```

`dmesg` 输出可作为开发诊断（官方示例会显示 gVisor 启动信息），但官方也警告它可被攻击者伪造；正式验证应以 node CRI 配置审计、`RuntimeClass`、Pod runtime handler 及安全策略共同证明。[gVisor Docker 验证警告](https://gvisor.dev/docs/user_guide/quick_start/docker/#verify-the-runtime)

### 当前本地交付矩阵

| 项目 | 当前状态 | 完成条件/验证 |
| --- | --- | --- |
| ARM64 | 已确认 | `kubectl --context orbstack get node ...architecture` 为 `arm64`；gVisor 官方支持，但需 ARM64 镜像。 |
| `RuntimeClass/gvisor` | 已完成（Kind） | `kubectl --context kind-fusion-agent-sandbox get runtimeclass gvisor` 返回 `handler=runsc`；OrbStack 内置集群仍保持未修改。 |
| OrbStack Agent Sandbox + 默认 runtime | 已完成 | Agent Sandbox `v0.5.4` 已安装到 `orbstack`；真实 Sandbox CR 生成的 Pod Ready 且省略 `runtimeClassName`。OrbStack 暴露的 `RuntimeClass/crun` 实跑返回 `RuntimeHandler "crun" not supported`，因此不采用。内置网络不执行 NetworkPolicy，已补固定摘要的 SIG Network reference implementation并通过正负路径。 |
| CRI handler | 已完成（Kind） | 真实 Sandbox Pod 为 `runtimeClassName: gvisor`，node `ctr` 回读 `Runtime.Name=io.containerd.runsc.v1`。 |
| Agent Sandbox CRD | 已完成 | 核心 `Sandbox` CRD 与 `agent-sandbox-controller` v0.5.4 Ready；本次不安装 Extensions/Router。 |
| 镜像架构 | 已完成 | 本地 Fusion 应用镜像原生构建为 ARM64；Sandbox 工作负载使用与目标节点兼容且固定摘要的镜像。 |
| PVC | 可用但未接入 | `local-path` StorageClass 已存在；先以 Sandbox `volumeClaimTemplates` 创建/删除 POC PVC，确认 gVisor + RWO + Pod suspend/resume 的行为。 |
| 网络 | 基础边界已完成 | SIG Network reference implementation 已运行；gVisor Task-label 探针验证 DNS 与 Control Plane 8080 可达、未授权 Kubernetes API TCP 连接被拒绝。真实 LLM/Git CONNECT 仍随带认证 Task smoke 验证。 |

## 参考 SandboxTemplate（仅供有 gVisor handler 后的 POC）

下面是 API 形状，不应在当前环境直接 apply。镜像必须替换成 ARM64 可拉取的 digest；Task Secret、MCP 与完整 Fusion Adapter 尚未接入。

```yaml
apiVersion: extensions.agents.x-k8s.io/v1beta1
kind: SandboxTemplate
metadata:
  name: fusion-runner-gvisor
  namespace: fusion
spec:
  networkPolicyManagement: Managed
  networkPolicy:
    ingress: []
    egress: [] # POC 先默认拒绝；再以最小允许规则补齐必需服务
  podTemplate:
    spec:
      runtimeClassName: gvisor
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        runAsUser: 10001
        runAsGroup: 10001
        fsGroup: 10001
      containers:
      - name: runner
        image: localhost:5000/fusion-control-plane@sha256:<arm64-digest>
        command: ["/app/fusion-runner-controller"]
        securityContext:
          allowPrivilegeEscalation: false
          capabilities: {drop: ["ALL"]}
          seccompProfile: {type: RuntimeDefault}
```

此样例刻意不使用 WarmPool：Fusion 的 Git、LLM、Capability 下载及 MCP 凭据都是每 Task 最小授权，不能预灌到共享候选 Pod。

## fusion-local-registry 是否仍必要

结论分两层：

- 对 Agent Sandbox **控制器**：不必要。其官方 release manifest/Helm Chart 从 `registry.k8s.io/agent-sandbox/agent-sandbox-controller:<tag>` 拉取；本地 registry 不替代 CRD、controller 或 gVisor node runtime。
- 对 Fusion **Runner/Materializer/MCP 镜像**：Helm 本地安装前仍必须确保节点能拉取或已经导入由 `deploy/images/build-local.sh` 构建的镜像。Chart 不启动 registry、不推送镜像或解析 RepoDigest；Kind 使用者需自行将同一镜像导入节点。Agent Sandbox 只消费 PodSpec image，不复制也不解决镜像分发。

当前 Dockerfile 使用多阶段 `node:24-alpine`、`golang:1.26-alpine`、`python:3.13-alpine` 构建，未声明 `--platform` 或发布多架构 manifest。对本机 `linux/arm64`，本地原生构建有机会生成 ARM64，但这不是可移植交付；正式 Template 必须锁定已用 `docker manifest inspect` 验过的 `linux/arm64` digest。

## 明确限制

- gVisor 是 userspace application kernel，不是 VM；它提供不同于 runc 的隔离层，但不自动替代 Pod Security、NetworkPolicy、最小 Secret 接收者、镜像签名或 Fusion 的审计设计。[gVisor 项目说明](https://github.com/google/gvisor#what-is-gvisor)
- gVisor 对系统调用、设备与 I/O 有兼容性/性能差异。官方示例明确不建议在生产中把数据库放进 gVisor；Fusion 的 Runner 可作为候选，PostgreSQL 和控制面不应一并迁入。[gVisor Kubernetes 教程](https://gvisor.dev/docs/tutorials/kubernetes/)
- Agent Sandbox 的 suspend 会删除 Pod、保留 Sandbox 对象/PVC，再 resume 创建新 Pod；它不是现有 Runner SQLite 进程恢复，也不等于 Fusion 跨 Sandbox DAG 恢复。[官方 MCP Sandbox 示例](https://github.com/kubernetes-sigs/agent-sandbox/tree/v0.5.4/examples/mcp-server-sandbox)
- 本页同时保留初始基线与实施结果。Agent Sandbox Provider、Kind/gVisor 基座、基础 Sandbox runtime 与本地 NetworkPolicy 流量证据已完成；带认证的真实 Fusion Task 仍需现有用户会话与有效 Gateway/Model。

## 相关页面

- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
