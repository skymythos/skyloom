---
type: Technical Research
title: 本地开发机注册与本地云端执行选择调研
description: 核验 Fusion 当前执行边界，提出用户设备注册、出站连接、环境选择与会话数据归属方案。
tags: [sandbox, local-machine, agentbot, execution, connectivity]
status: draft
updated: 2026-09-29
sources:
  - resource: https://code.visualstudio.com/docs/remote/tunnels
    title: VS Code Remote Tunnels 官方文档
  - resource: https://docs.docker.com/engine/security/rootless/
    title: Docker Rootless 官方文档
  - resource: https://docs.docker.com/engine/security/rootless/tips/
    title: Docker Rootless 资源限制
  - resource: https://docs.docker.com/desktop/setup/install/mac-permission-requirements/
    title: Docker Desktop macOS 权限边界
  - resource: https://docs.github.com/en/actions/reference/runners/self-hosted-runners
    title: GitHub 自托管 Runner
  - resource: https://docs.github.com/en/actions/reference/security/secure-use
    title: GitHub 自托管 Runner 安全边界
  - resource: https://docs.gitlab.com/ci/runners/new_creation_workflow/
    title: GitLab Runner 注册身份
---

# 本地开发机注册与本地云端执行选择调研

## 结论

**可行，推荐把用户本地机器接入为可选择的执行环境。** 产品入口可统一为“执行环境”，选择云端环境或已登记的个人机器；底层明确区分宿主机器、执行环境和每次运行实例。机器注册不等于已经提供隔离 Sandbox。

建议增加本机常驻程序、设备登记与撤销、主动出站连接、按身份路由、环境能力检查和会话归属。先用本机容器完成连接与执行闭环，再按实际需求接入原生宿主执行。若核心需求是直接使用本机现有 macOS 工具、未提交代码或桌面应用，原生执行应作为首期能力评估，不能以容器模式冒充已经满足。

本文是调研建议，未获确认的模型与范围均不构成生效 ADR；未实现、提交、部署或进行本地机器接入 E2E。源码基线为本轮工作区 HEAD `f18885761080b3048450e1458d768b47b0e3565a`，检查相关文件时未见业务源码改动。历史记忆只用于定位，以下当前结论已用本仓源码核验。

## 一、现有能力及真实缺口

| 领域 | 源码事实 | 对本需求的影响 |
| --- | --- | --- |
| Task 生命周期 | [Provider](../../../libraries/sandbox-lifecycle/runtime.go) 已有 Create/Get/List/Bind/Delete；[SandboxSpec](../../../libraries/sandbox-lifecycle/contract_v1.go) 冻结身份、引导计划、能力，RunnerAccess 有 direct/relay 和 generation。 | 生命周期与运行协议可复用，设备登记不在该接口中。 |
| Provider 选择 | [启动装配](../../../components/control-plane/internal/bootstrap/application/main.go) 通过 switch 只装配一个 Provider；[resolver](../../../components/control-plane/internal/bootstrap/application/sandbox_resolver.go) 拒绝未挂载的 Provider/Instance。 | Catalog 有选择模型，不代表云端与本机已经能在同一服务同时调度；需多 Provider 分发并保留旧 Handle 路由。 |
| 外部 Provider | [V1 Adapter.New](https://github.com/SkyMythos-ai/fusion-harness/blob/010401eb90b3c809e637bb209d42743276bcef40/components/control-plane/internal/sandbox/control/provider/v1/adapter.go) 只接受绝对 unix socket 路径。 | 这是控制面同机进程扩展边界，不能直接填入用户笔记本地址。可在服务端增加桥接组件，但仍需设备通道。 |
| Relay | [RunnerRelay.client](../../../components/sandbox-gateway/internal/gateway/runner_relay.go) 解析上游并由 Gateway 主动 gRPC 拨号。 | 已有 relay 不是 NAT 反向通道；需要新增绑定已认证设备连接的 transport。 |
| AgentBot 路由 | [AgentConversationClient](../../../components/control-plane/internal/bot/workspace/agent_conversations.go) 以 User 解析运行时，再 gRPC 调用；[main](../../../components/control-plane/internal/bootstrap/application/main.go) 将 resolver 固定到个人开发环境。 | 会话请求必须能定位具体环境，不能只替换全局用户默认地址。 |
| 个人开发环境 | [ConversationWorkspaceEndpoint](../../../components/control-plane/internal/sandbox/development/service.go) 获取当前 User 的唯一记录，并要求 Ready、PodIP 和 generation，返回 PodIP 上的 Workspace API。Create 同时依赖 PVC。 | 外部机器不应伪造 PodIP、PVC，也不能直接塞入个人开发环境表绕过一用户一环境合同。 |
| 会话持久化 | [会话合同](../../../contracts/agentconversation/v1/contract.go) 已有 RuntimeID/generation；[SQLite Store](../../../components/agent-runner/internal/agentconversation/store.go) 和[会话 ADR](../adr/agentbot-development-local-conversations.md) 将 AgentBot 内容放在执行环境。 | 字段可以参与演进，但当前调用仍没有多设备定位闭环；换机器涉及历史、文件与原生 CLI 上下文。 |
| 宿主兼容性 | 本调研原始基线中的 `internal/command/sandbox/main.go` 使用 `/workspace`、`/home/fusion`、固定用户与 `/usr/sbin/sshd`；现行[开发环境装配](../../../components/agent-runner/internal/bootstrap/development/main.go)已归位，原生 SSH 已由页面 Terminal 决策移除。Bootstrap 要求 digest-pinned image。 | 云端镜像不能直接等同于 macOS/Windows 原生安装包；原生执行需独立启动、路径、进程、工具探测与制品合同。 |

关键链路：

- Task：创建与 Preflight → Catalog/resolver → 单一 Provider → SandboxSpec/Create → RunnerAccess → Runner/DAG。
- AgentBot：Console HTTP/SSE → LocalConversationRepository → AgentConversationClient → User 的个人开发环境 → gRPC → SQLite 与 Agent 执行。

CodeGraph：`sync` 成功，状态 complete，2728 文件、41509 节点、135506 边。语义查询定位 Provider 和 AgentConversations；查询包含部分无关结果且未完整覆盖启动注入，随后用 `rg` 与逐段源码补齐 main、Unix Socket 校验、PodIP resolver 和 Relay 拨号。代码关系及接口存在性是源码证据，不等于运行验证。

有效合同仍为 V1；[V2 可移植草案](https://github.com/SkyMythos-ai/fusion-harness/blob/3ddacd6f5089c71ee4e541810ee6019273b6612e/context-kg/technical/adr/sandbox-provider-v2-portability.md) 已撤回，不能把其中目标能力当成实现。[Provider ADR](../adr/sandbox-provider-plugin-architecture.md) 明确多 Provider 同时调度尚未实现。

## 二、建议的用户体验与领域边界

1. 用户在“我的机器”登记设备；本机安装常驻程序，登录并完成短时配对，选择可用于 Fusion 的目录和执行模式。
2. 新建 AgentBot 会话或 Workflow Task 时选择执行环境。列表展示设备名称、在线/离线/忙碌、执行模式、系统架构和关键能力；不兼容的候选显示具体原因。
3. 接受请求时冻结目标；已存在会话继续访问原环境。默认选择只影响新会话、新任务，不迁移历史。
4. 用户可在本机暂停接单，或在 Fusion 撤销设备。离线设备不能开始新执行；撤销不删除用户项目，也不关机。

建议新增以下概念，名称与字段均为讨论用草案：

| 对象 | 主要职责 |
| --- | --- |
| RegisteredMachine | 稳定 machineId、installationId、ownerUserId、设备公钥、版本、连接状态与撤销状态；IP 和显示名均不作身份。 |
| ExecutionEnvironment | 将云端个人环境、云端任务承载能力、本机容器或本机原生暴露为可选项；记录实际隔离等级、OS/arch、工具与协议能力。 |
| ExecutionBinding | 将 Conversation 或 Task/Attempt 固定到 environmentId、运行代际和所需能力快照；由服务端验证并持久化。 |

用户可登记多台外部机器是建议，并非已经确认的配额；现有“一 User 一个云端 Personal Development Environment”保持独立。不要复用 PersonalEnvironment 的 PVC/Stop/Delete 语义控制宿主机。RegisteredMachine 可长期存在，Task Sandbox 是其上一次运行的受管实例。

环境入口统一展示，但用途需匹配：AgentBot 需要持久会话服务；Workflow 需要 Task Runner/隔离工作区。不能因为二者都在云端就把云端临时 Sandbox 当成持久会话环境。

## 三、建议架构

```mermaid
flowchart TB
    UI[Console：选择执行环境] --> CP[Control Plane：当前权限与冻结执行绑定]
    CP --> D[按环境和历史 Handle 分发]
    D --> C[云端 Provider 与 Runner]
    D --> R[Fusion 设备 Relay]
    M[本机常驻程序] -->|主动建立 TLS 长连接| R
    M --> L[本机容器 Runner]
    M --> N[可选：本机原生 Agent Runtime]
```

箭头表示建连方向；建立后在连接上双向传输。建议通道采用可复用的双向 gRPC stream 或 WSS 多路复用，具体技术通过企业代理与断网 POC 选定。设备没有公网 IP 也可以接入，前提是可以主动访问部署的 Fusion 入口。

本机常驻程序负责配对、设备身份、心跳、能力探测、受管进程、日志回传和本地状态恢复；Runner 继续拥有任务或 Agent 会话生命周期。控制面保留用户身份、Workspace 权限、资产选择、模型/协议冻结及审计权威。

**不应在每台笔记本上直接暴露 Provider 管理端口。** 云端机器 Provider/桥接组件经已认证连接下发受限运行操作。现有 Sandbox Gateway 的 routeId、Grant 和 generation 思路可复用，但新增 transport 必须同时覆盖实际需要的 AgentConversation gRPC、Task Runner、SSE/事件、取消、文件及终端通道，不能仅以 HTTP 健康检查宣告兼容。

通道只允许已绑定的服务和运行实例，不能接受客户端任意 host/port，避免把它做成可访问企业内网的通用代理。重连路由 generation 与进程 runtime generation、执行 lease epoch 分别维护，不能因网络重连把仍在运行的会话误判成新实例。多副本控制面/Relay 还需共享设备在线路由与连接归属，不能依赖单 Pod 的内存映射。

### 上行访问同样需要核验

反向连接只解决控制面访问设备。模型 Gateway、平台工具/MCP、制品下载、Knowledge 与回调入口也必须从本机可达；现有集群私网 IP、`.svc.cluster.local` 地址不能直接下发给家用网络机器。建议为必要服务提供带授权的 Fusion HTTPS 入口或明确的私网连接方式，逐项端到端验证，避免仅打通下发通道。

已确认的具体实例：[newAgentSessionMCP](../../../components/control-plane/internal/bootstrap/application/agent_session_mcp.go) 以控制面 instanceIP 和端口生成 HTTP 地址，凭据注册表在签发副本内存中。外部设备接入需要同时解决地址可达与签发副本路由；普通负载均衡轮转不保证访问正确注册表。

遵守[模型与 Git 直接出站合同](../adr/sandbox-direct-egress-boundary.md)：本地执行不强制把模型和 Git 全部代理到控制面，也不允许设备自行替换冻结配置。模型调用位置与代码执行位置独立；选择本机仍可能使用云端模型、传输提示词和工具结果，并产生模型费用。

## 四、两种本地模式

| 模式 | 适合需求 | 主要代价与边界 |
| --- | --- | --- |
| 本机容器 | 本地算力、项目挂载、尽量复用当前 Linux Runner 与工具链。 | 需本地容器运行时及匹配架构镜像；仅挂载明确目录，不把宿主 HOME、Docker socket 全部交给任务。挂载的可写文件仍可被任务修改；不能保证完全保护宿主数据。 |
| 本机原生 | 直接使用宿主 CLI、SDK、未提交项目、macOS 原生工具或桌面能力。 | 需独立可配置 Runtime Host，处理路径、权限、进程树、PTY、取消和平台差异。它拥有启动用户的操作系统权限，属于受信执行；目录选择或普通用户身份本身不能保证任意 shell 不越界。 |
| 现有云端 | 无需让个人机器长期在线，使用平台托管运行资源。 | 依赖云端代码与环境；本机未提交文件和原生会话不会自动出现。 |

建议连接 POC 使用本机容器，先复用 Runner；原生模式另做受信能力合同，不伪造 image digest 满足当前 SandboxSpec 校验，也不通过放宽所有 Provider 的校验实现。若优先支持 macOS，可先验证 macOS arm64 与 Linux 容器这一组合；这不代表 Windows/原生 macOS 已支持。

Docker 官方说明 rootless 可降低 daemon/runtime 以 root 运行的风险，但[资源限额要求 cgroup v2 与 systemd 等条件](https://docs.docker.com/engine/security/rootless/tips/)，必须检测实际能力。[Docker Desktop macOS 文档](https://docs.docker.com/desktop/setup/install/mac-permission-requirements/)说明 Linux VM 的边界和宿主共享目录权限；不能据此宣称支持本机 Xcode、所有 GPU 或所有桌面自动化。

## 五、必须先明确的运行语义

### 身份与凭据

- 配对由已登录用户确认，短时一次性码绑定部署和设备公钥；设备私钥保留本机，连接使用可轮换、可撤销的设备凭据。
- 机器拥有者授权与当前 Workspace 权限同时满足才可派发；标签、目录、设备名和 machineId 都只是定位信息。首期建议仅供拥有者使用，团队共享另行设计。
- 每次运行的授权限制到 owner、Workspace、environment、Conversation/Task、操作、过期时间与 lease epoch；设备连接凭据不能直接兑换任意用户任务密钥。
- 默认沿用 Fusion 的用户凭据解析与运行期注入；若允许使用本机已登录 CLI 身份，需显式成为另一配置来源并记录来源，不能悄悄继承整个 shell 环境、SSH Agent 或 Keychain。
- 宿主所有者能够控制本机进程；注入本机的企业凭据不能被描述为对设备所有者保密。设备上报的成功与能力也不是可信硬件证明。

### 断网、重连与副作用

- 设备离线、忙碌、能力不足与执行失败分别表达。短时连接丢失先记“失联/状态未知”，不能推断任务未执行，更不能立即在云端重跑。
- 接受执行前本地持久化幂等键、运行身份与内容摘要；丢失应答后查询同一执行，不重复提交。进程重启后核对本地记录和真实子进程，再恢复可证明的状态；不可证明时 interrupted。
- 建议采用可续期的执行授权：断开浏览器不影响执行；设备失联后最多继续到授权期限，超时停止受管执行，重连先校验权限与旧 lease。允许长期完全离线执行将弱化即时撤权，需单独确认。
- 服务端撤销会阻止新操作及凭据续期；离线设备的旧进程无法被瞬时远程终止，不能承诺强制立即停止。必须区分撤销已生效与本机进程已确认退出。
- 相同项目并发优先独立 clone/worktree 或目录锁；Git worktree 默认不包含原工作区未提交改动。不能把选中本机路径直接等同于已创建隔离副本。

### 会话、文件与切换

- 建议每个 AgentBot Conversation 固定一个执行环境，SQLite、CLI 原生上下文与工作区保留在该环境。控制面仅增加必要的身份到环境定位记录，不镜像聊天内容。
- 首期按所选环境读取会话列表；旧会话入口通过稳定环境定位打开。离线显示不可用，不伪造空历史。跨机器聚合历史及缓存标题需要额外确认数据归属。
- 选择另一台机器默认新建会话/任务。本地与云端迁移必须显式导出、校验、导入，覆盖 Git commit/diff、未跟踪文件、附件、会话和原生 CLI 兼容；不复制活跃 SQLite 主文件冒充一致备份。
- 明确是否读取原始项目、独立 worktree 或干净 clone；默认不自动上传整个 HOME 或代码仓库，产物上传有显式清单。日志、模型请求和文件预览仍可能离开设备。
- 同一 Workflow 的 WorkNode 首期继续使用其冻结任务环境，不引入每节点跨本地/云端调度；这是另一组产物传输与恢复语义。

## 六、外部方案的可借鉴部分

[VS Code Remote Tunnels](https://code.visualstudio.com/docs/remote/tunnels) 已证明桌面机器可通过主动出站连接实现远程开发，一般无需入站防火墙调整。Fusion 可借鉴设备登录和出站建连模式；该文档不证明其服务可直接替代 Fusion 的身份、Runner 和私有化 Relay。

自托管 CI 执行器适合借鉴设备注册、任务拉取、运行身份和不可信代码隔离；AgentBot 还需要长期会话、文件、审批与双向交互，不能直接把 CI Job 协议作为全部运行协议。具体一手资料补充见下方来源。

- [GitHub 自托管 Runner 通信](https://docs.github.com/en/actions/reference/runners/self-hosted-runners#communication)：Runner 主动连接服务，需要出站 HTTPS；可借鉴无入站派发模式。[安全文档](https://docs.github.com/en/actions/reference/security/secure-use#hardening-for-self-hosted-runners)提醒自托管执行器可能被不可信任务持续攻陷，长期个人开发机不能按可丢弃 CI 工作节点对待。
- [GitLab Runner 执行流](https://docs.gitlab.com/runner/)说明任务请求与 job token；[注册流程](https://docs.gitlab.com/ci/runners/new_creation_workflow/)区分 runner authentication token 与 manager 的 system ID。Fusion 可借鉴连接身份、运行授权和设备实例分离，但不要照搬共享 token 作为个人机器唯一身份。

## 七、建议实施顺序与验收

| 阶段 | 独立可验收结果 | 必测边界 |
| --- | --- | --- |
| 连接与运行 POC | 一台真实 NAT 后设备完成注册、出站连接与一次指定 Runner 执行。 | TLS/设备身份、同机重复连接、断网重连、应答丢失、日志与取消、模型和平台工具可达；不用真实个人密钥做协议冒烟。 |
| 首个产品闭环 | 我的机器、环境选择；建议优先 AgentBot，贯通 SQLite、目录、模型工具、审批和结果。 | 当前用户越权、会话误路由、离线历史、能力不匹配、暂停与撤销、本地文件写入；真实账号模型执行另验。 |
| Workflow 接入 | 同一控制面同时挂载云端与机器 Provider，以冻结 Handle 正确恢复和删除。 | 多 Provider、Task/Create 幂等、能力拒绝、独立 worktree、重启恢复、产物上传；旧任务不改路由。 |
| 原生与增强 | 按确认的平台接入原生 Runtime，之后再考虑团队共享、迁移和离线执行。 | 宿主权限、PTY/进程树、CLI 更新、工具链差异、数据迁移一致性。 |

如果首期更看重批处理，AgentBot 与 Workflow 的产品闭环顺序可以交换；共用设备身份与出站通道。进入实现前需确认：优先 AgentBot 还是 Workflow、原生宿主还是容器、首发 OS/arch、是否操作当前未提交目录。以上是实施分支，不影响可行性结论。

验收证据分别记录源码/协议测试、本机容器测试、真实 NAT 网络测试、登录态模型 E2E、部署与存量会话兼容。Console 实现时执行仓库共享组件、类型/production build 和四视口验收；本文只改文档，未执行这些业务验收。
