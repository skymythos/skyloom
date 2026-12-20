---
type: Product Specification
title: 知识库同步任务
description: 定义 Connector 联动的来源选择、个人授权、管理员任务配置和知识保留边界。
tags: [knowledge, connector, sync, permissions, api, 知识库, 同步, 飞书, Lark, GitHub]
status: stable
updated: 2026-11-14
sources:
  - resource: ../../components/control-plane/internal/bootstrap/application/knowledge_sync_tasks.go
    title: 任务配置、权限与来源许可
  - resource: ../../components/control-plane/internal/bootstrap/application/knowledge_sync_run.go
    title: 同步运行和业务导入
  - resource: ../../api/openapi/paths/knowledge-sync.yaml
    title: 正式 HTTP 合同
  - resource: ../../components/console/web/src/pages/knowledge-sync/form-page.tsx
    title: 正式三步配置交互
---

# 知识库同步任务

知识库的「知识同步」只管理任务、配置和记录，入口为 `/w/:workspaceId/knowledge/sync`。已有知识库可以进入按目标库筛选的任务列表。个人「连接与授权」继续管理凭据，不新增一套知识同步连接管理。

## 来源与权限

| 对象 | 管理者 | 行为 |
| --- | --- | --- |
| Connector 服务配置及「允许文档同步」 | Platform Admin | 服务启用、同步许可分别保存；许可默认关闭，使用独立 revision |
| 工作区 Connector 开放 | 沿用现有 Connector 管理权限 | 未开放的来源不可用于当前工作区 |
| 个人飞书/Lark 授权、Git 凭据 | 凭据本人 | 任务使用配置者本人的授权，不共享凭据或回退至其他人的授权 |
| 知识同步任务 | Workspace Admin 或 Platform Admin | 创建、编辑、目录浏览、立即同步、暂停、恢复和删除 |
| 任务状态与运行记录 | 当前工作区成员 | 只读；任务可见性不授予额外的知识正文访问权 |

拉取来源包括飞书、Lark 和 GitHub Wiki。来源需要 Connector 的对应文档能力、服务启用、当前工作区开放及同步许可同时满足；个人授权缺失时保留来源并引导授权。API 导入独立于第三方 Connector，不需要第三方授权或开关。

## 三步配置

1. 选择同步来源，复用现有个人授权；GitHub 有多个 Connector 时选择具体实例和仓库。
2. 选择来源范围：飞书/Lark 可浏览 Wiki、云文档目录或解析单篇 Docx 链接；GitHub Wiki 按实际 Wiki 仓库目录与页面选择。选中父目录涵盖未来新增子项，可以排除子目录并重新包含其中的文档。最多 200 条有序范围规则，后面的规则覆盖前面的规则；界面标签不参与授权。
3. 选择当前工作区所属且活跃的目标知识库、目标目录和频率。拉取任务支持手动、15 分钟、每小时或每天；API 任务固定为业务推送。

飞书/Lark 当前只导入 Docx 正文；旧版 Doc、表格等不支持的节点明确标识。云空间导航入口本身不能作为同步根。旧授权不会自动获得新增的只读目录权限，部署方需启用应用权限后，由本人重新授权。

GitHub Wiki 读取独立的 `.wiki.git` 默认 HEAD，不使用主仓库 Contents API。未初始化、停用、无权限或不可达均报告失败，不伪装成空目录。Markdown 保留原文；其他受支持标记格式按纯文本导入；不下载图片、改写相对链接或导入布局页。读取预算与完整格式范围见[读取器说明](../../components/control-plane/internal/knowledge/sync/githubwiki/README.md)。

## 运行、知识与停止

成功同步表示正文及版本已经保存，是否可检索继续以[知识库的真实索引状态](/business/knowledge-index-progress.md)为准。稳定来源文档更新同一目标文档；正文、媒体类型或元数据变化按实际版本更新，重试不重复创建文档。同步来源的正文在知识文档页只读。

执行期间持续检查任务配置、租约、当前角色、来源许可和个人授权。暂停或删除确认后，旧执行不能继续写入；被主动停止的记录显示 `stopped`。关闭同步许可会暂停对应任务，保留已导入知识和个人授权；重新打开后需要管理员明确恢复。Connector 服务或工作区开放配置代次发生变化时，同样需要确认恢复。

来源文档消失、被移出范围或暂时不可读时保留已有知识，并通过隔离及部分失败状态提示处理。改变目标知识库或目录不会删除旧目标内容。删除任务只停止后续同步，不删除已导入知识。

## API 导入

正式入口为 `POST /api/v1/knowledge-sync/import`，使用既有认证身份、同源写入规则及 `Idempotency-Key`，调用者须具有当前工作区管理权限。请求包含 `workspaceId`、`taskId`、稳定的 `externalDocumentId`、`title`、`content`，可指定 `contentType`、`path`、`sourceRevision`。支持 `text/markdown` 与 `text/plain`，正文上限 8 MiB。

相同 `externalDocumentId` 更新同一业务文档；一次推送不推断其他业务文档已经删除。任务暂停时拒绝推送。不创建任务专属 Token，业务方需使用部署现有的认证入口。完整字段及错误合同以 OpenAPI 为准。

## 存量升级与验证边界

迁移保留旧根、项目、文档和历史，将旧自动同步根暂停并标记为待确认。管理员重新选择本人授权、来源范围及目标知识库后再启用；不会从旧连接猜测所有者或目标知识库。生产旧自动根写入口返回 410，并引导到知识同步任务。

自动化覆盖权限、目录有序规则、配置与凭据撤销、运行并发、幂等和真实 PostgreSQL 生命周期，测试入口为 `knowledge_sync_application*_test.go`、`knowledge/sync/*_test.go`、`enterprise/lark_tree*_test.go`、`knowledge/synchronized_document*_test.go` 以及正式前端页面测试。供应商边界测试使用官方合同夹具，Git 协议使用本地真实 smart HTTP；不代表真实飞书/Lark 租户、GitHub 组织策略或线上索引服务已验收。

## 相关页面

- [企业身份与文档连接器边界](/technical/adr/enterprise-identity-document-connectors.md)
- [角色化 Console 能力地图](/business/role-aware-console-capability-map.md)
