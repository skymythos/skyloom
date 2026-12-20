---
type: Architecture Decision
title: System Skill 源码权威与动态物化
description: 定义 System Skill 的分发源码、授权选择、精确冻结与 Sandbox 物化边界。
tags:
- architecture
- skill
- sandbox
- codegraph
- deployment
status: stable
links:
- skill-marketplace-supply-chain
- sandbox-local-dag-runtime
- agent-execution-manifest-yaml
- local-orbstack-service-deployment-sop
updated: 2026-10-01
evidence_count: 12
---

# System Skill 源码权威与动态物化

## 2026-10-01 显式 Release 与默认 Skill 的等价归并

角色可以显式引用与 Harness 默认 Skill 相同的已发布 Release。先按冻结摘要下载和物化发布目录，再在原生 CLI 准备阶段比较完整文件集合、每个文件的字节内容与可执行位；仅完全等价的发布目录可以归并到内置默认入口。归并不改变原发布目录、版本、摘要或 CapabilityLock，下一轮物化也必须同时验证发布副本与默认副本等价。

同名但内容不同、缺文件、多文件、执行位变化或存在符号链接时仍明确拒绝；不能只根据名称、版本或入口文件相似而跳过 Skill。此修复针对两个入口安装同一默认 Skill 导致的 `session_start_prepare_failed`，不引入 Marketplace 选择回退。

[等价校验与原生默认安装](../../../libraries/harness/systemskills/materialize.go)由[内置技能契约与摘要测试](../../../libraries/harness/systemskills/types_test.go)验证；[角色物化与真实原生 Manager/ACP fixture](../../../components/agent-runner/internal/execution/managed/system_skill_release_test.go)覆盖下一轮调用。测试进程返回回答不代表真实供应商模型验收，存量 Sandbox 运行版本需单独核验。

## 状态

2026-08-29 已确认目标合同，尚未完整实现或部署。下列 2026-08-29 决策替代本文原有“平台默认注入”“Workspace 同名遮蔽 Public”及任何运行期固定 Skill 名称或版本的表述；其余源码构建和 Bundle 安全约束仍有效。旧段落中的具体名称、版本、测试断言和已实现路径仅是历史实现证据，不能作为目标运行策略。

## 决策

### 根级资产是维护权威，Release 是执行权威

平台维护的 System Skills 按内容语言保存在仓库根级 `ai-artifacts/<language>/skills/`，当前语言树为 `zh-CN` 与 `en`。每个 Skill 源目录包含 `SKILL.md`、`manifest.yaml` 及可选的 `scripts/`、`references/` 和许可证；各语言目录的 `catalog.json` 记录该语言 Skill 的版本和分发 ZIP 路径。中文维护输入位于 `ai-artifacts/zh-CN/skills/`，英文维护输入位于 `ai-artifacts/en/skills/`。除下文两项默认系统技能外，它是分发资产数据，不定义 Task、Flow 或 WorkNode 的运行期默认集合。已发布内容变化时必须升级 SemVer，不能用相同版本覆盖 Release。

源目录是仓库内维护输入，不是管理员交付单位。共用 `ai-artifacts/scripts/build-zips.py` 按每个 `ai-artifacts/<language>/skills/catalog.json` 确定性生成 `ai-artifacts/<language>/skills/zips/<name>.zip`；`--language` 可选地限制单个语言树，`--output-dir` 指定分发根目录，输出保留 `<language>/skills/zips/` 层级。生成目录由仓库 `.gitignore` 整体排除，源目录与 catalog 才是版本化权威。文件名可被现有 Console 正确推导为 Skill name，ZIP 根目录直接包含 `SKILL.md`，脚本文件保留可执行位。管理员只需在 System Skills/Marketplace 页面导入本地生成的对应 ZIP，检查文件工作区 Draft 后显式 Publish，不需要手工压缩。

语言目录用于源码发现和内容标签，不是发布授权、运行时参数或自动发布选择。它不得写入严格的 Agent content/schema，也不改变 Planning Tools 的实时授权、Release 选择或 CapabilityLock；同名翻译将来如需同时导入，必须使用不同资产名。本轮不定义翻译流程或新的 locale 运行时合同。

构建脚本拒绝隐藏内容、`__MACOSX/`、`.DS_Store`、AppleDouble `._*`、Windows Explorer 元数据、符号链接、非普通文件、catalog/frontmatter 名称或版本不一致以及超过生产限制的输入。仓库合同测试再枚举每个分发 ZIP 的真实条目，并使用生产 `capability-bundle.Compiler` 解包编译，证明根级直接存在 `SKILL.md`、不存在额外 Skill 名包装目录或平台元数据，且满足与实际上传相同的 frontmatter、安全路径、大小和权限规范。通用 ZIP 完整性检查不替代该导入合同。

`ai-artifacts/` 随代码和部署包交付；两项默认系统技能在构建时生成 Harness 内置载荷，Control Plane 启动仍不自动发布 Marketplace 资产。现有 Bundle Compiler、Registry、BlobStore、CAS 和审计合同保持不变。

资产可见范围和维护权遵循[资源保存与可见性](/business/resource-lifecycle.md)。同一 `kind + name` 在 Marketplace 全局唯一；不同 Kind 可同名。名称只是搜索与展示键，执行引用必须带 `kind + asset_id + scope + version + digest`，不得以 Scope 遮蔽或源码优先级替用户选择同名候选。

### 动态选择与物化

智能编排模型只能通过八个只读 Planning Tools 发现资产：`flow.search/get`、`worknode.search/get`、`skill.search/get`、`mcp.search/get`。每次调用都由 Control Plane 注入当前 Principal 和目标 Workspace；服务端按实时授权过滤后才返回候选，禁止用名称、版本或错误差异探测无权资产。`search` 返回可引用的摘要，`get` 返回选中 Release 的合同、兼容性、Scope、Tag、精确版本与摘要。

`latest` 只在查询/选择时解析一次，Planning Proposal 立即保存精确版本和 digest。Preflight 以同一用户、Workspace 和精确引用再次授权、验证兼容性、DAG、预算与安全策略，然后将 Flow、WorkNode、Skill、MCP 写入不可变 Proposal Snapshot、TaskSpec 与 CapabilityLock。Capability Materializer 仅下载并校验该锁定的 Bundle；Sandbox 不读取 Git checkout、`ai-artifacts/` 或浮动 Tag。

Marketplace 生产选择逻辑不得写死任意 Flow、WorkNode、Skill 或 MCP 的名称、版本、别名或默认集合；两项随 Harness 交付的默认系统技能是用户明确确认的例外，不属于 Marketplace 选择回退。用户选择的 Skill/MCP 只能引用 Planning Tools 返回的、已发布且当前用户有权引用的 Release；模型不得伪造引用。Task-scoped Flow/WorkNode 可以由模型生成，但不自动写入 Registry，也不自动覆盖同名资产；只有获授权维护者明确选择后，才能作为现有资产的新 Draft 或版本。

没有满足任务必需合同的已授权 Skill/MCP 时返回结构化 `capability_gap`；模型或只读 Tool Loop 失败时返回可重试 `planning_failed`。两者都不得创建 Sandbox，也不得退回到源码内置 Flow、WorkNode、Skill、MCP 或 Catalog Agent。用户显式选择一个有权 Flow 时，可以跳过模型规划，但仍须经 `flow.get`、Preflight 和冻结。

### 冻结后的生命周期

权限决定创建引用时是否可选择；冻结成功后，Tag 移动、Deprecated 或用户后续失去目录权限都不改变该 Task 的 Release、Retry、Rework、Restore 或审计可复现性。Yank 禁止新的选择；紧急阻断已冻结或运行中资产必须使用独立的安全撤销机制，不能改写 CapabilityLock 或历史引用。

### Skill 与 Toolchain 同时验收

某个 Skill 如声明对 Runner 工具链的依赖，镜像、物化和运行时必须一并满足并验收；Skill Bundle 本身不隐含安装任意 CLI。该规则是通用合同，不能为某个具体 Skill 在 Provisioner、Runner 或镜像中建立名称/版本特判。

## 验证合同

以下是 2026-08-29 目标实现的最低门禁，尚未由本次 ADR 更新证明已完成：

- 八个 Planning Tools 必须对相同 Principal/Workspace 的实时授权返回一致的可引用集合；无权资产不得通过搜索、读取或错误差异泄漏。
- 测试必须证明 `latest` 在选择时解析为精确版本与 digest，Proposal、Preflight、CapabilityLock 与 Runner 重验一致；Tag 移动、Deprecated 和后续目录撤权不改变冻结 Task。
- 测试必须证明同一 Kind 跨 Scope 的名称唯一约束、不同 Kind 的同名允许，以及 Task-scoped Flow/WorkNode 不自动写入或覆盖 Registry。
- 测试必须证明 `capability_gap`、`planning_failed` 和显式 Flow 三种路径，且没有内置资产或确定性 Catalog 回退。

- 既有 `workflowartifact` 与 Provisioner 测试中“固定默认 Skill”相关断言属于待替换的历史实现测试；保留 Bundle 编译、上传、内容摘要和最小物化安全测试。
- System Skill 页面复用各语言 `skills/zips/<name>.zip` → 文件工作区 Draft → Publish 链，不存在启动 Bootstrap、后台 Importer 或直写数据库命令。
- `build-zips.py --check` 必须证明本地生成的 ZIP 与源目录字节级一致；Skill Workspace 资产合同必须在测试临时目录现场构建每个语言 catalog 的 ZIP，枚举根入口和平台元数据后再通过真实 `UploadZIP` 服务导入并核对 name/version，不能依赖 ignored 工作树产物。外部 ZIP 若把 Skill 包裹在额外顶层目录，或包含 `__MACOSX`、`.DS_Store`、`._*` 等条目，必须在 Bundle 上传边界失败关闭。
- 既有“管理员发布默认 Skill 后新建 Task”的登录态 E2E 描述属于待替换历史；目标 E2E 必须由当前用户以 Planning Tools 选择已授权资产，并验证其精确锁定和物化。

## 证据

- `ai-artifacts/README.md`
- `ai-artifacts/catalog.yaml`
- `ai-artifacts/zh-CN/skills/catalog.json`
- `ai-artifacts/en/skills/catalog.json`
- `ai-artifacts/scripts/build-zips.py`
- `ai-artifacts/<language>/skills/zips/`
- `ai-artifacts/zh-CN/skills/fusion-codegraph/`
- `libraries/capability-bundle/`
- `components/control-plane/internal/bot/planning/capabilityprovisioner/provisioner.go`
- `components/control-plane/internal/bot/planning/capabilityprovisioner/provisioner_test.go`
- `components/control-plane/internal/asset/skill/workspace/service_test.go`
- `components/control-plane/internal/asset/skill/workspace/`
- `components/agent-runner/internal/execution/supervisor/manifest_materializer.go`

## 相关页面

- [Skill Marketplace 多来源供应链](/technical/adr/skill-marketplace-supply-chain.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [AgentExecutionManifest YAML 合同与完整示例](/technical/adr/agent-execution-manifest-yaml.md)
- [Fusion 当前服务部署 SOP（OrbStack）](/technical/operations/local-orbstack-service-deployment-sop.md)


## 2026-09-13 系统 Skill 前缀与 CodeGraph 工具链

仓库维护和分发的所有系统 Skill 使用 `fusion-xxx` 名称；源码目录、`SKILL.md` 的 name、manifest、catalog 与 ZIP 文件名必须一致，构建时拒绝无前缀的系统资产。此约定仅约束仓库维护输入，不限制用户自行创建或导入的第三方 Skill 名称。改名后作为新名称资产显式导入、发布；不得重写已发布 Release、历史 CapabilityLock 或数据库引用。新任务通过授权目录选择新资产，旧引用继续指向原有不可变版本。

CodeGraph CLI 保留上游命令 `codegraph`。根 Dockerfile 在 `workflow-runtime` 全局安装 `@colbymchenry/codegraph@1.5.0`，`development-environment` 与 `release` 继承同一工具链；命令位于 `/usr/local/bin/codegraph`。完整镜像与本地 overlay 都在 UID 10001 下验证 `which codegraph` 与版本，运行期不依赖 Skill 安装 CLI。此处原有“Skill 不因 CLI 内置而自动注入”结论，由下文用户确认的两项默认系统技能决策替代。

本次现场确认运行中的个人开发机以 UID 10001 找到该命令；本地开发机与 Workflow 所用镜像在非 root、无网络条件下均完成单文件索引（状态 complete）。该证据不代表启动了新的真实 Workflow 业务执行，也不代表系统 Skill 已导入或发布。


## 2026-09-13 默认系统技能（当前决策）

用户明确要求 `fusion-codegraph`、`fusion-kg-query` 作为 System Skill 默认下发，Agent Sandbox 与 Agent Workflow 开箱可发现、按场景使用。此决策覆盖本文此前对这两项要求 Marketplace 发布、显式选择以及禁止固定默认集合的限制；其余 Marketplace Skill/MCP/Flow/WorkNode 的授权、发布与冻结合同不变。

中文根级 `ai-artifacts/zh-CN/skills/fusion-codegraph`、`fusion-kg-query` 是默认内容权威；`build-system-skills.py` 确定性生成 `libraries/systemskills/assets_generated.go`。仅这两个包随 Harness 二进制交付，源码、辅助文件和可执行位进入摘要；生成检查接入 Makefile check/test/build。无需复制 Skill 到 Dockerfile，也无需启动时读取仓库或联网下载。中英文分发 ZIP 仍可构建，但不决定默认注入集合。

统一安装器在开发机受管 CLI 配置、普通会话与侧聊、每个 Workflow WorkNode、委派执行的独立 home 准备阶段安装默认技能，覆盖 Codex、Claude、Pi。`skills/fusion-codegraph` 与 `skills/fusion-kg-query` 指向本 home 的内容摘要目录；保留用户其他技能及已有指令，以受管区块幂等添加场景触发说明，并记录 `.fusion-system-skills.json` 中的名称、版本、摘要。保留旧摘要目录用于追溯；同名非受管技能冲突或内置快照被修改时明确失败，不覆盖用户内容。现有运行进程不会凭源码变化热更新，新的 Harness 版本启动/恢复会话时才生效。

CodeGraph 默认用于实现定位、调用链和影响分析，随附 ensure_index.py 与查询手册；普通终端与新会话无需额外选择。KG 查询按执行环境选择入口：普通 Agent 会话使用每 Turn MCP 注入的 `knowledge_recall__v1`，只传 query/limit；Workflow/Task Sandbox 使用现有任务授权的 `fusion-knowledge search`。普通独立终端没有会话工具或任务身份时，应明确知识入口不可用，不把任务长期 token 写入用户全局环境。

默认技能不授予知识权限。普通会话查询仍按当前 Principal、组织与 Workspace、活动 Turn 复核，输出中的文档/版本/chunk 标识可引用，但不伪造 Task Recall evidenceId 或调用 Task report；Workflow 继续使用现有 Task delegation 与 Recall 证据上报。用户权限、数据库数据和历史 CapabilityLock 不被默认注入改变。


## 2026-09-26 CodeGraph 平台导航指令

本地 OrbStack 会话已安装 `fusion-codegraph`、CLI 可执行且 Skill 目录进入模型上下文，但 Agent 仍跳过导航流程直接搜索。默认安装和 AGENTS.md 触发说明只能证明能力可发现，不能证明 Agent 已执行。

代码导航的场景路由由 `libraries/systemskills.CodeNavigationInstructions` 统一维护，Skill 继续维护索引和查询步骤。Codex 的普通会话、侧聊、恢复会话与 Workflow ACP 启动通过 `CODEX_CONFIG.developer_instructions` 传入平台规则；相同规则同时写入受管 `config.toml`，覆盖 app-server 启动、Workflow 原生配置和受管终端。保留原生模型目录的 `base_instructions`，不把第三方模型默认提示词替换成平台规则。AGENTS.md 复用同一份规则；Claude/Pi 本次仍使用受管指令文件，未新增其原生 system prompt 通道。

定位未知实现、追踪调用链、架构/缺陷路径及影响分析必须先读取 Skill、准备索引并查询；已知文件读取、符号文本核对、文件名查找及纯文档/配置编辑可直接执行。只有取得 CLI 不可用、索引失败或覆盖不足的证据才回退。结束前要求 Agent 自检实际工具记录，缺少步骤先补齐；不能把未执行声称为不可用。相对脚本路径以 Skill 目录解析，避免在业务仓库寻找同名脚本。

执行证据分层：配置/子进程测试验证所有入口与恢复链路传递规则；真实 Codex + ACP + 本地 Responses fixture 验证最终模型请求中的 `developer` 消息包含平台规则，覆盖新建、切换模型、恢复和侧聊，并保持上游拒绝的失败语义。该验证不调用远端模型，不能证明真实模型每次遵守；结束前自检属于模型指令，不是 Harness 的语义强制拦截。通用 shell 命令不足以可靠判断搜索意图，因此不通过命令关键词封禁 `rg`/`grep`。

新规则随 Runner/Harness 二进制发布，已有运行进程不会热更新；必须由新版本启动或恢复会话才生效，不为更新指令中断正在执行的用户任务。

## 2026-09-26：个人指令与 Chat System Skill 组合

用户确认以个人指令加 System Skill 标记组合规则，不再新增独立的指令模板管理。以下是本次 Chat 正式实现的合同；独立 Task/Workflow 的 CapabilityLock 仍沿用上文规则。

- **个人维护权归 User。** `personal_instructions` 保存本人当前文本与启用状态，`personal_instruction_versions` 保存不可变版本。当前记录与历史在同一事务写入，以 `expectedRevision` CAS 保护并发；最多 6000 Unicode 字符，历史接口返回最近 50 版。恢复旧版以当前 revision 创建新记录。跨 Workspace 复用，但不允许管理员或其他用户代读个人正文；服务账号没有个人偏好。
- **System 配置归平台管理员。** 只允许公开且已发布的 Skill 标记 `system` 和 `enabled`；成员可读。配置与 Bundle Release 分开版本化，不改写发布内容。主 Agent 每轮将当时最新可用发布解析为精确 capability ID、version、digest，验证 Bundle 后冻结摘要与文件字节；配置停用或新版本发布不会改变已接受的 Turn。最多 32 项、合计 4 MiB 的冻结包，超限或解析失败显式拒绝本轮，不降级为空规则。
- **Chat Turn 是生效边界。** SubmitTurn 准入时冻结平台规则、已启用 System Skill、个人指令和当前绑定项目的指令，保存至 Turn。草稿和之后的保存不会改变排队中或运行中的 Turn；幂等回放采用旧快照。平台规则保留权限边界，项目明确约定优先于个人通用习惯；个人、项目和 Skill 内容都不能授予新权限。项目文件 `AGENTS.md` 仍由原生 CLI 按文件规则读取，不冒充平台已冻结的项目设置。
- **按需读文件有实际工具。** 主 Agent 的普通、原生和平台会话路径使用冻结快照，暴露本轮 `system_skill_read__v1` 只读工具；工具只读精确包内路径、按 Unicode 字符分页，并校验 Turn/Workspace。无 MCP bridge 时不得注入存在该读取能力的假象。标记 Skill 不安装 CLI、不执行包内脚本、不扩张凭据或工具权限。随 Harness 交付的基础 CodeGraph/Knowledge 规则继续属于平台层，与新增 Marketplace 自动加入配置独立。
- **协作成员继承用户习惯。** 主 Agent 委派按原始 TurnID 读取已冻结个人与项目来源；直接 @ 成员在准入时生成相同两类快照，随成员 Turn 的 SQLite 派发事务保存。回放保留原快照，独立 `InstructionContext` 上限 128 KiB，用户任务和已发布 RolePrompt 不修改；6000 中文字符的个人设置不会占用用户任务的 16 KiB 限额。成员尚无本轮 Skill 文件桥接，因此不向其注入 System Skill 可读声明；独立 Workflow 也不在本轮自动装配范围。
- **可视化保持来源准确。** 账号页提供编辑/启停、CAS 冲突保留草稿、版本恢复和按 Workspace 预览；项目设置复用已有项目指令；Marketplace Skill 详情提供管理员 System 配置；Chat 展示所选最新 Turn 快照和下一轮预览。历史无快照明确显示未知。配置来源组合不等于完整原生模型请求：CLI 固有指令、每轮工具描述和动态上下文仍由各运行适配器提供。原生路径将冻结来源作为本轮 Context 传入，不替换 CLI 原有 system/developer 指令。

实现入口：`internal/iam/personal_instructions.go`、`internal/capability/registry/system_skill.go`、`internal/workspaceagent/instructions.go`、`cmd/control-plane/chat_instructions.go`、`cmd/control-plane/managed_role_execution.go` 和 Console `ai-work-preferences-page.tsx`。Runner 对已有快照 Turn 不再追加实时项目 Instructions，避免排队期间项目编辑污染旧轮次。数据库启动会重放迁移，新增列与表必须可重复执行。

验证与发布状态见同日 [任务 Review](/tasks/todo.md)。源码实现、协议/存储测试和模拟 API 的正式前端验收不代表已部署，也不代表远端真实模型遵循率已验证。
