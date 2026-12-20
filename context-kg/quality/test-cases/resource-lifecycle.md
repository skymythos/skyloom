---
type: Test Case
title: 资源保存即用与可见性
description: 验证五类资源与 Knowledge 的无版本维护、工作区和公开范围、保存重试、共享编辑与三档删除权限及历史运行保留。
tags: [resource, lifecycle, visibility, marketplace, employee, skill, mcp, workflow, knowledge, permission]
status: stable
updated: 2026-11-20
---

# 资源保存即用与可见性

需求：[资源保存与可见性](/business/resource-lifecycle.md)。适用于 Employee、Task Flow、Task Node、Skill、MCP 与 Knowledge 的目录、详情、引用、训练与运行准入。

## 前置条件

两个独立工作区；来源工作区 Workspace Admin、Member、Viewer 和其他工作区成员；既有可用资源、旧个人资源、已绑定资源快照的历史运行。使用隔离数据与假个人凭据，不修改存量环境。

## 场景

| Case ID | 输入与步骤 | 预期结果 |
| --- | --- | --- |
| RESOURCE-SAVE-01 | 五类资源创建后直接查询目录和引用；编辑后保存 | 无版本输入或发布；当前授权范围立即读到最新成功保存内容 |
| RESOURCE-VISIBILITY-01 | 工作区→公开→工作区，分别验证来源与其他工作区 | 两种可见性可双向保存；公开可发现使用，收回后禁止新的跨工作区解析 |
| RESOURCE-VISIBILITY-02 | 打开目录、新建和编辑页，并对 HTTP 目录、创建、更新与上传传入非法范围 | 缺省范围进入工作区，工作区和公开可正常打开。显式传入已移除的范围、未知值、空值或重复参数时，页面保留原 URL 并显示错误，资产列表请求数为 0。服务端拒绝非法范围并保持资源数据一致 |
| KNOWLEDGE-SCOPE-01 | 直达知识库旧创建链接，或从站内导航进入带有非法 `scope` 的知识目录和子页面 | 直达返回 HTTP 400。站内保留原地址并显示错误，知识业务请求为 0，新建表单关闭。另验缺省、`workspace` 和 `public` 可正常打开新建表单 |
| RESOURCE-UPGRADE-01 | 在隔离 PostgreSQL 准备停用范围的资产、快照和别名，以及同名工作区资产，连续升级两次 | 原资产和引用消失，同名工作区资产保持原 ID 和内容，数据库拒绝写回停用范围 |
| RESOURCE-IMPORT-01 | 从本机预览 Skill 文件、MCP 定义和个人指令，分别取消与确认；模拟保存响应丢失后重试；以同工作区另一成员和无授权成员读取与解析导入结果 | 预览无资产写入，确认框标明目标工作区与共享范围；取消无副作用；确认后资产写入工作区且不重复创建；同工作区获授权成员可发现并通过资产 ID、精确版本与摘要引用，其他成员不能借同一精确引用绕过授权；个人指令与凭据只在账户配置中保存 |
| RESOURCE-IMPORT-02 | 以只读工作区成员选择 Skill 或 MCP 与个人指令；取消选择共享定义，仅确认导入个人指令 | 有共享定义时禁止提交且无资产写入；仅选择个人指令时可以写入本人账户配置 |
| RESOURCE-AUTH-01 | Member A 编辑并尝试删除 Member B 的资源；作者 Member、同工作区 Workspace Admin、未分配工作区的平台 Admin 分别操作；Viewer、外工作区成员与直接 URL/API 尝试写入；历史未知作者资源被编辑 | 同工作区 Member 可跨作者编辑；Member 仅删除自己创建的资源；Workspace Admin 可删除本工作区任意普通资源；平台 Admin 可跨工作区创建/编辑/删除；Viewer 与外工作区普通成员不可编辑或删除；未知创建者不被回填成编辑者，Member 不能删除 |
| RESOURCE-AUDIT-01 | 不同成员连续保存资源，重读目录/详情并重启存储；伪造创建字段，提交 stale revision | 创建者和创建时间保持不变，最后编辑者与编辑时间来自可信服务端；列表与详情一致；CAS 失败不改变审计；迁移保留历史未知值与原有内容 |
| RESOURCE-CAS-01 | 两个编辑者使用相同 revision 保存；文件分步保存中途失败并重试 | 冲突明确；保留输入；成功步骤推进 revision，重试不重写成功步骤或重复创建 |
| RESOURCE-DIGEST-01 | 使用缺省可选数组的 Task Node 保存后重新读取；同内容重存并双向切换可见性 | 保存回执与持久化快照的版本标识、摘要、定义一致；同内容不重复创建快照；来源身份保持 |
| RESOURCE-EDIT-01 | Automation 空白新建、未完成节点/触发器自动保存、刷新恢复，再显式保存完整定义 | 中间内容可恢复，保留工作区写权限/CAS/大小与结构限制；不生成运行快照或更新触发器；最终完整保存后才可使用新内容，已有暂停状态和旧运行快照保持 |
| RESOURCE-SKILL-01 | 修改多个文件、增删文件与二进制，最终整包校验失败 | 不误报保存成功；保留本地内容；最后成功可用 Bundle 与运行快照保持 |
| RESOURCE-MCP-01 | 保存 MCP 后配置个人参数/OAuth，再编辑共享定义 | 无资源版本或 Marketplace Environment 选择；个人参数与共享定义分离；授权重试不重建资源 |
| RESOURCE-HISTORY-01 | 资源保存、收回公开、删除、同名重建，读取原运行精确锁 | 新解析遵守最新可见性/删除状态；历史快照仍能物化，重建不改写旧记录 |
| RESOURCE-TRAIN-01 | 确认员工训练方案并完成训练 | 新成果直接保存并可使用；不产生新的待发布步骤；旧历史记录状态准确 |
| RESOURCE-ENV-01 | 访问旧 Marketplace Environment 与旧配置入口 | 跳转 Automation Environment；市场无 Environment 类型或导航 |
| RESOURCE-DESKTOP-01 | 在 1024、1440、1920 宽度完成创建和可见性选择 | 使用共享控件、无页面横向溢出、操作可达；记录截图与 computed style |

## 自动化映射与覆盖边界

- MCP 创建、未知结果幂等重试、个人参数、工具刷新：`components/console/web/src/pages/mcp-create-page.test.tsx`、`marketplace-mcp-tools.test.tsx`、`marketplace-quick-import-dialog.test.tsx`。
- Skill 最终保存、文件串行 CAS、二进制及失败重试：`components/console/web/src/pages/skill-workspace.test.tsx`。
- 真实目录与子组件、来源授权、两级可见性与环境旧入口：`components/console/web/src/pages/marketplace-page.test.tsx`。
- SkyBot 本机导入的预览确认、工作区写入、只读工作区限制、个人指令及部分成功后重试：`components/console/web/src/pages/my-ai/skybot-import-page.test.tsx`、`components/console/web/src/lib/skybot-import.test.ts`。导入后跨主体发现与精确引用还须验证真实服务端授权。
- Employee 创建、维护及训练入口：`components/console/web/src/pages/agent-create-page.test.tsx`、`marketplace-agent-management.test.tsx`、`employee-workbench.test.tsx`。
- HTTP 创建拒绝 `self`、保存拒绝显式 `self` 目标与工作区/公开保存：`components/control-plane/internal/transport/httpapi/capability/marketplace_save_current_test.go`。
- 数据库升级的删除边界、约束与重复执行见 `components/control-plane/internal/asset/library/scope_cleanup_postgres_test.go`。
- Flow/Node 公开来源发现、本地同名优先与多来源冲突：`components/control-plane/internal/asset/flow/visibility_test.go`、`components/control-plane/internal/asset/worknode/visibility_test.go`；详情从当前访问工作区的授权目录选择来源，不能改用来源工作区读取私有草稿。
- 缺省数组规范化后的保存回执/数据库重读摘要一致、Flow/Node 双向可见性及同内容快照复用：`components/control-plane/internal/asset/worknode/review_boundaries_test.go`、`components/control-plane/internal/bootstrap/schema/workflow/review_boundaries_test.go`。
- Skill 完整树保存、并发替换与非法树保护：`components/control-plane/internal/asset/skill/workspace/save_files_test.go`；训练保存失败恢复与后续人工修改保护：`components/control-plane/internal/bootstrap/application/employee_training_skill_save_test.go`。
- Role 渠道服务与执行前 fence 的维护权限一致性、保存后公开可用、来源外不可维护及旧草稿不激活：`components/control-plane/internal/channel/roleauthority/parity_test.go`、`saved_role_test.go`。
- MCP 当前内容变化后的 OAuth 兼容、个人隔离与撤权：`components/mcp-gateway/internal/gateway/oauth_current_test.go`。
- 工作区共享编辑与三档删除权限（Member 跨作者编辑但仅删除本人资源、Workspace Admin 删除本工作区、平台 Admin 操作任意普通资源、Viewer 与外工作区普通成员只读）：后端 `components/control-plane/internal/asset/library/member_permissions_test.go`、`internal/asset/capability/registry/member_permissions_test.go`、`internal/asset/skill/workspace/save_test.go`、`internal/knowledge/service_test.go`、`internal/transport/httpapi/knowledge/principal_permissions_test.go`（包括 Operations 不获平台 Admin 维护权）、`internal/bot/chat/knowledge_tools_test.go`、`internal/transport/httpapi/capability/marketplace_create_authority_test.go`；前端 `components/console/web/src/lib/access.test.ts`、`src/pages/marketplace-page.test.tsx`、`mcp-asset-actions.test.tsx`、`employee-catalog.test.tsx`、`marketplace-template-catalog.test.tsx`。
- Flow/WorkNode 执行库（`/flows`、`/worknodes`）同样覆盖共享编辑、删除分档和四项审计：`internal/asset/flow/audit_test.go`、`internal/asset/worknode/audit_test.go`、`internal/asset/flow/postgres_integration_test.go` 及 `internal/transport/httpapi/workflow/audit_test.go`；包含迁移、锁内删除、导入字段伪造和 CAS。两域的 `TestResourceWriteDenialPreservesDefinition` 在内存与 PostgreSQL 中验证 Viewer、外工作区身份无法弃草稿、发布或移标签，完整定义与审计保持不变；`TestDesignFailureForbiddenResponse` 验证两域拒绝及包装错误均映射为 HTTP 403。Knowledge 审计与存储一致性另见 `internal/knowledge/resource_audit_test.go`。
- Knowledge 调用方身份不能扩大资源权限：`internal/transport/httpapi/platformconfig/knowledge_principal_permissions_test.go`、`internal/bootstrap/application/task_knowledge_principal_permissions_test.go` 直接验证 Viewer 作者仍只读、Operations 不成为资源管理员、共享编辑与删除分档保持；平台配置另验证 Operations 保留独立的运维能力。内置资产和工作区资源删除边界见 `internal/asset/library/member_permissions_test.go` 的 `TestResourceDeletionKeepsBuiltinAndWorkspaceBoundaries`。

- Skill 仓储必须在调用运行快照写入之前完成 CAS：`internal/asset/skill/workspace/store_boundaries_test.go` 直接覆盖旧 revision、缺行却声明非零 revision、回调失败，以及真实 PostgreSQL Begin、CHECK 约束和延迟提交约束故障，核对回调次数、内容与审计回滚。

本页记录应覆盖的合同，测试映射不代表全部已通过。当前执行证据与真实模型训练、外部 OAuth 服务、Sandbox 执行、部署等尚未验证场景，统一记录在[任务 Review](/tasks/todo.md)。隔离 HTTP 的真实 Chrome 只能证明前端交互与生产样式，不能证明真实后端保存、授权或运行成功。
