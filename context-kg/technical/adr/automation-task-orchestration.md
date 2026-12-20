---
type: Architecture Decision
title: Agent Automation 独立 Agent DAG
description: 定义 Agent Automation 的 Definition、Revision、Run、DAG 与 Runner 执行边界，并说明存量协议和数据兼容。
tags: [architecture, automation, dag, mcp, skill]
status: stable
updated: 2026-09-29
sources:
- id: automation-contract
  resource: /contracts/automation/v1/model.go
  title: 独立 Automation Definition Revision Run 合同
- id: automation-runtime
  resource: /components/agent-runner/internal/execution/automation/engine.go
  title: Agent DAG 依赖调度
- id: automation-service
  resource: /components/control-plane/internal/agents/service.go
  title: 发布、调用与持久化调和
- id: automation-journal
  resource: /components/agent-runner/internal/execution/automation/journal.go
  title: 公共执行 journal 与旧 JSON 导入
---

# Agent Automation 独立 Agent DAG

2026-09-29 术语与模块归属更新：旧产品名 `Cowork` 不再用于现行产品概念。现行执行能力称 Agent Automation，Control Plane 由 `internal/agents` 管理 Definition、Revision 与 Run，Runner 由 `internal/execution/automation` 管理运行状态，`internal/transport/automation` 仅适配 HTTP，`internal/bootstrap/workflow` 装配进程。新代码合同在 `contracts/automation/v1`。原 SQL 表名、已发出的 Run ID、历史 URL 和事件值仍按存量数据处理，不能通过文档改名推断迁移完成。Runner 模块边界见 [Agent Runner 模块归属](/technical/adr/agent-runner-module-boundaries.md)。

## 决策

Agent Automation 保留四步编排体验和 Input / Agent / Response 节点配置，拥有独立的 Definition、Revision、Run 与 Agent DAG。它不创建普通研发 Task，不读取 Flow Release，也不创建 AgentBot Conversation。

单节点是多节点图的子集：一个节点、零条边就是最小合法图。合同、页面、编译器、执行器和启动参数都不提供 `simple`、`single`、`multi` 或图形态 `mode`。新增和删除节点只修改同一张图；依赖由边决定，画布坐标不影响执行。

该 DAG 的能力锁只有 `skill` 与 `mcp`，不提供 Connector 对象、连接器目录、连接器节点或 Connection 字段。既有外部服务能力应发布为 MCP，操作说明应发布为 Skill。平台其他产品现有的 Git/OAuth 管理不属于这类数据迁移，不能把旧连接器记录直接解释为新的能力锁。

## 边界与执行路径

```text
Automation Console -> Control Plane agents Service
                                      |
                           Definition -> Revision (digest)
                                      |
                               durable queued Run
                                      |
                          Automation Worker / RemoteRunner
                                      |
               fusion-harness workflow --execution-engine=automation
                                      |
                   Agent DAG -> 独立 ACP Session / WorkNode
                              -> Skill + MCP + 节点环境变量
                              -> 校验结构化输出 -> 下游节点
```

Workflow 与 Agent Automation 使用同一个 Runner 二进制、ACP 协议实现、模型配置类型和能力归档安全提取器；各自保留 Task 身份、Flow Registry、任务 workspace、聊天历史与运行状态机。`--execution-engine=automation` 在装配 Workflow supervisor、Task 与 Git 交付服务之前进入独立运行路径。

Runner 的 `--execution-engine=workflow|automation`（环境变量 `FUSION_EXECUTION_ENGINE`）选择执行协议，不按节点数量分流。Control Plane 的旧 `--work-mode=all|workflow|cowork` 与 `/api/v1/cowork/*` 当前仍是存量启动/API 拼写；它们只定位旧入口，不代表现行产品术语，也不能替代当前授权。

## 合同与发布

- `Definition`：Workspace 内稳定 ID、名称、说明、草稿 revision、激活方式和 `workGraph`。
- `workGraph`：`workNodes` 和 `edges`，无图形态字段。最多 64 节点、512 条边。
- `WorkNode`：Input 字段与来源、Mustache Prompt、精确模型选择、fallback、Skill/MCP 精确版本、环境变量、超时、重试、Output 字段。
- `Revision`：不可变的完整 Definition、能力 SHA-256 锁、digest、发布时间。发布排序节点与边后计算 digest；运行重新校验冻结内容，拒绝篡改。
- `Run`：独立 ID、发布版本及 digest、输入、状态、节点结果、创建者和时间。列表返回摘要，详情读取节点输出。

输入来源用 `task:<parameter>` 表示本次 Automation 调用参数（不是普通 Task ID），用 `worknode:<id>:<output>` 表示可达上游的声明输出。没有显式来源时，按同名调用参数读取。支持 string、string[]、number、boolean、object；要求类型、必填约束、字段名一致，不接受未声明输入/输出。每份结构化值最多 64 KiB。

发布检查重复 ID、自连接、重复边、环、不可达输入、输出声明、类型兼容、模型访问权限、Skill/MCP 精确 release 和 digest。未完成的模型与提示词配置可以保存草稿，不能发布。所有节点使用同一校验过程。

## 持久化与运行

存量 `cowork_dag_definitions`、`cowork_dag_revisions`、`cowork_dag_runs` 表名暂保留为持久兼容标识。草稿通过 `expectedRevision` 做 CAS；发布锁定草稿版本并保存不可变快照；运行按 `(workspace, actor, idempotencyKey)` 唯一约束，相同键且不同请求返回 409。

运行先写入 `queued`，Worker 才向指定 Workspace 的 Automation Runner 发起幂等启动。可运行节点有界并行，默认 4；失败阻断依赖后继，不中断无依赖分支。每次尝试有超时，最多 3 次重试；模型池顺序先主模型、后 fallback，每个模型使用相同重试上限。仅通过 Output 校验的结果可供下游读取。自动重试可能重复外部副作用，MCP 服务应使用业务幂等键。

取消先持久化 `canceling`，Runner 接到提前取消时保存 tombstone，因此延迟到达的 Start 不能执行。数据库条件更新阻止取消被迟到的完成覆盖，也阻止终态回退为运行中。

Runner 现以 `execution/state` 的公共 SQLite journal 作为唯一运行事实；旧 JSON checkpoint 只导入一次并保留原文件。Run、Attempt、事件、投影与命令回执按执行代次和 writer fence 处理。进程中断且副作用未知时不能自动重放；只有已验证可恢复的未调用节点可经带 `CommandID` 的恢复命令继续。重复相同 Run ID 读取原事实，输入或版本不同的同 ID 请求返回 409。状态卷须持久化且每个 Workspace 的 writer 所有权须唯一。

## 能力与环境变量

每个节点选择 `name@version`。发布和调用均以当前用户权限解析能力；调用时重新解析结果必须匹配已发布 digest。独立 Runner 只接受预先分配的同 digest 能力：Skill 归档再次校验 SHA-256 并安全解包；MCP 仅装配已分配的 HTTP/SSE 端点，ACP Agent 必须声明相应传输支持。

节点环境变量有两种形式：

```json
[
  {"name":"REPORT_LANGUAGE","value":"zh-CN"},
  {"name":"REPORT_API_TOKEN","valueFromSystemEnv":"COWORK_REPORT_TOKEN"}
]
```

只有 `FUSION_AUTOMATION_ENV_ALLOWLIST` 列出的来源可解析。未分配或缺失来源直接失败；Secret 应使用引用，不能作为明文写进草稿。`FUSION_` 目标变量保留给运行时。节点子进程不继承 Runner token、全部模型凭据或其他宿主变量，只继承 PATH/LANG/LC_ALL/TZ，加独立 HOME/TMPDIR、显式节点变量和本节点模型设置。模型驱动的设置优先于节点同名变量。

进程隔离不替代 OS 沙箱：Automation Runner 应运行在独占、低权限的 Workspace 容器内，不应与 Control Plane/AgentBot 挂载同一凭据目录。ACP 会运行模型生成的工具操作，Runner 不能部署在持有其他租户凭据的宿主进程中。

## 接口

所有 Control Plane 接口使用当前登录身份与 Workspace 授权；Viewer 不能保存、检查、发布、启动或取消。Automation 域处理 CAS 与调用幂等，避免通用 HTTP 响应缓存绕过当前 Workspace 权限检查。

| 方法 | Control Plane 存量路径 `/api/v1/cowork/` 后缀 | 用途 |
|---|---|---|
| GET | definition-list / definition-get | 定义查询 |
| POST | definition-save | 保存草稿，expectedRevision |
| POST | definition-check | 检查未保存图及能力权限 |
| POST | definition-publish | 冻结指定草稿版本 |
| GET | revision-get | 读取发布版本 |
| POST | run-create | 指定 revision、inputs、Idempotency-Key |
| GET | run-list / run-get | 独立运行及节点状态 |
| POST | run-cancel | 请求取消 |

Runner 现行的 `/automation/runs` 与 `/automation/runs/:id` 使用独立 Bearer token 和固定 Workspace；旧 `/cowork/runs` 不再接收请求。远程连接必须 TLS，回环地址允许 HTTP；禁止自动跟随重定向传递 token。

## 当前交付与后续边界

已实现独立有限 DAG 的编辑、草稿保存、检查、发布、手动/API 调用、并行调度、结构化输出、状态查询、取消、环境注入与 MCP/Skill 物化。Console 源码视图是同一图的只读投影。新建/编辑不读取 Serverless 迁移记录，Run 详情不跳转普通 Task。

定时调度、事件订阅管理和常驻 Service 的 Lease/Generation Controller 尚未实现；发布 `activation=schedule` 会被拒绝，也不能把周期性 Job 伪装为常驻实例。页面当前提供手动与事件 API，Services 明确显示未接入；发布服务类型会拒绝。旧 Serverless/Flow 数据没有自动转换或覆盖。

模型和能力当前由部署者给独立 Workspace Runner 预分配，不会自动从现有 Workflow Task 租约装配。缺少独立 Runner 配置时 API 返回 503，不回退普通 Task。Runner 配置的现行字段见 `internal/bootstrap/workflow/automation.go`；旧 [部署说明](../../../components/agent-runner/docs/automation.md) 仅作历史资料，以本 ADR 与当前代码为准。
