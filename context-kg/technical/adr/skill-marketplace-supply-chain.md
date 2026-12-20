---
type: Architecture Decision
title: Skill Marketplace 多来源供应链
description: 定义 Git、ZIP 与平台编辑器的 Skill Bundle 编译、发布和物化供应链。
tags:
- architecture
- marketplace
- skill
- git
- bundle
status: stable
links:
- agent-generated-flow-lifecycle
- skill-marketplace-product
- architecture-overview
- sandbox-local-dag-runtime
- system-skill-source-and-sandbox-injection
updated: 2026-08-25
evidence_count: 17
---

# Skill Marketplace 多来源供应链

## 状态

Implemented；OrbStack 运行时验收部分完成。

本文的 Skill 编译、来源、Bundle、同步和 Sandbox 物化合同继续有效。现行 Skill 资源保存、可见性及维护权限见[资源保存与可见性](/business/resource-lifecycle.md)。本文其余 Scope、发布与安装内容记录当时的实现和设计。

## 背景

现有 Capability Registry 已有 PostgreSQL Metadata Repository、Draft CAS、不可变 Release、Tag 和内容寻址 Blob，但 Skill 只能由浏览器把 ZIP 编码为 Base64 后保存。摄取校验与 Sandbox Materializer 各自实现 ZIP 规则，存在“可发布但不可物化”的漂移风险，也没有 Git Source、平台文件工作区和长期同步凭据。

Marketplace 一级入口未来同时承载 Flow、Skill 与 MCP，但本文只定义 Skill Bundle 供应链。Flow 是编排 Stage Invocation 的过程资产，不是 Capability Bundle，不复用 `SkillBundleCompiler`、Materializer 或 Git Source 自动发布合同；其 Agent 生成、固化、验证和发布生命周期见 [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)。

平台维护的 System Skill 不以 Go 字符串或 Console fixture 作为源码。其代码权威、人工 ZIP 导入、默认 Task 冻结及 Sandbox 工具链见 [System Skill 代码权威与 Sandbox 默认注入](/technical/adr/system-skill-source-and-sandbox-injection.md)；发布后仍复用本文的 Compiler、Registry Release 和 Materializer 合同。

## 决策

### 来源保持独立表示

Git、ZIP 和平台编辑器不共享 Draft 持久化模型：

- Git 保存 Source 配置、Resolved Commit、发现路径和同步状态。
- ZIP 保存原始上传证据，并派生 Platform-owned Draft。
- 平台编辑器保存带 Revision 的 Draft 文件与目录。

三者只在发布边界提供 `BundleInput`，由 `SkillBundleCompiler` 生成同一 Skill Bundle Contract 下的确定性制品。

### SkillBundleCompiler 是深模块

`SkillBundleCompiler.Compile(BundleInput)` 隐藏路径规范、重复项、文件类型、符号链接、文件数、大小、Frontmatter、脚本权限、确定性 ZIP 和摘要计算。Git Tree、ZIP 与 Platform Draft 是三个 Adapter。

Sandbox Materializer 复用同一模块的安全 Extract；接口保证“Compile 成功的 Bundle 必须可 Extract”，而不是在摄取与物化处复制规则。

### Git 同步

`SkillSyncCoordinator` 封装发现、锁、版本生成、逐项发布和批次汇总：

- 支持单项/批量手动同步和定时轮询。
- 同一 Source 不允许重叠运行，失败采用退避和抖动。
- 每个 Skill 原子发布，批次不提供跨 Skill 事务。
- 仓库 SemVer 优先；缺失时从 Commit 时间与 SHA 生成幂等预发布版本。
- Commit 与路径未变化返回 Unchanged；路径消失返回 Removed/Source missing，不删除历史 Release。
- Git 同步后自动发布并移动 `latest`，相同版本不同摘要必须失败。

### 身份与版本

- Capability ID 由平台首次创建时生成并保持不变。
- Scope 内 `SKILL.md` Frontmatter 的 `name` 唯一。
- Git 路径移动通过显式重新绑定保持 Capability ID，不靠路径猜测身份。
- Release 保存 Source Snapshot：Git Commit/Path、Upload Digest 或 Platform Draft Revision/Tree Digest。

### 凭据

每个部署级 Git Service 保存一个平台级只读 Token，使用与成员 Token 分离的加密记录、Revision、轮换和连通性检查。Git Source 只保存 Git Service ID；Token 不返回调用方。

### Bundle 存储

BlobStore Seam 保留 File Adapter 用于开发，并增加 S3-Compatible Adapter 用于生产。Registry 只保存对象摘要、大小和位置；OrbStack 至少使用持久卷 Adapter，正式权威不得落在 `emptyDir`。

### ZIP 批量导入

Console 允许一次选择多个 Skill ZIP，但批量只是一层客户端编排，不引入跨 Skill 事务或新的宽接口。浏览器按选择顺序逐包调用既有上传 Adapter；每包独立创建或刷新同一 Scope/name 的 Platform Draft、保留原始摘要并经过同一 `SkillBundleCompiler` 安全检查。刷新先读取当前 Draft Revision，再以该 Revision 执行 CAS 保存；Draft 已存在本身不是冲突，只有读取后发生并发变化才返回 409。已发布 Release 保持不可变，不受 Draft 刷新影响。

批次采用局部成功语义：单包失败只记录该文件的错误并继续处理其余文件。单文件上传成功后继续进入文件工作区；多文件批次保留逐项状态和成功/失败汇总，批次完成后统一刷新 Skill 目录，由管理员分别检查和发布 Draft。

Skill 目录是 Registry Capability 与 Authoring Workspace Draft 的合并视图。Control Plane 提供按当前身份过滤的 Draft Summary List：System Admin 只能看到其可管理的 Public Draft，Workspace Admin 只能看到对应 Workspace Private Draft，普通成员不读取未发布 Draft 元数据。Console 按确定性 Capability ID 去重；同 ID 已进入 Registry 时使用 Registry 行，只有 Authoring Draft 时显示 `draft` 并提供编辑、发布和 Draft CAS 删除。Draft 内容继续存于 Skill Workspace，不能通过页面内存或伪造 Registry 记录维持可见性。

列表中的发布是 Authoring Workspace 生命周期快捷入口，不是第二套 Registry 写路径。只有当前身份可管理的未发布 Draft 显示发布动作；点击后用共享确认 Dialog 明确 SemVer Release 不可变语义，再以 Draft Summary 的 Revision 调用 `capability.skillDraft.publish`。服务端继续负责 Bundle 编译、版本一致性、Registry Draft/Tag CAS、Release 冻结与 `latest` 移动。成功后 Console 同时刷新 Draft 与 Registry 查询；失败时保留确认上下文，不允许前端乐观伪造 Release。

上传 Scope 必须由权限矩阵驱动：System Admin 管理 Public，Workspace Admin 管理对应 Workspace Private；一类权限不隐式包含另一类。创建页只展示当前身份可管理的 Scope，并在仅有一种权限时直接默认该 Scope。显式 `workspaceMemberships` 是私有管理权权威，空数组不能由旧兼容字段 `isAdmin` 覆盖。

Multipart Handler 保留错误分类：无权限为 403、上传期间发生 Draft Revision 并发冲突为 409、请求或文件超限为 413、Bundle 校验失败为 400，未知服务错误为 500。Console 将状态转换为文件级可操作提示，不把权限错误伪装成 ZIP 内容损坏，也不把已有 Draft 误报成必须删除的冲突。

### Skill 与 MCP 查看、删除

Skill 与 MCP 共享 Capability 资源列表动作合同：名称和“查看”动作都进入稳定深链接；Skill 详情提供 Bundle 文件证据，MCP 详情只展示 Owner、Scope、连接定义、不可变 Manifest 与版本历史，不伪造文件浏览器。

删除是受权限和 Revision CAS 保护的生命周期动作。Public Capability 只允许 System Admin 删除；Workspace Private 只允许对应 Workspace Admin 删除，Console 隐藏无权限动作，Control Plane 仍独立鉴权。已发布 Capability 删除后清空 Draft 与 Tag、Yank 所有 Release，使其退出目录和新 Task 解析，但保留不可变 Release 元数据及内容寻址 Skill Blob，供历史 Task 按 Capability ID 与精确版本读取证据。只有从未发布过 Release 的 Draft 才物理删除 Metadata；Blob 仍由独立的内容寻址回收策略管理。

## 安全约束

- 根目录只要求 `SKILL.md`；兼容 `manifest.yaml`，可选 `fusion.yaml`。
- 禁止绝对路径、路径逃逸、重复路径、Symlink、设备文件、`.git/`、`__MACOSX/`、`.DS_Store`、AppleDouble `._*` 与 Windows Explorer 元数据；仅含嵌套 `<name>/SKILL.md` 而没有根级入口的 ZIP 作为错误包装失败关闭。
- 在线编辑 UTF-8 文本；二进制只允许上传、下载、替换和删除。
- Release 详情文件浏览器只读取 UTF-8 文本；二进制在目录树中仅暴露路径、大小、Mode 和类型，不通过详情 RPC 返回 Base64 正文，也不提供浏览器预览。
- `scripts/` 发布时赋确定性可执行权限，但 Control Plane 不执行脚本。
- 脚本只在冻结 Release 物化到 Task Sandbox 后运行，并继承 Stage 权限。
- 平台 Token、Secret、Password、API Key 不得进入 Bundle。

## 替代方案

### 统一持久化为文件树

拒绝。它把统一发布契约扩大为统一来源模型，迫使 Git 与 ZIP 丢失原生证据和同步语义。

### Sandbox 运行时从 Git 拉取

拒绝。它破坏 Task 的精确版本与摘要冻结，并把外部凭据和可用性泄露到运行时。

### Git 与平台双向编辑

拒绝。它需要处理提交身份、分支、冲突和写权限，使 Marketplace 演变为 Git IDE。

### Git 变化覆盖既有 Release

拒绝。Release 必须不可变；重复版本与不同摘要是同步错误。

## 验证

- Compiler 合同测试覆盖三类 Adapter、确定性、路径攻击、文件限制、脚本 Mode 和 Compile/Extract Round-trip。
- Coordinator 测试覆盖批量局部失败、幂等、并发锁、Missing、退避与自动发布。
- PostgreSQL 测试覆盖 Source、Draft File、Credential、Sync Run 与 CAS。
- 浏览器测试覆盖三入口、连续编辑、文件操作、Git 只读、批量同步、版本证据，以及概览/文件/版本历史 Tab、右侧目录树、文本切换和跨版本内容联动；详情不保留重复的顶部汇总或常驻版本侧栏。
- Registry 与 RPC 测试覆盖 Skill/MCP 删除权限、Draft/Tag CAS、目录及 Resolve 隔离、未发布 Draft 物理删除，以及已发布 Release/Bundle 的精确历史读取；Console 测试覆盖两类详情深链接、共享确认 Dialog 和权限动作。
- ZIP 上传测试覆盖 System-only Admin 默认 Public、Workspace Admin 默认 Workspace Private、Handler 403 分类、全部真实 System Skill ZIP 连续两次导入，以及刷新期间真实 CAS 冲突；批量结果继续覆盖局部失败。目录回归覆盖持久化 Draft List、权限过滤、Public 编辑、Draft 删除 CAS、批量导入后重新查询可见、空版本状态、Registry 去重，以及列表发布的权限隐藏、Revision 参数、成功刷新和失败保留。
- OrbStack 使用真实持久化、真实 Git Service 和真实 Sandbox 完成端到端验收。

## 证据

- `internal/capabilityregistry/registry.go`
- `internal/capabilityregistry/postgres.go`
- `internal/capabilityregistry/blob.go`
- `cmd/capability-materializer/main.go`
- `internal/capabilityprovisioner/provisioner.go`
- `internal/gitconnector/registry.go`
- `internal/rpc/handler.go`
- `web/src/pages/marketplace-page.tsx`
- `web/src/pages/marketplace-skill-detail-page.tsx`
- `web/src/pages/marketplace-mcp-detail-page.tsx`

## 相关页面

- [Agent 动态编排与 Flow 市场固化生命周期](/technical/adr/agent-generated-flow-lifecycle.md)
- [Skill Marketplace 产品能力](/business/skill-marketplace-product.md)
- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [System Skill 代码权威与 Sandbox 默认注入](/technical/adr/system-skill-source-and-sandbox-injection.md)
