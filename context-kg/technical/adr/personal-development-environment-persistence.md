---
type: Architecture Decision
title: 个人开发机唯一身份与持久化工作区
description: 定义单 Organization 部署内每用户唯一开发机、PVC 数据身份、可恢复生命周期和用户确认的受管镜像升级。
tags:
- architecture
- development-environment
- kubernetes
- persistence
status: stable
updated: 2026-11-28
sources:
- id: development-pod-environment
  resource: /components/sandbox/agent-sandbox/internal/kubeworkload/workload.go
  title: 开发机 Pod 环境变量注入边界
- id: session-repository-clone
  resource: /components/agent-runner/cmd/development-environment/session_workspace_clone.go
  title: 会话仓库克隆与安全执行
- id: session-repository-clone-console
  resource: /components/console/web/src/components/session-repository-clone-dialog.tsx
  title: 仓库选择与 URL 克隆交互
- id: personal-environment-service
  resource: /components/control-plane/internal/sandbox/development/service.go
  title: 个人开发机领域服务
- id: personal-environment-runtime-upgrade
  resource: /components/control-plane/internal/sandbox/development/runtime_upgrade.go
  title: 个人开发机镜像升级编排与持久恢复
- id: personal-environment-repository
  resource: /components/control-plane/internal/sandbox/development/personal_environment_repository.go
  title: PostgreSQL 聚合合同
- id: persistent-workspace-provider
  resource: /components/sandbox/agent-sandbox/adapter.go
  title: Kubernetes PVC 适配器
- id: development-session-workspace
  resource: /components/agent-runner/cmd/development-environment/session_workspace.go
  title: Conversation Session Workspace 文件服务
- id: managed-service-health
  resource: /components/control-plane/internal/sandbox/development/managed_service_health.go
  title: 平台托管服务健康检查
- id: managed-service-manifest
  resource: /components/control-plane/internal/sandbox/control/settings/domain.go
  title: 开发机托管服务清单
---

# 个人开发机唯一身份与持久化工作区

## 现行决策

一套 Fusion 部署只有一个 Organization。Personal Development Environment 是 User 级资源，同一 `user_id` 最多一台；Workspace 只为当前终端入口或资源调用提供实时 RBAC，不能成为开发机 Owner、唯一键或凭据归属。

PostgreSQL 是开发机身份、Sandbox Handle、期望/观测状态、PVC claim name/UID、空闲策略、最近活动时间、软删除和 revision 的唯一权威。Sandbox CR、Pod、Service、Pod IP 和页面缓存均为可重建投影。Development Sandbox 使用 `ownerId` 与 `fusion.io/user-id`，不再把 User ID 填入 `workspaceId`。

生命周期 Reconciler 必须把 Provider 已确认的 `Phase=running && Ready=true` 以 revision CAS 收敛回 PostgreSQL `observed_state=running`；未 Ready、Provider 查询失败和并发 revision 冲突不得提前或强制覆盖状态，冲突留待下一轮重试。API 响应中的 Provider 实时投影不能替代该持久化收敛，Managed Service Health 也不负责写入生命周期。

Personal Development Workspace 由独立 Kubernetes PVC 表达。首版固定 50Gi；同一 claim 通过 subPath 挂载到 `/workspace` 与 `/home/fusion`，运行时目录、socket、临时 Secret 和 `/tmp` 仍为临时卷。Stop、空闲停止、Pod 重建与控制面重启不得删除 PVC；Start 先校验数据库记录中的原 claim 已 Bound，失败进入 `recovery_failed`，禁止创建空白替代卷。

个人开发机的计算进程结束不等于开发机生命周期完成。`restartPolicy: Never` 的 Pod 在节点重启后可能进入 `Succeeded` 或 `Failed`；只重复设置 Sandbox `operatingMode=Running` 不会重建终态 Pod。显式 Start 必须在校验原 PVC 身份后恢复该计算实例，保留 Sandbox、运行配置、Secret 和 PVC；健康或正在启动的实例应保持幂等。此恢复范围仅限有个人 Owner 标识的开发机，不能自动重放普通 Workflow 已完成的执行。Provider 交叉验证 CR 安装与任务标签、Pod controller owner UID 和实际终态后，以 Pod UID/resourceVersion 前置条件删除唯一旧计算 Pod，由 Controller 从原模板重建；并发冲突不强制删除，非终态 Pod 不清理。

每个 `agent_session` Conversation 在同一块用户 PVC 中使用 `/workspace/sessions/<workspace-id>/<conversation-id>/`。业务目录固定为 `inputs/`、`repositories/`、`artifacts/`；`.fusion/session.json` 只保存目录 schema 与 Workspace/Conversation 绑定，属于隐藏运行时元数据。`assistant_chat` 不创建该目录。跨 Workspace 只产生隔离的 Agent Session 目录，不产生第二台个人开发机、第二份用户凭据或第二块 PVC。

空闲阈值默认 60 分钟，用户可选 15 分钟至 24 小时或显式“永不停止”。手动停止、删除和受管镜像升级不依赖活动计数，显式停止可以中断正在执行的任务和连接。自动闲置停止通过 Runner 的 `/internal/v1/runtime-activity` 查询真实 Agent Turn、成员执行、Git 克隆、安装、已连接 Web 终端；接口校验 Owner 和运行代际。普通 GET/List/SSE、空闲 CLI 进程和断线保留的 PTY 不算活动。最近活动时间只由真实活动、活动结束和显式启动推进，普通页面轮询不续期。旧 Runner 不支持该接口、观测失败或返回无效时间时跳过自动停机。活动观测只存在于运行进程，不新增持久计数或租约表；Runner 重启从本次启动时间重新计算闲置，避免沿用旧进程残留状态。

创建与修改空闲策略的 HTTP 合同均以 `idleTimeoutMinutes: null` 表达“永不停止”。创建接口必须在 JSON 解码边界保留显式 null 与省略字段的区别：前者映射到领域 `NeverStop` 并持久化 SQL NULL，后者为兼容已有调用沿用平台默认值；不能让 Go 指针解码丢失用户选择。Console 按公开合同提交 null，无需额外发送内部标志。已错误写入 60 分钟的历史记录无法仅凭当前值判断原始意图，不批量转换；用户可通过现有空闲策略设置接口重新保存“永不停止”。

个人开发机像用户自己的本地 Mac，是跨 Workspace 复用的长期计算与文件环境。Agent 会话不按 Workspace 创建机器，而是在同一 `/workspace` 下为每个 `agent_session` 建立 `/workspace/sessions/<workspace-id>/<conversation-id>/`；Conversation 目录隔离本次输入、仓库、产物和无 Secret 的 provenance。Platform Assistant Chat 不消费个人开发机。Workspace ID 只参与目录分区与当次授权，不能改变开发机或 PVC 的 Owner。

删除先停止计算并进入七天恢复期，期间 `user_id` 唯一键和原 PVC 继续占用；Restore 只允许挂回原 PVC。Purge 必须在软删除后提交与开发机名称完全一致的确认词，随后显式删除 Sandbox、PVC 和 PostgreSQL 聚合。管理员默认没有读取用户 PVC 的产品 API。

个人模型与 Agent CLI 凭据按 User 解析并通过短期 Secret Lease 下发；Fusion 不把 Key 写入开发机聚合、镜像、业务仓库或日志。原生 CLI 的私有 HOME、缓存或会话配置遵循现有 Adapter/CLI 行为，不在此处承诺其绝不持久化凭据；额外隔离治理留待后续安全设计。Workspace 只决定当前用户能否使用目标资源，不产生另一份个人凭据。

### 页面 Terminal 与 SSH 退役

2026-09-29 起账户 SSH 公钥管理页面、CRUD API、领域对象及开发机 SSH 请求/响应字段均已退役。用户通过页面 Terminal 交互访问开发机；账户默认进入 AI 工作偏好。用户确认不保留 SSH 历史数据：删除 SSH 公钥表、目标映射表与环境公钥列，删除原建表定义，并通过幂等迁移清除已有数据库的相应结构与 SSH 服务配置。

运行代码不再保留 SSH 过滤、禁用开关或旧版 Runner 兼容。发布使用同步更新的 Control Plane 与 Runner；源码和迁移测试不代表线上数据库或 Pod 已更新，详见 [Sandbox Gateway 接入边界](sandbox-gateway-task-routing.md#统一接入与当前协议范围)。下文 Git SSH 是开发机主动访问仓库的客户端能力，继续保留。

### 会话仓库克隆

Agent 会话的「文件 → 代码」目录提供「克隆仓库」。用户可以从自己已授权的 Git 连接中搜索选择仓库，也可以填写 HTTP(S)、`ssh://` 或 SCP 风格 SSH URL；支持可选分支和目录名，分支留空时采用远端默认分支。文件实际落到当前用户个人开发机的 `/workspace/sessions/<workspace-id>/<conversation-id>/repositories/<目录名>/`，成功后刷新同一会话文件树。

Console 提交结构化克隆请求，Control Plane 重新检查当前用户对 Workspace 和 Conversation 的访问权及 `agent_session` 类型，再交给开发机执行；Runner 记录真实克隆开始和结束供闲置判断。HTTP(S) 凭据按当前 User 和精确 Git 服务地址解析，不能借用平台凭据；SSH 使用该用户开发环境的密钥与主机信任配置。地址不允许携带 HTTP 用户信息、密码、查询参数或本地执行协议。

目标目录已存在时拒绝覆盖；并发克隆也不能覆盖已占用目录。运行时执行真实 Git 命令并限定会话目录，失败清理本次未完成的数据；超时终止 Git 及其传输子进程，避免遗留下载和输出管道。Secret 只在执行期使用，不能写入远端 URL、`.git/config`、日志或响应。普通文件树隐藏 `.git` 元数据。克隆期间显示执行中，错误按输入、同名目录、认证、SSH 主机信任、网络、超时与其他失败区分，保留表单输入供修正重试；未取得成功响应时不制造已完成状态。

本能力的自动测试与 Fixture 浏览器验收不代表已部署，也不替代真实外部私有 Git 服务认证验收。

### 平台托管服务与健康合同

Personal Development Environment 的平台自带入口统一称为 Managed Development Service（平台托管服务），不能笼统称为“开放端口”。当前清单固定包含 `workspace-api:8081/HTTP/internal` 与 `terminal:17681/WebSocket/internal`；internal 表示只允许受治理的集群内调用链，不等同于公网任意访问。用户应用监听端口不扫描、不自动放行；未来只能通过独立的 Development Port Forward 显式创建授权映射。

Sandbox Runtime Settings 中的 Managed Service Manifest 是端口、协议、暴露级别和探测方式的配置权威。创建个人开发机时，控制面把该清单冻结进用户聚合，同时由同一清单生成运行时监听端口环境变量、Sandbox `AccessPorts`、Service、NetworkPolicy、readiness 端口和 Console 投影。历史记录缺少清单时按当前默认清单补齐；已经创建的记录继续使用自身冻结快照，避免平台修改后静默改变正在运行的用户环境；已退役的 SSH 服务由删除迁移清理，受管服务协议只接受 HTTP/WebSocket。

Managed Service Health 与开发机 lifecycle 独立：Pod Ready 只说明开发机整体可运行，不能代替每个调用方真实路径的协议健康。控制面每 15 秒并发探测一次，单次超时 2 秒；连续三次失败后标记 `unhealthy`，一次成功立即恢复 `healthy`，45 秒没有新结果则对外降为 `unknown`。HTTP 检查 `/healthz`，Web Terminal 以 `fusion.terminal.v1` 完成 WebSocket 协议握手但不创建 Shell。Console 可以显示 `healthy`、`unhealthy`、`checking`、`unknown`、最近检查时间和安全错误码，并提供 Owner 范围的立即重检；不得返回 Pod IP 或底层探测错误文本。

健康检查的网络起点是 Control Plane，因此所有服务均探测开发机 Pod IP 与冻结 Manifest 的原始监听端口。内部协议健康与用户侧入口连通性分别验证，不能相互替代。

健康错误码区分 `connection_refused`、`health_endpoint_unavailable`、`protocol_mismatch`、`timeout` 与兜底 `probe_failed`；连接或读取的网络超时均归类为 timeout，不返回底层地址、响应体或凭据。HTTP/WebSocket 健康接口返回 403/404/405 时明确表示健康接口不可用，Console 提示检查运行镜像版本与接口配置，不能把所有失败解释为协议不受支持。WebSocket 探测以协商完成 `fusion.terminal.v1` 为成功依据，收尾不创建 Shell，也不等待超出探测预算的关闭握手。

开发环境镜像发布前必须在隔离、临时且不挂载个人数据的容器中验证 HTTP 健康接口、原生 WebSocket 健康协议，并确认旧 SSH 端口未监听；已有运行实例保持创建时冻结镜像，更新模板不是已有实例升级。缺少原聚合或 PVC 的实例不能由健康修复流程重建或补写持久化记录；显式实例升级仍须维护原 PVC 身份与运行配置一致性。

受管镜像升级必须先停止计算并等待 Sandbox 进入 Suspended 且旧 Pod 消失，再以数据库 revision、Sandbox resourceVersion、原 spec digest 以及 PVC claim name/UID 四重前置条件执行。升级不能删除 PVC，也不能依赖删除 Sandbox CR 后重建，除非已经验证 PVC 没有该 CR 的级联 ownerReference 并采用明确保留策略。模板 Catalog 更新、Deployment rollout 或 Stop/Start 都不等于旧实例升级。

Sandbox `resourceVersion` 是一次写入的乐观锁，不是可跨 Controller 状态更新冻结的业务身份。继续 journal 时，Provider 必须重新校验 Sandbox UID、基础 SpecDigest、Suspended、旧 Pod 已退出以及 runner/init 源镜像，再用本次 GET 的 resourceVersion 执行 CAS；Controller 仅推进状态版本不应让升级永久失败。GET 后再发生的并发写入仍由 Kubernetes 拒绝；不能省略版本条件，也不能改用无条件重试覆盖。已应用目标镜像且 runtime fence 完整时仍按幂等成功处理。

升级在修改 Provider 前必须持久化不含凭据的 journal，至少记录旧 runner/init 镜像、目标镜像、Sandbox UID、PVC 身份和阶段；旧环境的 runner 与 home init 镜像允许不同，不能从其中一个推断另一个。创建时的 SpecDigest 继续作为不可变基础身份，不伪装成升级后重新计算的 SandboxSpec 摘要；镜像投影另用 runtime image fence 校验，恢复重建使用聚合已提交的新 `image`。Provider 写入超时或连接断开属于结果不明确；控制面必须读回实际镜像、runtime fence、Sandbox UID、基础 SpecDigest 与 Suspended 状态后才能提交成功，不能直接把数据库恢复成旧状态。升级期间 `Start`、`Stop`、`Delete` 与普通状态 Reconciler 均不得覆盖 journal。成功后以 revision CAS 同步 image、runtime revision、template ref 并清除 journal；失败保留可观察阶段和原规格，允许幂等恢复。Dry-run 只展示无 Secret 的身份、当前/目标 digest 与所需停机动作。

### 用户确认的镜像升级

个人开发机页面通过 `GET /api/v1/development-environment/upgrade-plan` 查询当前用户的受管更新计划，不接受 Workspace 或其他用户标识。计划区分镜像确有更新、已存在待恢复的升级 journal、无需更新与检查失败；仅 Catalog revision 变化而镜像相同不提示镜像更新。未成功检查时不能显示“已是最新”。

`POST /api/v1/development-environment/upgrade` 只接收开发机 `id`、已确认的 `targetImage` 和 `targetRevision`。服务端在停机前重新验证当前 Principal 的归属、实例 ID 与当前 Catalog 解析结果；不能接受任意客户端镜像。确认后若平台目标变化，在停机前返回 HTTP 409 `development_environment.upgrade_plan_changed` 而不停止正在运行的实例，页面刷新目标并要求再次确认，不自动以新目标重试。目标一致时，控制面将确认目标与重启意图冻结写入持久化 journal，脱离单次请求取消上下文后在同一生命周期锁内自动串联停机退役（等待旧计算 Pod 退出并释放容量）、Inspect/CAS 镜像替换与原子提交重启（`DesiredRunning` / `StatusStarting`）。若停机或镜像写入阶段发生瞬时失败或控制面重启，后台 Reconciler 与快速收敛循环会按原已冻结 journal 目标幂等接续完成升级与启动，不跟随后续模板变化；用户也可在弹窗点击「继续升级」立即触发恢复。

页面先展示当前与目标镜像及版本。运行中明确提示确认后将自动停止云电脑、更新镜像并重启（中断运行中的任务、Agent 会话和终端进程），用户只需确认一次即可完成全流程，升级期间互斥其他生命周期操作，关闭弹窗不中断后台升级。升级保留原 PVC 身份、工作区文件和用户主目录；进程内状态不保留，镜像层中的临时修改不承诺迁移，旧任务不自动重放。运维 `devenv upgrade` 分阶段入口继续复用同一持久化升级逻辑（`--stage=apply` 仍保持停止）。

用户确认的 HTTP 与页面能力需分别记录领域/接口回归、组件测试和浏览器 Fixture 验收；这些证据不代表该页面已部署，也不替代真实账号升级验收。运维 one-shot 升级入口继续复用同一持久化流程。

单项服务异常不得覆盖 Personal Development Environment 的期望/观测生命周期。页面应表达“运行中 · N 项服务异常”，并仅禁用依赖该服务的操作，例如 Terminal 不健康时禁用 WebTerminal；Stop、Start、恢复、PVC 与其它健康服务继续按各自合同工作。健康变化只记录无敏感地址的结构化日志；首版不提供历史趋势、通知或自动修复。

## 已移除的旧设计

- 删除 Workspace + Owner 最多五台、Workspace 配额和固定 14 天到期模型。
- 删除以 Sandbox annotation/base64 metadata 作为实例权威的路径。
- 删除开发机生命周期 API 的 `workspaceId`、Overview/Metrics/Quota 旧接口及 Console 聚合视图。
- 删除 `/workspace`、`/home/fusion` 使用 `emptyDir` 的开发机拓扑；临时卷仅保留运行时数据。

- 删除开发机 `lease_count` 持久字段、`activeLeaseCount` API 字段及获取/释放计数协议；原模型凭据 Secret Lease 和 Task 调度租约保留，各自维护真实资源生命周期。历史建表迁移 `002` 保留，迁移 `006` 幂等删除该列，不删除环境记录或 PVC。

### 删除计数字段的发布兼容

删除列与旧 Control Plane 二进制不兼容，发布时必须先退出仍查询该字段的旧进程，再由新版本执行迁移和启动；不能让旧、新进程跨删列窗口并行服务。回滚旧镜像前必须先恢复兼容的数据库结构，不能直接 rollout undo。新 Control Plane 遇到旧 Runner 缺少活动接口时只跳过自动闲置停止，手动停止和升级仍可执行。

## 尚未完成的独立能力

当前代码把备份状态明确为 `disabled`，尚未交付每日对象存储备份/七天保留的生产 Adapter；旧 `emptyDir` 仅具备 `legacy_unrecoverable` 失败封闭状态，尚未交付健康旧 Pod 的冻结复制工具；管理员强制镜像升级、独立 IDE 活动观测、在线扩容与独立 break-glass 审批审计也尚未接入。不得把 PVC 生命周期连续性当成灾备、legacy 迁移或管理员数据恢复已经完成。

## 开发机环境变量边界

个人开发机的 Kubernetes PodTemplate 显式设置 `enableServiceLinks: false`，通过配置中的地址与集群 DNS 发现服务，不把命名空间内每个 Service 自动展开为 `*_SERVICE_HOST`、`*_SERVICE_PORT*` 和 `*_PORT_*` 注入用户环境。此设置由 Kubernetes 与 Agent Sandbox Provider 共享，只作用于 `PurposeDevelopment`；普通 Task 的策略保持原状。Kubernetes 自身仍可能注入 `KUBERNETES_*`，不能把关闭 Service Links 表述为完全清空环境变量。该开关不改变 DNS、网络授权、显式 ENV 或 Secret 引用。

以下平台注入仍有实际消费者：

- 用户、开发机标识：启动身份与资源归属。
- Runtime generation：运行实例代际校验；不能为了省一项依赖兼容默认值。
- Workspace API、Terminal 端口：来自冻结受管服务 Manifest，与 Service、探针保持一致；运行时默认值不能替代配置权威。
- CPU millis：开发机资源指标的 CPU 利用率分母，不能在多核开发机上直接删掉后回退到一核。
- Agent CLI Plan 与其中声明的动态 API Key：按实际 CLI Profile 物化模型配置；动态读取不能被静态零引用扫描误判为无用。
- Artifact 配置：按安装内容注入并在消费后从主进程环境移除，属于可选配置。

镜像中的 PATH、HOME、语言工具链路径和包源设置按工具消费保留，不与 Service 自动变量混为一类。Runner 的终端和部分 Agent 子进程继承环境，因此在 Pod 创建源头关闭自动注入；不维护一份不断增长的变量名删除黑名单。用户项目如确需服务地址，应显式配置或使用 DNS，不能依赖自动 Service ENV。

该策略在新建 Pod 的模板生成时生效。已有 Agent Sandbox CR 的 podTemplate 不会随 Control Plane 发布自动改写，单纯更新镜像或停止/启动也不保证获得此字段；存量环境需单独更新模板并在保留 PVC 的前提下受控重建。本轮仅有源码回归和集群 server-side dry-run 准入证据，未迁移或重启既有环境。

### Rustup 工具链持久化（2026-09-29）

个人开发机保留非 root 和只读根文件系统，完整镜像及 development overlay 的 `RUSTUP_HOME` 使用 `/home/fusion/.rustup`。镜像中的 `/usr/local/rustup` 仅作为离线初始化种子，普通 Workflow 的冻结工具链路径不变。首次启动在同一持久卷的临时目录完整复制预装工具链，再发布为 `.rustup`；不以软链接复用只读工具链，否则组件安装和更新仍无法写入。首次复制当前约占 486 MiB，后续启动不重复复制。

存量环境的空变量或旧 `/usr/local/rustup` 配置在开发服务启动前切换到个人目录，终端与 Agent 子进程继承该环境。缺失/空 `.rustup` 会初始化；已指向镜像种子的旧软链接在复制成功后替换。已有非空用户目录的默认版本、override 和安装内容不覆盖，显式自定义 `RUSTUP_HOME` 保留；用户 shell 文件不自动重写。复制失败返回启动错误，不发布半套工具链，重试仍可初始化。进程强制终止可能留下 `.fusion-rustup-seed-*` 临时目录，但不会将其视作已初始化目录。

验证覆盖 UID 10001、只读根目录、可执行的用户持久目录、离线预装编译、真实 Rustup 写操作与重启保留；Docker 测试 tmpfs 必须显式允许 `exec`，匹配实际 PVC 的执行语义。修复需随新版开发机镜像通过受管升级流程进入旧实例，更新模板不会自动升级正在运行的 Pod。

### 用户工具安装与 IDE 状态（2026-09-29）

个人开发机的 npm 全局安装默认使用 `/home/fusion/.local`，pnpm 使用 `/home/fusion/.local/share/pnpm`；Python 用户安装、Go 和 Cargo CLI 分别使用 `.local/bin`、`go/bin` 和 `.cargo/bin`。保持非 root 和只读系统目录，用户工具及缓存存入原持久卷，不通过放开 `/usr/local` 或授予 sudo 来实现安装。完整与 overlay 开发镜像使用相同配置；`GOTOOLCHAIN=auto` 仅是个人开发机默认值，允许 Go 按项目声明将新版本下载到可写缓存，Workflow 继续使用原冻结工具链配置。

npm 默认 prefix 放在全局配置文件，不通过强制 `NPM_CONFIG_PREFIX` 覆盖用户 `.npmrc`。启动时由 npm 本身解析有效 prefix，再把该 bin 目录及各语言用户 bin 加入 PATH；保留已有 PATH 的命令优先级和显式自定义路径。旧镜像缺少 npm 全局配置变量时，在用户目录的 `.config/fusion/npmrc` 初始化默认配置，已有文件不覆盖。终端、IDE 和 Agent 继承服务的工具环境，Python 通过绝对 `PYTHONUSERBASE`、npm 通过绝对用户配置路径消除会话 HOME 变化的影响；Agent 的身份与会话配置仍使用独立 HOME。运行期间自行改变安装路径时仍需同步当前 shell PATH，服务下一次启动会重新解析。

IDE 用户 data/extensions 以 Workspace 和项目根为稳定身份，socket、控制状态和临时 workspace 描述继续按 runtime generation 隔离。旧版本已存在的代际目录先校验身份，再优先复用最高代次的完整用户状态；没有完整状态时保留最高可用部分状态，不移动或删除旧目录。新安装使用稳定 `p-` 目录；已有用户主题、字号和扩展保留，平台已有的 `chat.disableAIFeatures` 约束继续生效。

验证门禁使用本地构造的无依赖 npm/pnpm 包、Python wheel、Go/Rust CLI，在禁止网络、非 root、只读根目录下完成安装及命令执行，并改变 HOME 验证 Agent 用户工具可见性；联网验证另覆盖 Go 新版本下载和持久目录重启。IDE 跨代状态由真实目录合同测试验证，不替代部署后用户界面验收。

## 验收不变量

- 同一 User 的并发创建最多一个数据库写入成功；软删除期间不能创建第二台或第二个 PVC。
- Stop/Start、空闲停止和 Pod 重建始终复用同一 claim；claim 缺失或未 Bound 时失败关闭。
- Provider 已确认运行且 Ready 后，PostgreSQL 观测状态必须由生命周期 Reconciler 最终收敛为 `running`；端口健康不能代替或阻止该收敛。
- `/workspace` 与 `/home/fusion` 持久化，Secret、运行时目录与进程状态不持久化。
- 生命周期 HTTP 合同不接受 `workspaceId`；终端 URL 中的 Workspace 只作当次授权。
- 个人凭据按 User 解析；不同 Workspace 导航不能改变凭据或开发机身份。
- 平台托管服务的端口、协议、暴露与探测来源于同一冻结 Manifest；运行时、Service、NetworkPolicy、API 与 Console 不得各自维护另一套端口表。
- 服务健康必须走 HTTP、WebSocket 的真实协议路径；三次失败阈值与一次成功恢复只影响对应服务，不改变开发机 lifecycle。
- 公共 API 不返回 Pod IP、原始网络错误或探测目标；用户应用端口不得通过扫描自动公开。
- Session 文件访问必须同时复验当前 User、Workspace Membership 与 Conversation Owner；只开放三个业务根，拒绝目录穿越、软链接逃逸和 `.fusion` 读取。
- 每个 Agent Session 只使用一个稳定目录；切换 Workspace 或 AgentBot 必须创建新 Agent Session，不得复用旧目录或把文件下载到共享 `/workspace` 根目录。Platform Assistant Chat 的文件请求必须失败关闭。
- 未启用备份、未迁移 legacy 或未接入 break-glass 时必须明确显示缺失能力，不能伪造成功。

### 会话克隆的后台执行与出站授权

用户提交克隆后，Control Plane 先校验会话归属、Workspace 权限、仓库地址与目标目录，再以 `requestId` 幂等受理持久任务，立即返回 HTTP 202。队列记录属于当前 User 和 Conversation；页面关闭、跳转或刷新不取消任务，查询也不依赖开发机处于运行状态。旧同步接口保留兼容，Console 使用后台提交和查询接口。

任务状态为 `queued → running → succeeded / failed / interrupted`。排队任务可在控制面重启后继续领取；执行中的任务若失去 worker 或在关机时中断，必须记录 `interrupted`，不得自动重放可能已产生文件的 Git 操作。每用户最多两条活跃任务，同一会话目标目录不能被两条活跃任务同时占用。worker 原子领取任务，使用服务生命周期上下文，重新读取当前用户身份、会话权限及个人 Git 凭据，并在同步运行时调用整个期间持有个人开发机活动租约。

界面显示真实任务状态，不估算 Git 下载百分比。受理后弹窗关闭，代码目录显示任务进度；完成后触发文件树刷新，失败保留可读的原因。短请求的网络结果不明确时允许关闭弹窗并查询后台记录；未修改表单重试复用 requestId，不能把请求失败直接视为任务没有创建。

个人开发机直接连接经当前 User、Workspace 与 Conversation 授权后冻结的 Git 目标；不再要求 `session-clone-egress-v1`、Control Plane 代理 lease 或 CONNECT helper。HTTP(S) 与 SSH 均继续使用上文指定的用户凭据和主机信任规则，且 Git 凭据不得写入队列、仓库配置、命令行、用户 shell 或日志。模型和 Git 的主动出站边界、基本凭据卫生、入站不开放以及后续安全增强，统一以 [Sandbox 模型与 Git 直接出站边界](/technical/adr/sandbox-direct-egress-boundary.md) 为准。

已有运行实例必须实际升级运行程序才能使用此能力；只发布镜像模板或执行停止/启动不能证明旧实例已更新。旧实例缺少能力时快速返回需要更新的分类错误，不能继续等待网络超时。实例更新要保留原个人环境及 PVC 身份，并明确终端进程会受到重启影响。部署 smoke、数据库/代理集成测试与真实账号克隆结果分别记录。


### 本地克隆 DNS 与虚拟地址

OrbStack 所在宿主机的代理可能把公共 Git 域名解析为 `198.18.0.0/15` 的 Fake-IP；此类保留地址仍必须被出站安全校验拒绝。克隆解析器允许部署通过 `-git-clone-dns-over-https` 显式配置 HTTPS DNS 端点，本地部署使用 `https://1.1.1.1/dns-query` 取得真实地址；默认未配置时沿用系统解析。此配置只影响会话仓库克隆，不修改集群 DNS、宿主机代理或开发机网络权限。

加密 DNS 请求保留 TLS 校验、超时与响应上限，禁止环境代理和重定向；返回地址仍经过全量公开地址校验并固定拨号。不得把 DNS 绕过扩大为允许私网目标。验收必须包含实际控制面网络内的公开仓库 Git 接口检查，并与登录后的后台克隆结果分开记录。
