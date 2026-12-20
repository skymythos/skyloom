## 2026-11-24

### 编排节点直接配置与雇佣员工互斥模式

以[编排节点执行模式与环境实际值](agent-orchestration-modes-and-environment-values.md)替换原仅允许雇佣 Employee 的编排规则：Automation（单步与多步 DAG 混排）、Task Node 与 Task Flow 均默认支持直接配置（Prompt + Skills + MCP + Model），并保留与按需雇佣 Employee 的单节点互斥、快照冻结及环境/凭据隔离契约；Console 统一复用单列 `Skills` / `MCP` 多选器，Task Node 采用居中单列上下布局。

## 2026-11-12

### 环境实际值与能力取值来源分离

以[环境实际值决策](agent-orchestration-modes-and-environment-values.md)替换允许环境变量新增引用链的旧决定。个人与 Automation 共用名称和值的维护合同，后端拒绝引用写入，运行组装保留实际文本；存量引用无损兼容。

### Employee 编排与环境显式取值

新增[Employee 编排与环境显式取值](agent-orchestration-modes-and-environment-values.md)，记录统一员工来源、显式取值、个人与工作区隔离、可用能力名单及版本更新边界；删除被完全替代的“环境只提供配置值”决策，历史由 Git 保留。部署与真实上游业务验收另行进行。

## 2026-11-02

### 主会话持续交互与后台工作分离

新增[项目主会话持续输入与独立停止](project-main-continuous-input.md)，记录以同一原生执行接收补充、区分接收与消费、固定主运行器及仅停止协调轮的选择和被否方案。旧协调与个人项目决策仍保留其独立上下文和授权范围；本地实现与受控验证不冒充部署或真实外部模型验收。

## 2026-10-26

### SkyBot PDE 可观测链路修复

在 [可观测方案第 20 节](task-agent-observability.md#20-2026-10-26-skybot-pde-执行链路接线) 记录新会话执行的 SQLite outbox、owner-scoped 后台 PG Run 投影、标准 OTel recorder 与受控 Runtime 升级出口配置。逐调用用量与终态零占位的语义已修复；Trace 仍为尽力导出，未部署与真实模型验收不冒称完成。回归合同见 [采集用例](../../quality/test-cases/skybot-observability.md)。

## 2026-10-23

### 原生 CLI 运行时上下文观测数据来源草案

新增 [原生 CLI 上下文观测 ADR](native-runtime-context-observation.md)：按结构化事件、transcript 回填、适配器 patch、网关代理分层取数；定义运行时的能力声明、归一化 `ContextExchange`、采集时序与内容治理。同日按锁定版本完成一轮只读调研并修订：Claude 的 system prompt、tools schema 与最终 wire 改为可由 OTel `raw API bodies` file 模式获得，transcript 明确降为回填而非解析合同；Codex 0.147 已有 hooks 与 `session_meta.base_instructions`，tools schema 确认为不落盘的硬缺口。本文仅为设计草案，未实施、未部署、未验收；字段级核对仍需 P1 spike，实施计划待批准后另记入任务记录。

## 2026-10-19

### Fusion Bot 页面预览决策收敛

新增 [路径预览 ADR](fusionbot-path-preview.md)，统一记录单一 Console 域名下的 Sandbox HTML 文件与 Web 端口预览合同；删除已被新决策替代的内嵌预览方案。保留 [项目 IDE 与文件协作 ADR](fusionbot-project-ide.md) 中 IDE 独有的工作区、生命周期、文件定位与草稿保护合同，移除其旧独立域预览内容并指向新 ADR。历史验证报告已标注其旧独立域证据范围；本次代码已实现但未部署，云端业务验收未完成。

## 2026-10-02

### 数字员工闭环与正式交互补齐

在 [统一方案第 20.6 节](https://github.com/SkyMythos-ai/fusion-harness/blob/e8ce8d87f7390f388db06bdde0ef6818e7cbc3f3/context-kg/technical/adr/digital-colleague-learning-and-formation.md#206-闭环复核后的增补) 记录后续实现：Root 首个专业员工、语义职责/方法分组、固定多 Skill 及去重、既有员工完善、真实长期原话与来源、Hosted/Task 终态引用及冻结来源、正式员工/群生命周期 UI、runtime.usage 和受权 SSE 水位通知。角色 Lark/Slack 群桥接沿本人身份与原执行链；持久入站引用支持崩溃恢复、正常凭据轮换和上下文变化拒绝。Task 多次执行记录使用独立证据身份并链接原任务。保留单目标职责、共用历史起点和无法可信归因的运行遥测边界；真人模型/IM 与部署另行验收。

### 数字员工与 GroupChat 正式技术实现

将 [统一方案第 20 节](https://github.com/SkyMythos-ai/fusion-harness/blob/e8ce8d87f7390f388db06bdde0ef6818e7cbc3f3/context-kg/technical/adr/digital-colleague-learning-and-formation.md#20-2026-10-02-技术实现与证据) 更新为本轮正式 Control Plane、Runner 与 Console 实现记录：固定员工身份、文件经验与真实方法采用、可恢复形成发布、受权群日志/投影/执行屏障、原 Work 群受众和多人具名 UI。真实 PG/S3、race、生成契约、Console 全量测试及四档桌面通过；真人模型/工具与真实 IM 群业务、部署与存量升级尚未验收。保留并行内容和全量门禁既有阻断。

### 数字员工与群协作方案统一整理

将 [最终方案](https://github.com/SkyMythos-ai/fusion-harness/blob/e8ce8d87f7390f388db06bdde0ef6818e7cbc3f3/context-kg/technical/adr/digital-colleague-learning-and-formation.md) 整理为统一产品/工程基线：前置员工成长与群协作两条主线、对象关系和数据权威矩阵；群聊天按身份、消息、补齐、权限和目录组织，前端按页面落点及群增量交互组织。保留已确认形成/验证/版本/幂等合同及原章节深链，补明两条实施路径依赖；未改变产品规则或扩大代码同步范围，仅文档整理。

### GroupChat 聊天上下文一致性增补

更新 [最终技术方案第 11/14.3 节](https://github.com/SkyMythos-ai/fusion-harness/blob/e8ce8d87f7390f388db06bdde0ef6818e7cbc3f3/context-kg/technical/adr/digital-colleague-learning-and-formation.md)：IM/Web 对应同一 GroupChat，共享日志独立于个人 Sandbox；定义受权快照、增量游标、持久 ACK、执行前水位屏障、运行中冻结、撤权及消息/投递去重。补齐多人多 Agent 群 UI、迁移和 GC1–GC3 验收；同步个人会话与角色 IM ADR 的存储范围。用户明确排除代码/仓库/目录同步及强制交接；仅更新设计，新增合同待实施。

### 专业数字员工最终技术与 UI 方案

新增 [最终技术方案](https://github.com/SkyMythos-ai/fusion-harness/blob/e8ce8d87f7390f388db06bdde0ef6818e7cbc3f3/context-kg/technical/adr/digital-colleague-learning-and-formation.md)：在既有 Work、文件记忆/EverOS 与固定 Release 上贯通长期 EmployeeID、逐轮证据、验证采用、主动/自动分层形成、幂等恢复、个人员工自动调度、共享升级与失效治理。第 14–16 节定义我的 AI、紧凑全宽员工页面、具名气泡、完整 Composer、累计出现的运行实况、Marketplace/IM 入口，以及前端状态/路由/共享原语/桌面门禁。同步协作、文件记忆与 UI ADR 中相关旧规则。仅文档设计，不代表新增实现、部署或真实业务验收。

### 本人 Profile 配置命令

`POST /api/v1/role-im/profiles` 把登录主体的 Skill/MCP/连接选择写入 `role_use_profiles`。能力引用和 release digest 取自已发布角色，capability digest 由这些引用计算，更新使用 revision CAS 并只插入新版本。已冻结的登记和参与者继续按原能力摘要准备，新的 Root 才解析新版本。请求不能提交 owner、可信摘要或 Secret。真实供应商发送和付费模型仍未执行。

### 本人连接实物化与同一会话双端

`WriteShareSnapshot` 只把 TrimSpace 用于非空校验，选中回复按原文字节保存。同一角色的不同 Skill、Remote MCP 和连接经既有能力准备、连接授权和一次性 SecretLease 进入本人 Runner 执行；缺权或撤权持久化为 blocked，授权响应丢失不记成 ready。密钥不进入 Profile、能力锁或日志。控制面 IM 入站经 `LocalConversationRepository` 写入 Runner 子进程 SQLite，同一仓储完成 Web 列表、详情、续聊、问题、审批、取消和跨 Bot 一次受理。真实供应商发送和付费模型仍未执行。

### 分享恢复、回复队列和本人连接凭据

分享命令先在 PostgreSQL 冻结完整身份，再用确定的 message id 写群快照。拒绝不会改另一个授权群。`ReadShareSnapshot` 按消息主键读取。发布、讨论和继续都把已核验正文交给既有 role ingress 回复队列；success 不重发，unknown 只查询原回复。带连接槽的 Remote MCP 经一次性 SecretLease 注入本次执行，密钥不进入锁、Profile 或 allowance。控制面进程对同一 Runner SQLite 覆盖了列表、详情、续聊、问题、审批、取消和跨 Bot 去重。真实供应商发送和付费模型仍未执行。

## 2026-10-01

### 自动角色协作独立实现基线

复制已确认的 [Web 与 IM 自动角色协作方案](fusion-bot-led-web-im-collaboration.md) 到 codex/fusion-bot-web-im 独立 worktree，作为后续 P0–P5 实施基线；尚未派发实现任务。

### Fusion Bot 会话、Work 与双端协作合同收敛

完善 [Web 与 IM 自动角色协作方案](fusion-bot-led-web-im-collaboration.md)：固定每人的 RootBot，允许零专业成员开始；澄清同一角色的个人 Skill/MCP 配置；定义会话到 Work 和成员上下文的路由、IM 会话默认同步本人 Web、可信跨 Bot 续接及人为 share 的群上下文边界。补齐招募/派发与完整收尾、成员替换历史、需求变更同步、产物版本审查、接口增量、迁移与故障验收；本次仅更新技术文档，不代表实现或真实业务验收。

### Fusion Bot 主导的自动角色协作技术方案

新增 [Web 与 IM 自动角色协作方案](fusion-bot-led-web-im-collaboration.md)：明确 Fusion Bot 默认主协调者、自动招募、角色使用配置、IM 参与及跨端路由，列出可靠事务、迁移、实施阶段和验收边界；本次仅生成方案。

### 运行环境移除 Workspace 覆盖设计

更新 [平台统一运行配置决策](workspace-sandbox-runtime-overrides.md)：按用户要求移除 Workspace 覆盖与继承交互，三个运行时各自维护平台配置；保留旧方案为历史，明确正式页面、覆盖读写与解析代码尚未清理。

### Agent Hub 收敛为 Fusion 托管角色

新增 [当前角色托管决策](agent-hub-managed-roles-only.md)，覆盖旧方案的 A2A 目录与新接入范围，记录公开 API、新推荐、历史兼容及未部署边界。
