---
type: Architecture Decision
title: Control Plane 按现行产品能力组织模块
description: 汇总最终建议目录、Workflow 与 Agents 共享执行内核、Control Plane 与 Runner 状态权威，以及旧包迁移和退役顺序。
tags: [architecture, control-plane, product, package]
status: stable
updated: 2026-11-04
sources:
  - id: navigation
    resource: ../../../components/console/web/src/components/product-shell.tsx
    title: 当前导航及上下文功能分类
  - id: routes
    resource: ../../../components/console/web/src/app.tsx
    title: 正式路由及旧助手入口重定向
  - id: composition
    resource: ../../../components/control-plane/internal/bootstrap/application/main.go
    title: 当前服务装配与后台运行接线
---

# Control Plane 按现行产品能力组织模块

## 2026-09-29 Runner 实现更新

Runner 已按同一能力归属方案继续收敛：Cobra 命令与 `bootstrap/{development,workflow}` 分离；项目目录/Git、IDE、托管执行和记忆各归其主；原生会话与 Memory 的本地调用改为 typed 接口。`execution/automation.Service` 拥有运行准入、恢复、取消、终态和关闭，`transport/automation` 只适配协议。两类执行继续共用既有 engine 与 journal。

过期 `cowork` 不再作为 Runner 模块、执行模式、合同包、环境变量或路由；共享合同迁入 `contracts/automation/v1`。旧持久 ID/冻结摘要/原生会话路径仅由显式升级读取处理。Control Plane 外部历史 API 和 SQL 不因此被无依据删除。原下文设计/审计表是阶段性历史，当前 Runner 归属、升级边界和证据以 [Runner 能力边界](agent-runner-module-boundaries.md) 为准。

## 决策与状态

2026-09-27 用户确认：以当前可视化产品功能重新梳理 Control Plane 代码层次。平台已没有 Agent Cowork 产品概念，不能按 `agentcowork*` 旧包名前缀确定目标模块。

本页是整体分层的定稿方案及实施基线：按当前产品能力组织、不设 `product/` 包装层、不恢复 Agent Cowork 产品域；Control Plane 负责运行协调，Runner 负责共享节点执行。2026-09-27 对最新 main 复核后补充规划持久化、共享 Agent Runtime 和产物合同的迁移约束，不改变整体方向。`stable` 表示方案已收敛，不表示代码已迁移；旧接口/数据退役范围仍须逐项完成调用者审计。

本页补充 [Component-first 单仓架构](/technical/adr/component-first-monorepo-architecture.md)，不新增 Component、Go Module 或部署单元。显示名称沿用 [Fusion 命名与升级](/technical/adr/fusion-naming-and-upgrade.md)；旧 URL、协议和数据标识的处置不由显示改名自动决定，也不预设永久兼容层。

## 2026-09-29 渠道目录命名复核

复核 IM 交互详设时发现，后续实施将原 agentchannel 放到 channel/lark，目录名与既有供应商无关的平台渠道职责不匹配。此前“channel/{lark,agentim,bot}”的实施记录保留为物理事实，不作为最终命名依据；不能因为路径已存在就继续按厂商扩展平台业务。

用户已确认将该包的平台会话绑定、逐次授权、路由和业务投递事务收敛到 `channel/conversation`，作为本次智能助手与 IM 交互实现的 A0 必做阶段；SDK、协议验真、卡片渲染仍在 `libraries/plugins/im/lark`，中性合同仍在 `libraries/imgateway`。具体迁移合同见 [智能助手与 IM 技术详设](/technical/adr/assistant-im-interaction-technical-design.md)。源码已在 main 完成迁移并移除旧 Go 包，相关渠道测试和隔离 PostgreSQL 回归通过；旧表名、已生效 SQL 和幂等身份不随包改名强制改写。部署状态另行验收。

## 迁移前产品入口与实现对照

初始证据基线为本地 `main=8a13c549`，当时在已登录浏览器核对产品导航。本次增量复核基线为 `main=d6b1f9161a5278e9c17c1b2be67f0aa84f888faf`，主要新增 `ba597e0c` 的受控生成与祖先产物引用；Console、Agents 两套调度实现和依赖声明未出现在该增量中。本次没有重新进行浏览器或运行时验收，原浏览器证据不证明部署与本地提交一致。

| 当前功能 | main 基线主要实现 | 目标职责归属 |
| --- | --- | --- |
| Fusion Bot / Chat | `workspaceagent`、`conversationworkspace` | Bot 会话、交互编排与项目工作区；可按 `bot/chat`、`bot/workspace` 收敛 |
| Fusion Bot / Tasks | `task/*`、`workflow/planner` | 开发任务与任务规划；归入 `bot/task`、`bot/planning`，共享运行协调下沉 `execution`；`workflow/design` 的资产编辑和 WorkNode 提取归入 `asset/authoring` |
| Fusion Agents / 调度编排、运行记录、用量统计 | `cowork` | 定义、不可变版本、调度与运行；目标业务归属为 `agents`，不能直接以旧 `agentcowork` 实体替代 |
| Fusion Agents / 运行环境 | `environmentconfig` | 能力清单与变量配置，供多个产品消费；不等同机器生命周期 |
| Knowledge | `knowledge`、`project`、`documentsync` 的相关部分 | 知识、文档及同步策略；来源适配与文档权威分别核对 |
| Marketplace | `marketplace`，调用 capability、workflow 等服务 | 资产发现、目录与发布入口；复用资产定义和版本权威 |
| Agent Sandbox | `developmentenvironment`、`machine*`、`executionenvironment`、访问相关包 | 个人环境、本机接入、执行位置选择及访问能力；Runner 执行合同不全部归入机器管理 |
| 个人记忆与经验 | `memory/*` | 记忆包族；用户、项目、工作区和任务作用域分别保留。`workspaceexperience` 是混合职责，不能整体归入记忆 |
| 连接与授权、企业集成 | `connector/*`、`agentchannel`、`imbot`、`platformbot` | 连接器与消息渠道；平台提供方配置和用户授权分别保留 |
| Team / 平台管理 | `iam`、`llm/gateway`、`sandboxcontrol`、`toolchain`、`environmentconfig` | 身份、模型、环境等共享权威能力；管理页面只组合所需用例 |
| 运行监控 | `observabilityrun`、`observabilitycontent`、`platformtelemetry` | 观测包族，区分运行记录、内容访问审计和基础设施指标 |

表中的路径是职责落位方向，不是已经验证无循环的批量移动清单。实施时逐个核对 Interface、依赖方向、持久化权威和测试表面。

## 层次与共享边界

1. **产品业务**：`bot`、`agents`、`knowledge`、`marketplace` 表达现行用户用例。Chat 与 Tasks 属于 Fusion Bot，但不同生命周期和持久化不变量保持独立。
2. **共享能力**：资产、Sandbox、执行、模型、身份、记忆、连接集成、观测有各自明确所有者；不建立万能 `common` 或全局 `services/models/repositories` 桶。
3. **接入装配**：transport 转换协议并调用用例；组合根创建依赖、注册入口、管理进程生命周期。可复用规划、冻结和授权规则离开 `cmd/main`，回到所属能力。

具体约束：

- Tasks 与 Marketplace 使用同一 Flow Template / WorkNode 资产权威，不能按页面复制 Registry 或发布规则。
- 环境变量与能力清单、Sandbox 生命周期、执行位置路由是不同语义，即使页面都使用“环境”一词也不能合并模型。
- 多产品使用的 Runner、运行快照、模型调用、IAM 与资产合同保持中立；不能为了使用通用运行类型而依赖整个 Chat Application。
- Team 与平台管理是管理视角，不分别复制 IAM、模型、环境服务；用户作用域与平台配置权威不因目录归类改变。
- 不把全部 `roleagent` 搬进 Marketplace：Agent 资产描述与角色 Agent 的调用、会话、执行、记忆必须分别归属。
- 分组目录不必具有 Go package；禁止为凑统一入口增加纯转发 Service 或长期 type alias 壳。
- 普通依赖方向为入口 → 产品用例 → 共享能力/消费方端口；Adapter 实现端口，由组合根装配。共享能力不反向导入产品 Application；必要回调使用小接口。

## 最终建议目录

以下是目标归属树，不是一次性创建的 package 清单。分组目录可以没有 Go 文件；小能力先保留在所属 package 的文件中，只有接口和独立变化原因成立才继续拆包。不设 `product/`、`platform/` 物理包装，也不按每个导航页复制后端服务。

```text
components/control-plane/
├── cmd/control-plane/           # 配置入口与进程启动
└── internal/
    ├── bootstrap/               # 依赖装配、入口注册、后台生命周期
    ├── transport/               # HTTP / Connect / gRPC 协议适配
    ├── bot/                     # Fusion Bot 的交互与任务用例
    │   ├── chat/                # Conversation、Turn、交互与任务入口
    │   ├── task/                # 开发任务意图、人工操作、产品结果投影
    │   ├── identity/            # Bot 运行身份及其服务用户绑定，保留历史主体 ID
    │   ├── memory/              # 身份私有及群组作用域记忆
    │   ├── governance/          # Bot 用量约束、群准入
    │   ├── planning/            # 候选构造、质量/修正、规划状态、原子定稿与快照
    │   └── workspace/           # 会话关联的项目目录与工作区操作
    ├── agents/                  # Fusion Agents 的自动化用例
    │   ├── definition/          # 自动化定义、发布版本、输入绑定
    │   ├── routine/             # 例行任务、日程与渠道投递关联
    │   ├── trigger/             # 定时、事件、手动触发与触发并发规则
    │   └── delivery/            # 完成处理、结果投递、产品运行投影
    ├── execution/               # 两类用例共用的运行协调
    │   ├── run/                 # Run 受理、幂等、冻结执行引用、状态投影
    │   ├── dispatch/            # 执行位置选择、Runner 客户端适配与派发
    │   ├── recovery/            # 持久恢复意图、租约、幂等命令及回执
    │   ├── reconcile/           # 派发重试、失联核对、代际及恢复协调
    │   └── control/             # 取消、暂停、恢复请求的校验与转交
    ├── asset/                   # 可复用资产的定义、版本与发布权威
    │   ├── flow/                # Flow Template
    │   ├── worknode/            # WorkNode
    │   ├── agent/               # 可复用 Agent 资产
    │   ├── skill/               # Skill 资产
    │   └── authoring/           # 资产草稿编辑、提取与校验
    ├── marketplace/             # 发现、目录、发布/安装用例；调用资产权威
    ├── knowledge/               # 知识内容、检索、文档同步策略
    ├── project/                 # 项目身份、成员关系和仓库关联
    ├── sandbox/                 # 环境资源与访问
    │   ├── development/         # 个人开发环境生命周期
    │   ├── machine/             # 本机登记、在线状态、接入
    │   ├── profile/             # 环境能力与变量配置
    │   └── access/              # IDE / SSH / Web 访问授权与连接信息
    ├── identity/                # 用户、Workspace、成员与权限
    ├── model/                   # 模型配置、路由、策略、调用与用量约束
    ├── agentruntime/            # Chat / Planner 共用的模型-工具循环与协议适配
    ├── memory/                  # 个人、项目及其他明确作用域的记忆
    ├── connector/               # 外部系统适配、连接定义和用户授权
    ├── channel/                 # 企业 IM 消息与会话路由
    ├── observability/           # 跨产品运行查询、内容审计、指标
    ├── userstate/               # 收藏、最近使用、通知等用户状态
    └── testsupport/             # 测试辅助

components/agent-runner/internal/
├── execution/
│   ├── engine/                 # 唯一节点推进循环及有界并发
│   ├── graph/                  # 图校验、依赖满足与失效传播
│   ├── state/                  # Run / Node / Attempt 状态、检查点与事件
│   ├── executor/               # 节点执行接口及具体适配
│   └── policy/                 # 重试、恢复、失败传播的显式策略
├── agentsession/               # Agent 会话运行与交互（已有独立职责）
├── driver/                     # ACP / CLI 等执行适配
├── workdir/                    # Git 与执行目录
├── ide/                        # IDE 进程生命周期
└── transport/                  # Runner 协议适配

contracts/                      # 沿用 IDL、执行 Manifest 与合同纯校验
quality/workflow-generation/     # 跨层生成评测规格、案例与结果引用
libraries/                      # 仅放真正跨组件复用、无业务权威的实现
```

Runner 树只展开与此次分层有关的部分，不删除未展示的终端、机器、访问及运行辅助模块；仓库其他 Component 和 Provider 继续保持现有运行边界。

`project` 管项目实体及成员/仓库关系，`bot/workspace` 管会话使用该项目时的交互用例，`workdir` 管 Runner 实际执行目录，三者不共享一个万能 Workspace 模型。`sandbox/profile` 管配置，`execution/dispatch` 消费其冻结结果选择执行位置；配置不能变成机器状态权威。

`asset/agent` 只拥有可复用资产，不能吸收所有 Agent 执行和会话。`agents/definition` 拥有自动化应用及触发配置，引用资产 Release；二者不复制同一份定义或版本记录。现有 `capability` 和 MCP 相关实现按资产描述、连接授权、运行物化分别归属，不能整体按包名前缀移动。

## 第一批实施状态

在 `d6b1f916` 上已完成以下源码重构，尚未提交或部署：

| 已落地职责 | 实际位置与保留合同 |
| --- | --- |
| Bot 与 Agents 用例 | `bot/chat`、`bot/task`、`bot/workspace` 和 `agents`；合并保留 `bot/chat/assettools`，Go 声明包名暂不随目录改名，外部路由和实体标识保持 |
| 共用 Agent Runtime | `agentruntime` 及 `eino`、`remote`、`platformmcp` Adapter；三协议、工具 Workspace 绑定、Planner 终态策略与用量 wire 保持；`model/selection.go` 拥有冻结模型合同 |
| 跨产品会话适配 | `agentruntime/sessionmcp`、`sessionmodel`、`sessionstream`；Agents 不再通过 Chat 目录消费共同模型配置与事件流校验 |
| 规划与原子定稿 | `bot/planning`、`state`、`quality`、`store`；store 拥有 Task 生成快照/审批及 PlanningRequest/receipt/outbox，持久提交仍为同一个 PostgreSQL 事务 |
| 资产定义与编写 | `asset/flow`、`flow/spec`、`worknode`、`versioned`、`authoring`；节点定义真实迁出 Planner，无旧类型 alias；资产包不依赖 Bot/Chat |
| Chat 的资产工具适配 | `bot/chat/assettools`；Conversation、ActionMode 与资产编写之间的 Adapter 由消费方拥有 |
| 既有 SQL 升级历史 | `workflow/schema/migrations`；001/002 编号和内容逐字节保持，仅集中 embed，避免拆改已生效的历史迁移 |
| Runner 共同推进循环 | `execution/engine.Run` 被 DAG 与 Agents 两入口直接调用；依赖、容量、worker 与完成接收共用，Workflow 保留 BatchBarrier，Agents 保留逐完成补位与 4/16 并发策略 |
| Sandbox 资源与配置 | `sandbox/development`（含 `agentcli`）、`sandbox/machine`（含 `download`、`relay`）、`sandbox/profile`、`sandbox/control`；个人环境生命周期、机器接入、配置与底层资源控制仍各自独立 |
| 身份、模型与观测 | `identity`、`model/gateway`、`observability/{run,content,telemetry}`；现有授权、网关和审计行为保持 |
| 高置信死代码 | 删除 selectMemories/relevance、两个 optional clone 校验、addRunSummary、旧 streamToolProxy 和 addUsage；保留仍使用的 tokens、排序、路径校验与 MCP 执行 |
| 依赖约束 | 新门禁拒绝 Agents→Chat、Runtime→产品、规划→Chat、资产→Bot/Chat、共享 engine→DAG/Agents Adapter；违规夹具分别验证 rg 与 grep 回退 |

首轮分三批完成以上实现；随后按用户“继续拆分实现，不要留下技术债”的要求完成下节收敛。公共调度不等于统一持久恢复：现有 DAG Snapshot/Attempt 与 Agents NodeResult 仍由各自 Adapter 拥有，公共内核只读取调度状态投影。旧协议、环境开关默认值与持久数据格式未改变。

Control Plane 与 Runner 的 `go mod tidy -diff` 未发现可移除模块，只发现五项直接依赖仍标为 `indirect`；已修正声明归类，版本和 go.sum 不变。源码导航文档同步新路径；历史审计文字保留当时包名，不作为当前目录清单。

验证：最终 `make verify` 通过，包含各 Go Module 的独立 vet/test/build、Proto/OpenAPI、依赖门禁、前端类型检查、193 个测试文件/1594 项测试及 production build；相关领域在独立 PostgreSQL 下的 `go test -race -count=1` 通过，Runtime/Chat/Agents 与 Runner execution race 通过。70 份历史 SQL 已与 main 逐字节核对。`go mod tidy -diff`、文档结构及 diff 检查通过。未运行真实模型、原生机器接入 E2E 或部署验收。

详细过程见本地[任务记录](../../tasks/todo.md#2026-09-27-control-plane-产品模块分层)。这是首轮状态；旧身份存量迁移与共同 Run/Attempt 的后续实现见下节，整体目标树不以目录数量判断完成。

## 继续拆分实施

第二轮按实际数据权威和调用方向拆分，没有新增旧路径 type alias、混合 Service 转发壳或空目录占位：

| 已关闭的混合边界 | 当前实现 |
| --- | --- |
| Workspace Experience 万能仓库 | `userstate`、`bot/chat/history`、`model/policy`、`connector/definition` 各自持窄 Repository；原模型/连接写入与审计、Chat 双消息追加事务保持，HTTP 分别注入服务 |
| 历史 schema 的双重所有者 | `bootstrap/schema/{workspace,workflow}` 唯一嵌入历史混合迁移，启动装配直接调用；领域仓库不再替其他领域执行迁移 |
| 本机运行 Adapter 反向依赖 Task Application | `execution/dispatch` 拥有 MachineScope/MachineBootstrap，`execution/dispatch/machine` 直接使用中立 Runner port；旧 Task Runner/type/error 别名已移除并切换调用方 |
| 执行位置、Runner 与快照散落 | `execution/{environment,runner,snapshot,toolchain}`；HTTP 位置选择中间件归 transport，环境定位仍不替代实时授权 |
| 访问用例掺杂 HTTP | `sandbox/access` 及 `ide`、`ssh`、`sshbootstrap`、`projectide` 拥有授权、租约和连接事实；HTTP/代理归 `transport/httpapi`，runtimeadmin 改为 typed 调用，删除 HTTP 自调用桥 |
| 协作与消息渠道散落 | `bot/collaboration` 拥有成员推荐、会话执行、A2A/managed Adapter；`channel/{lark,agentim,bot}` 分别拥有渠道绑定、Agent IM callback、平台 Bot 消息处理 |
| Marketplace 内持有共享资产权威 | `asset/library` 拥有多类型资产元数据、权限与发布，Marketplace 消费它；不按资产类型复制相同存储 |
| 能力资产与规划物化混合 | `asset/capability/registry`、`asset/skill/{workspace,sync}` 持有资产权威；`bot/planning/capabilityprovisioner` 持有规划 Snapshot 适配，资产不导入 Bot；删除无生产消费者的 multipart 上传入口，补现用 JSON ZIP 上传回归 |
| Workflow 名称下残留三种职责 | 资产文件解析归 `asset/authoring/artifact`；规划候选目录及工具归 `bot/planning/{catalog,assettools}`；历史迁移归 bootstrap |
| 其他明确家族 | 文档同步归 `knowledge/sync`；已发布 Flow 的 Function/Trigger/Invocation 归 `agents/function`，每次调用继续创建普通 Task |
| 命令入口承载全服务装配 | 原 87 个装配/测试文件归 `bootstrap/application`；`cmd/control-plane/main.go` 只启动 `application.Run`；启动检查和源码 fixture 已同步 |
| 旧助手孤儿 UI | 删除未注册的列表、详情及三个专用页签与专用测试；仍使用的五个反馈组件/辅助导出迁到 `page-feedback.tsx`；既有重定向保留 |

边界门禁拒绝共享执行→Bot/Agents、领域→transport/bootstrap、资产→产品/Marketplace，以及已退役顶层包重新出现；违规夹具同时验证 rg 与 grep 回退。仅组合根允许选择具体 Provider 与 IM SDK。

不以“零技术债”为由抹掉有真实调用的数据合同：`agentcowork*` 仍被 IM 绑定、服务身份、额度、记忆和例行任务使用，数据库存在 RESTRICT/CASCADE 外键；它们没有重新成为产品导航或目标产品域。旧后端退出需先完成消费方和存量关系迁移，不能连同无路由页面直接删除。统一持久 Run/Attempt、派发 journal 和恢复代际也没有通过本轮目录重构自动实现。

本轮验证记录在任务 Review；首次全模块实库并行检查发现共享测试库迁移碰撞，以及旧测试仍期待服务身份出现在只列人类成员的投影中。已统一相关测试使用 `pgtest.Isolated`，并让身份生命周期测试分别验证人类成员投影和服务身份持久成员关系，生产身份规则未改。

收尾验证已通过：完整 `make verify`（前端189文件/1553测试、类型检查与production build），Control Plane全模块真实PostgreSQL的 `GOWORK=off go test -race -count=1 ./...`，新增依赖门禁及rg/grep违规夹具，`go mod tidy -diff`、文档结构与diff检查。123份既有SQL内容及数量均与main一致；CodeGraph同步complete。没有提交、推送、部署或改变公开Proto/OpenAPI。此次Console只删除未挂载页面并迁移同一共享反馈实现，未进行浏览器视口验收，不声称新的视觉验收结果。

## Agents 取消与执行终态

2026-09-28 继续实现时发现取消回执提前发布终态的问题。本轮沿既有层次修复，不新增 Run 权威或改变公开协议：

- Control Plane `agents` 原子写取消意图，仅更改状态和更新时间，保留数据库最新节点快照。后台观测按读取时的状态做条件更新，旧 queued/running 观测不能跨过并发取消，也不能重开已结束运行。
- Runner `transport/automation` 对已启动运行先持久保存 `canceling`，再通知共享执行内核取消；只有内核回收 worker 后才能发布实际 `canceled/succeeded/failed`。尚未派发的运行继续用持久取消 tombstone 阻止未来派发。
- Control Plane 消费完整取消回执，校验 Workspace、Run 和冻结摘要；只有尚未派发的取消 tombstone 允许空摘要。超时、取消拒绝与不可用保持待核实状态。Runner 返回成功/失败终态时保留其节点和失败事实，不强改为取消成功；完成事件仍与终态写入同一事务且只产生一次。
- Runner 终态落盘失败时在进程内保留已退出结果。GET、DELETE 和重复 Start 只重试保存结果；保存成功前返回 503，不返回伪造的持久终态或重复执行。若进程也丢失，仍以磁盘事实恢复。
- Runner 重启时若磁盘仅有 `canceling`，报告 `failed` 并注明结果未知、禁止自动重放；没有执行器退出证据就不能报告取消成功。

取消接口返回表示 Control Plane 已持久化取消意图；持有旧 queued 快照的协调过程仍可能正在发起 Start。只有 Runner 已建立取消 tombstone，才能阻止后到的 Start 执行；不能将取消受理宣称为绝不启动的同步屏障。

验证通过：完整 `make verify`、Control Plane 全模块真实 PostgreSQL race、Runner 三个相关包 race、CLI 权限测试连续五次 race。全仓门禁暴露的权限测试启动时序问题仅修正测试计时，生产 CLI 未变。

Console 已有“取消中”显示，该次取消修复不改前端。下面记录后续存量迁移与共同 Run/Attempt 的实现；外部副作用补偿仍不能由检查点推导。

## 2026-09-28 存量迁移与持久恢复实施

### 旧运行身份的归属与升级

原四个平铺包已经退出：`agentcowork` → `bot/identity`（真实类型为 `Identity`）、`agentcoworkmemory` → `bot/memory`、`agentcoworkgovernance` → `bot/governance`、`agentcoworkroutine` → `agents/routine`。这是运行身份和现行业务能力的归属调整，不创建旧助手产品导航，也不把运行身份合并为 Marketplace 资产或个人用户。

`bootstrap/schema/bot.Migrate` 在一个 PostgreSQL 事务内取得 advisory lock，执行原字节保留的 8 个历史 SQL，然后原位重命名五张表为 `bot_identities`、`bot_memories`、`agent_routines`、`bot_chat_allowlist`、`bot_workspace_policies`；记忆、例行任务的外键列改为 `bot_identity_id`。版本账本 `fusion_bot_schema_versions` 防止重复启动重建旧业务表。四个 Repository 不再各自执行旧 DDL，没有双写或转发迁移壳。

原 `acw/acm/acr` 标识、service user、作用域、revision、额度、渠道和历史事件关联均保留。旧 HTTP 路径/JSON 字段、Conversation discriminator、Lark binding 和观测 owner 字段仍是有消费者的协议/历史边界；它们不代表仍存在旧产品域。原表的索引/约束物理名称可保留，不为更名重建业务数据。

升级顺序：备份数据库并停止旧二进制写者，启动新二进制完成中央事务升级，再启动新版本后台任务。新旧二进制不能混跑旧 CREATE TABLE；不能直接回滚旧二进制访问新表。隔离数据库验证不等于线上已升级，本轮没有操作部署数据库。

### 共同事实与产品恢复策略

`contracts/execution/run/v1` 定义中立 Run、Attempt、Fence、Recovery；两种 Runner 适配共同使用现有 `execution.db`。Run/Attempt、事件序号和产品投影在同一事务更新，执行器调用前必须先提交 running Attempt。`ExecutionGeneration` 表示一次显式恢复产生的新执行代次，`RuntimeGeneration` 表示运行环境，`WriterEpoch` 隔离旧进程写者；三者独立。

Workflow 保留选择性下游失效、独立成功分支的 Attempt/产物和审批语义；普通快照、驱动事件、恢复 checkpoint 均经过 fence。命令应用回执与首次 checkpoint 原子提交，runtime archive 同时携带并原子导入命令回执。Agents 将旧 JSON 检查点幂等导入 SQLite，保留原文件但后续只读写共同 journal；恢复只复用已持久成功分支并继续从未调用的节点。正在执行、未知结果或已失败/取消的 Attempt 没有副作用恢复证明时直接拒绝自动重放。

Workflow 命令预留区分 reserved/dispatching：只有操作尚未派发，且前任进程持有的 OS 文件锁已释放，才可接管同一 key。真实子进程退出验证了该窗口；活实例不能被超时猜测替换。已经派发却没有 checkpoint/应用回执的命令报告结果未知并阻断恢复，不自动重放环境准备或 Git 等外部动作。读取 Workflow Snapshot/List 同样核对当前 fence，旧 Manager 不返回陈旧缓存。

Agents 模型重试也分配稳定 AttemptID，并把身份传入 ACP executor。进程内已退出结果遇到落盘失败时，只重试保存，未持久返回 503；进程丢失则按 journal 事实判为未知，不宣称恰好一次执行。重叠旧实例读状态也必须核对 journal，失权后不能返回自己的陈旧缓存或把新 fence 授给旧 worker。

### Control Plane 持久恢复命令

Bot Task 与 Agents 共同使用 `execution/recovery` PostgreSQL 命令表，先保存操作者、固定代次、命令 ID 和意图，再调用 Runner；同 Run 只有一个 pending 意图。worker 使用有限租约，过期 owner 无权提交回执。网络超时、进程重启或产品投影提交失败后重试同一命令；Runner 持久回执使重试不再启动第二个恢复代次。回执固定在首次应用的代次，最新进展通过运行查询读取。

每次真正发送前重新校验当前操作者与原执行身份。Git 连接器配置和 base 固定在接受时，凭据版本可刷新；环境/MCP materialization 重新解析但不进入恢复意图、公共 journal 或幂等摘要。Agents 只允许运行所有者或 Workspace 管理者恢复；旧代次及倒退序号不能覆盖新投影，终态事件 ID 带恢复代次避免吞掉后续完成事件。

新增 `POST /api/v1/cowork/run-recover`、`GET /api/v1/cowork/recovery-get`、`GET /api/v1/task/recovery-get`。WorkNode resume/restart 返回可查询的 commandId；已有客户端未传 key 时会生成一次命令 ID，可靠网络重试应主动复用 `Idempotency-Key`。API 接受不等于已恢复：pending/applied/rejected 分开，权限撤销和缺少副作用确认均有明确拒绝状态。取消遇到已接受的 pending 恢复返回冲突；取消不覆盖之后另行接受的显式恢复意图。

验证通过：完整 `make verify`，Control Plane 全模块真实 PostgreSQL race，Runner 八个相关包 race，旧库升级/重复升级/部分失败回滚/并发启动及真实子进程退出故障注入。Console 189 文件/1553 测试、TypeScript 和 production build 通过；未改页面交互。详细证据见本地任务 Review。没有提交、推送、部署，没有执行外部 MCP/ACP 业务验收。

源码：[存量升级](../../../components/control-plane/internal/bootstrap/schema/bot/migrate.go)、[共同命令 journal](../../../components/control-plane/internal/execution/recovery/command.go)、[Runner journal](../../../components/agent-runner/internal/execution/state/journal.go)、[Workflow checkpoint](../../../components/agent-runner/internal/execution/state/workflow_journal.go)、[Agents 恢复](../../../components/control-plane/internal/agents/recovery.go)、[Task 恢复](../../../components/control-plane/internal/bot/task/orchestration/recovery_commands.go)。

## 最新 main 复核：局部调整与必须保留的不变量

整体分层不变，新增实现让以下四项从原则变成了具体迁移约束。

### 1. 规划状态与执行状态独立

`workflow/planner` 新增 `candidate_session.go`、`finalization.go`，并消费 `workflow/planningstate`、`workflow/planningquality`。它已不只是一次模型调用：候选、操作幂等、修订、规划代次、修正历史、提交回执均有独立生命周期。

这些职责统一归 `bot/planning`，内部可按 `state`、`quality`、`store` 分包，但不强制把每个名词变成 package。`planningquality` 当前是无模型调用/无持久化的修正进展判定，不等于完整 Verifier。

`PlanningRequest.Generation` 隔离规划写入者；Runner 的执行 Generation 隔离运行写入者。两者不可合成一个字段，`Service.Resume` 恢复规划也不等于 Task 执行恢复。公共 `execution` 接受已定稿的执行依据，不拥有候选修正循环。规划 committed、执行 succeeded、语义质量 passed 是三种不同事实。

### 2. Registry 必须先按数据职责拆分，保持原子提交

当前 `workflow/registry` 同时保存资产 Draft/Release、Task 生成快照和 PlanningRequest/outbox。目标不能再概括成“registry 全部搬到 asset/flow”：

- 可复用 Flow Draft/Release 及其发布权威归 `asset/flow`。
- PlanningRequest、候选/修正历史、定稿回执和 Task 生成快照的提交实现归 `bot/planning`；任务读取/审批通过明确接口接入。任务快照不因存于 Registry 就成为 Marketplace Release。
- `PlanningStore` 继续由规划消费方定义；资产结构逐步摆脱对完整 Planner Application 类型的依赖，已有共享执行合同按语义复用，不制造巨型共享 DTO。

`PostgresRepository.mutatePlanning` 使用一个事务保存生成 Snapshot、请求终态/receipt/质量证据和 outbox，行锁仲裁取消与提交；包迁移必须完整保留这个事务。禁止拆成“先存快照、再回写回执”两个服务调用，也不为目录分离增加分布式事务。

目标下派发消费持久定稿引用；提交未知时先查同一回执，不重生成或直接重派。当前已有 outbox 写入，没有完成其消费者和活跃规划请求租约接管，不能把它画成已投入使用的可靠派发链路。

### 3. 共享 Agent Runtime 要从 Chat 业务包显式分离

新增 `workspaceagent.RuntimeRequest.PlannerToolPolicy` 经 Agent Bot Proto、远程 Client/Server 进入 Eino 的工具循环，证明 Chat 与 Planner 已共同消费该 Runtime。若把整个 `workspaceagent` 迁到 `bot/chat`，Planner 仍会反向依赖 Chat。

目标增加 `agentruntime`，归集实际共用的 Runtime/工具调用合同、模型-工具循环和 Eino/remote Adapter；模型配置及冻结模型选择事实归 `model`。Conversation、Turn 接受、记忆装配和产品路由留在 `bot/chat`。

Planner 的候选工具、修正策略和持久提交决策仍属于 `bot/planning`；Runtime 只承载受信请求传入、与已授权工具相交的调用策略及终态识别，不读取 Planning 数据库或决定候选质量。Planner 专用策略不自动作用到普通 Chat。保持现有 wire 合同的受控演进，不因内部目录改名随意更改 Proto。

此 `agentruntime` 是 Control Plane 的 Agent 推理/工具循环，与 Runner 的 DAG 执行内核职责不同；不要求 Fusion Agents 的每一种 Executor 都调用它。

### 4. 产物引用合同已有共享实现，迁移必须沿用

`contracts/execution/manifest/v1alpha1/artifact_inputs.go` 已提供 `ValidateArtifactInput` 和 `ArtifactName`；Planner、Registry、Manifest 及 Runner 已使用统一的严格祖先引用规则。这是跨组件执行合同纯校验，保留在现有合同归属，不搬入 Runner 私有 `execution/graph` 让 Control Plane 无法复用，也不各自复制。

对 `A → B → C`，C 可以消费 A 的产物，无须新增 `A → C` 调度边。调度依赖、产物消费关系、恢复失效范围必须分别表达并保持一致；不能为简化图而改变失败传播或丢失产物来源。

移除旧 DAG 批次等待屏障前，还必须遵守现有写代码节点顺序和工作目录约束。独立 worktree、固定代码产物、最终集成与返工谱系是相关 Workflow 方案的后续设计，不能由“共享调度 + 祖先引用已实现”推导并行代码交付已可用。已有 `workdir` 承载目录机制，执行策略与产物状态按自身权威扩展，不提前新增独立服务。

### 实现状态与验收边界

最新 main 的 `-planner-candidate-tools` 默认关闭。开关内才接入持久规划提交；关闭时仍保留既有生成/`SaveGenerated` 路径。Finalization 的质量报告明确为 `structuralStatus=passed`、`semanticStatus=not_evaluated`；完整 G1–G6、Verifier、恢复协调和正式评测仍未完成。切换开关不是活跃请求恢复或回滚方案。

`quality/workflow-generation/v1/` 是跨层评测资产，保留根级归属，不搬进 `bot/planning` 的生产代码。当前两个合成开发例不等于正式样本，也没有真实模型质量通过率。

本次 CodeGraph sync 状态 complete（3482 files），关键链路为 `Service.Plan → planWithFinalization → FinalizationService.Finalize → PlanningStore.CommitPlanning → PostgresRepository.mutatePlanning`；模型工具路径为 `planningTurn.run → RuntimeRequest.PlannerToolPolicy → Eino/remote Runtime`。接口动态装配、SQL 事务及跨组件引用以精确源码读取补足。阅读了相关测试，但本轮未重新运行业务测试或真实故障演练。

源码证据：[PlanningStore/Finalization](../../../components/control-plane/internal/bot/planning/finalization.go)、[持久事务](../../../components/control-plane/internal/bot/planning/store/planning_postgres.go)、[Runtime 工具策略](../../../components/control-plane/internal/agentruntime/eino/planner_tool_policy.go)、[产物输入合同](../../../contracts/execution/manifest/v1alpha1/artifact_inputs.go)、[生成方案当前状态](fusion-workflow-generation-reliability.md#13-当前实现与证据边界)。

## 共享执行内核的边界

### 三类调度分别归属

| 调度问题 | 所有者 | 复用范围 |
| --- | --- | --- |
| 何时创建一次运行 | `agents/trigger` 或 `bot` 用例 | Agents 的 cron、事件过滤、重叠运行规则留在业务侧；可靠投递/去重机制有真实第二消费者时再抽取 |
| 哪个节点现在可执行 | Runner `execution/engine` + `graph` | 依赖判断、有界并发、完成事件、取消传播、统一节点状态机制 |
| 运行放在哪个环境 | Control Plane `execution/dispatch` + `sandbox` | 授权后的环境选择、资源准备、Runner 连接、派发和失联核对 |

不建立一个同时负责定时触发、图遍历、模型选择、Pod 创建和结果投递的 Scheduler。

### 两类产品适配同一执行协议

```mermaid
flowchart TD
    Chat[Chat / Tasks] --> Planning[Bot 规划与冻结适配]
    Agents[Fusion Agents] --> Trigger[发布版本、触发与输入适配]
    Planning --> Run[Control Plane execution：受理与协调]
    Trigger --> Run
    Run --> Sandbox[Sandbox：环境准备与访问]
    Run --> Engine[Runner execution：共享执行内核]
    Engine --> Executor[节点 Executor / Agent Session / Driver]
    Engine --> Event[执行事件与结果]
    Event --> Projection[Control Plane 运行投影]
    Projection --> BotResult[Bot：任务进度、交互与交付]
    Projection --> AgentResult[Agents：运行记录与结果投递]
```

| 行为 | 共享机制 | 业务差异保留位置 |
| --- | --- | --- |
| 构造计划 | 统一执行合同及冻结校验 | Bot 根据需求生成；Agents 从发布版本绑定输入 |
| 推进 DAG | 依赖满足、就绪队列、并发上限、完成事件 | Executor 与显式策略；核心不判断 UI 来源 |
| 调用节点 | 开始/结束/取消和 Attempt 身份 | 不同节点实现其工具、CLI、模型或结构化输出能力 |
| 重试 | Attempt 分配、次数/预算与事件记录 | 基础设施重派、节点业务重试、生成修正分别定义，不相互冒充 |
| 恢复 | 检查点读取、代际 fencing、旧事件拒绝 | Workflow 的选择性恢复与下游失效；Agents 默认恢复能力须显式声明 |
| 暂停与人工交互 | 命令身份、校验、状态及事件合同 | 仅支持该能力的入口暴露操作，不能因共用内核自动给 Agents 开启 Task 暂停语义 |
| 用量与观测 | 执行身份关联、事件事实与统一查询 | 产品指标投影；实时授权和额度规则仍由对应权威校验 |

共享的是隐藏状态推进复杂度的内核，而不是只抽取 `readyNodes()` 小工具，也不是把现有两套引擎包进同一个接口后继续各自调度。

### 状态所有权与最小合同

- **Control Plane**：拥有用户/Workspace/产品对象归属、Run 受理与幂等、冻结执行意图、目标执行代际、派发 journal、控制请求及执行结果投影。只根据有效 Runner 事实或明确的失联处置规则更新投影，不推测业务成功。
- **Runner**：在被授予的执行代际内，唯一推进 Node、Attempt、Agent Session 和执行事件序列；落盘与恢复必须有明确原子性和重放规则。
- **Sandbox/Provider**：拥有环境生命周期与连接事实；环境 Ready 不代表任务完成，Runner 进程存活不代表节点成功。
- **产品模块**：拥有用户意图、触发规则和结果呈现，消费统一运行事实；不能在各自数据库再独立推进一套 Node 状态机。

目标执行合同至少表达：`RunID`、稳定 `NodeID`、`AttemptID`、执行 `Generation`、冻结计划版本/摘要、输入引用、Executor 类型、策略版本/能力、事件序号和结果/产物引用。这是合同所需语义，不要求所有内部对象都共享同一 struct。节点幂等键与外部副作用恢复证据必须稳定，不能用“有检查点”推导恰好一次执行。

冻结的是执行依据、资产版本和策略快照，不冻结永久授权。恢复、交互和访问敏感资源时沿用实时授权校验；执行协议传递受控引用，不把凭据放进通用事件。

Runner 核心只在 `agent-runner` 内共享；Control Plane 通过现有版本化 Contract 调用，不跨组件 import Runner 的 Go internal，也不为了两个产品入口新建公共 Go Module。

### dynamic workflow 的定义

当前方案中的动态首先指：**Chat 依据用户需求动态生成计划，校验后冻结，再执行**。其生成质量仍遵循[生成成功率与质量保证方案](fusion-workflow-generation-reliability.md)，不引入已废弃的 Pi 引擎接入路线。

“执行中修改图”是额外能力，不是 `AddNode()` 的便利 API。本轮不把它列为首期交付；未来如需支持，必须定义图修订持久化、稳定节点身份、修订提交的并发保护、已运行节点处置、受影响下游失效、取消和重放规则。普通修正和恢复不能偷偷改变原冻结图。

## AX 的借鉴范围与源码依据

参考本地 `ax` 仓库快照的 `d0bc38b`，结论来自静态源码，不是负载、故障恢复或原型验证。

采用其声明式执行意图、事件驱动协调、Reconciler 与执行后端分离的思路；结合 Fusion 现有 PostgreSQL、Runner、Sandbox 合同演进。此次不引入 AX 服务、Redis 或新的部署单元。

| 源码事实 | 对本方案的影响 |
| --- | --- |
| AX `pkg/apis/v1alpha1/ax.proto` 的 TaskSpec 主要描述 image、command、env、resources、workspaces | 它不是现成的 Fusion 多节点 Workflow 合同 |
| AX `internal/controller/reconciler.go` 的 Ready 判断关注 Actor 与 Workspace 就绪 | 资源状态与业务完成必须分开 |
| AX `runner/runner.go` 的命令退出由日志/可选回调报告，`docs/runner.md` 说明控制面尚未回读退出结果 | 不能直接承担 Fusion 的业务终态与恢复保证 |
| AX `internal/controller/worker.go` 调和错误后仍 Ack；Redis 消费路径未见 pending reclaim | 可靠派发、失败重试和接管语义需自行验证和补齐，不能从架构命名推导保证 |
| Fusion `execution/dag/runner.go` 具备恢复、Attempt、产物等语义，但就绪批次存在等待整批完成的屏障 | 提炼公共推进循环时保留其业务语义，并用依赖测试核对是否可移除屏障 |
| Fusion `execution/automation/engine.go` 已逐个消费完成结果并有并发上限、重试和输出校验 | 可参考其持续补充就绪节点的机制；不把现有重试策略无条件应用到 Workflow |
| 原审计基线中 Fusion Runner `transport/cowork/server.go` 在重启后将原 running 标为 failed，禁用自动 replay；现行恢复已归 `execution/automation.Service` | 统一检查点不等于统一恢复；应以当前执行应用层的 fence、恢复命令和 unknown/no-replay 回归验收 |

## 现有 package 的迁移方向

| 现有实现 | 目标归属 | 必须保留或拆开的边界 |
| --- | --- | --- |
| `workspaceagent`、`conversationworkspace` | `bot/chat`、`bot/workspace`、`agentruntime`、`model` | Chat 用例与共用模型-工具循环拆开；Planner 策略由规划侧提供 |
| `task/*`、`workflow/planner` | `bot/task`、`bot/planning` + `execution` | 任务意图和人工操作留 Bot；受理/派发/控制机制归 execution |
| `workflow` 中 Flow/Stage registry、`workflow/design`、`skill`、`capability` 资产部分 | `asset`；Registry 的规划持久部分归 `bot/planning` | 资产版本与 Task 生成快照区分；Snapshot/receipt/outbox 原子提交保持完整 |
| `workflow/planningstate`、`workflow/planningquality`、Planner candidate/finalization | `bot/planning` | 规划代次、候选与修正状态不并入执行 Run/Attempt；完整语义质量仍未实现 |
| `cowork` | `agents` + `execution` | 定义、触发、结果交付归 Agents；运行协调归 execution |
| `roleagent` | `asset/agent`、调用方用例及相应执行适配 | 资产、协作、会话和执行分别归属，不整体搬到 Marketplace |
| `developmentenvironment`、`machine*`、`environmentconfig`、访问相关包 | `sandbox` | 配置、机器状态和访问授权独立；HTTP handler 回 transport；执行路由归 execution |
| `runner`、`executionenvironment`、`localworkflow`、`runtime`、`serverless` | 按运行调用链核对后归 `execution`、`sandbox` 或产品用例 | 这些旧名称不证明同一职责，也不预设整个包存续；需逐项审计 |
| `iam`、`llm` | `identity`、`model` | 保留权限与模型策略权威；避免纯改名转发层 |
| `agentchannel`、`imbot`、`platformbot` | `channel` | IM locator 不是平台授权；提供方配置和用户绑定分别保留 |
| `workspaceexperience` | `userstate`、`bot/chat`、`model`、`connector` | 收藏/最近使用/通知、会话消息、模型策略、连接定义分别拆分，不能整体叫 memory |
| `documentsync`、`observability*`、`platformtelemetry` | `knowledge`、`observability` 的对应能力 | 文档内容权威与来源 Adapter 区分；运行观测不成为第二个执行权威 |
| `agentcowork*` | 已迁入 `bot/{identity,memory,governance}` 与 `agents/routine` | 不建立新 Agent Cowork 域；完整保留退出前仍需生效的授权/记忆/额度约束 |

没有列出的 package 仍按所有者与调用链判断；上表不构成整体删除或机械 `git mv` 指令。

## 旧助手体系的处置

必须区分三类事实：现行能力沿用旧名称；产品入口已退出但后台仍接线；代码确无调用。import 可达性只证明编译依赖，不能证明产品必要性；菜单不可见也不能证明后台无调用。

下表保留最初审计背景；四个包的当前实现及存量升级以上方“存量迁移与持久恢复实施”为准。

| 对象 | 已核对事实 | 后续审计与处置 |
| --- | --- | --- |
| `cowork` | 当前 Fusion Agents 调度编排的主要实现 | 归入现行 Agents 能力；名称与接口同步治理 |
| `agentcowork` | 旧助手实体；助手列表/详情路由已重定向到 `cowork/flows` | 逐项检查 IM 路由、Turn 绑定、身份和数据；不在目标架构保留同名产品域 |
| `agentcoworkgovernance` | 旧助手 Turn 接受与执行仍有额度校验 | 先明确现行授权和额度主体，再迁移或退役；不能删除安全约束后留下可达执行路径 |
| `agentcoworkmemory` | 旧助手 Turn 仍解析带作用域记忆工具 | 确认现行功能是否需要，保留范围内迁移归属；不得混入个人或工作区记忆 |
| `agentcoworkroutine` | 仍有调和器、渠道命令、事件入口与完成回写 | 对照现行 Agents 调度需求审计；需要的调度语义迁入 Agents，其余退出 |
| 旧助手前端页面及详情链接 | 列表/详情页面未挂正式路由；Team 与观测仍有旧详情链接 | 清理退出页面及错误跳转；先拆出被其他现行页面复用的 UI helper |
| `cowork/events`、`cowork/services` | 不在当前主导航，但正式路由仍注册 | 单独核查功能和消费者，不能按隐藏菜单判为死代码 |
| 旧管理 API、数据库表、历史 Run 标识 | 后端仍注册部分旧 API，用量仍按旧主体读取 | 盘点外部消费者、后台 worker 和存量关系，制定数据处置；不自动删库或保留无限期兼容 |

静态入口证据：`app.tsx` 的旧助手重定向；`workspaceagent/application.go` 的 `ConversationTypeAgentCowork` 分支；`cmd/control-plane/lark_channel.go` 的 `larkAgentCoworkResolver`；`main.go` 的 routine、记忆和治理装配；Team 与观测页的旧助手链接。运行接线存在不代表本轮证明了线上实际使用。

## 实施顺序与验收

| 阶段 | 工作内容 | 完成判据 |
| --- | --- | --- |
| 1. 明确权威与依赖 | 补齐功能/API/数据/后台任务地图；分离共用 Agent Runtime；区分规划/执行状态并拆清 Registry 职责 | 消费方不再为通用类型导入 Chat Application；规划 Snapshot/receipt/outbox 原子性不变；编译及边界检查通过 |
| 2. 分批整理 Control Plane | 按职责迁移 Bot、Agents、资产、环境和集成；业务规则回所属模块，main 只装配 | 每批保持行为可回归；无永久转发壳，API/生成合同一致 |
| 3. 提取 Runner 公共调度 | 先统一依赖判断、有界并发、完成驱动推进；两入口接入同一推进循环，保留现有产品策略 | 并行快慢分支、失败传播、取消与容量测试通过；祖先产物合同不变，未完成代码隔离前保留写节点约束 |
| 4. 收敛运行协调与恢复 | 统一 Run/Attempt 身份及事件语义；迁入共同派发/控制；为恢复补齐 journal、幂等、代际和旧事件拒绝 | 重复派发、失联/重启、晚到事件、恢复范围与外部副作用测试通过；不支持恢复的 Executor 明确拒绝 |
| 5. 清理旧体系 | 迁出仍需能力，移除无消费者入口、worker 和实现；历史数据单独设计处置 | 消费者与数据审计闭合，授权/额度/记忆不变量保留，旧引用和失效跳转清零 |

高置信无调用声明可在每阶段独立小批清理，不与目录搬迁及状态机改动混成一批。在初始 `8a13c549` 审计中，静态包图没有证明可整包删除的生产包，`go mod tidy -diff` 未显示可直接移除的依赖项。设计复核时没有修改依赖；实施时重新核查 Control Plane/Runner 的 tidy，只修正直接依赖归类，未移除模块；新增 planningstate/planningquality 均有实际调用，不能因体积小而当作无用包。测试辅助和生成代码不按生产 import 数判死。

未来实现须运行对应 Go 编译/vet/测试、`GOWORK=off` 与现有 `check-boundaries`/`make verify` 强制门禁；涉及数据验证迁移和恢复，涉及 Console 按其规范完成组件、类型、production build 和桌面浏览器验收。阶段性关键测试包括：Workflow 选择性恢复保留独立完成分支；Agents 触发去重及结果投递幂等；取消受理与实际停止区分；旧代际不可更新新运行；产品生成修正与执行重试不混淆。

设计阶段仅更新文档；后续第一批实施范围见上节，验证结果见任务 Review。尚未提交、推送或部署。

此前 [2026-09-23 架构审查](https://github.com/SkyMythos-ai/fusion-harness/blob/c5523d7af640fe1f535fe8de3e3da1e5583b05e2/context-kg/tasks/2026-09-23-architecture-review.md) 的设计债可作为调查入口；旧证据和行号必须重新核对，不自动视为本次已复现缺陷。
