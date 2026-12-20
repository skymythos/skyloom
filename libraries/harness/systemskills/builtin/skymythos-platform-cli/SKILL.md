---
name: skymythos-platform-cli
version: 1.0.0
description: 在受控 Sandbox 中通过 skymythos CLI 访问平台工作区知识文档、任务列表与项目发现能力。
---

# SkyMythos 平台内置 CLI（skymythos）

当你在 Sandbox（Employees、Autopilot、Task Flow / Task Node）中需要读写当前工作区知识文档、查看工作区任务状态，或查询用户在平台执行环境中的项目与仓库绑定时，直接使用内置 `skymythos` CLI。该能力由平台控制面实时鉴权，无需在能力市场（Capabilities）安装额外 MCP。

## 1. 工作区知识文档（不开放私人知识库）

- **列举工作区知识库**：
  `skymythos knowledge bases [--query <名称>] [--limit 20] [--offset 0] --json`
  仅返回当前 Workspace 内可见的知识库（含 `canManage` 可编辑标记）。
- **列举指定知识库文档**：
  `skymythos knowledge docs list --kb <kbId> [--query <关键词>] [--limit 20] [--offset 0] --json`
- **读取文档正文与版本号**：
  `skymythos knowledge docs get --kb <kbId> --doc <docId> --json`
  返回正文、当前 `revision` 与索引状态。若 `contentTruncated=true`，说明内容仅为预览截断，绝不能据此覆盖整篇文档。
- **保存并立即发布文档**：
  - 新建文档（指定 `--path` 且 `--expected-revision 0`）：
    `skymythos knowledge docs save --kb <kbId> --path <rel/path.md> --title <标题> (--content <正文> | --content-file <文件> | --stdin) --expected-revision 0 --json`
  - 更新已有文档（指定 `--doc` 与读取到的 `--expected-revision`）：
    `skymythos knowledge docs save --kb <kbId> --doc <docId> --title <标题> (--content <正文> | --content-file <文件> | --stdin) --expected-revision <revision> --json`
  - **严格规则**：保存即发布并提交索引；更新前必须先 `docs get` 核对原文和版本，保留无关原有内容；遇到版本冲突（`knowledge.revision_conflict`）必须重新读取再合并；禁止覆盖外部同步文档；无权编辑的知识库或私人知识库会返回 `knowledge.forbidden`，必须如实报告。

## 2. 工作区任务查询

- **列出当前工作区任务与平台状态**：
  `skymythos tasks list [--json]`
  返回当前执行用户可访问的工作区任务 ID、标题、状态与关联 Flow ID。

## 3. 平台项目与仓库发现

- **查询项目绑定**：
  `skymythos projects lookup [--query <名称/ID/路径>] [--limit 20] [--offset 0] [--include-archived] --json`
  固定查询当前用户在平台执行环境中的项目绑定，不跳转个人开发机，也不改变会话或目录权限。
- **查看项目实际 Git checkout 仓库**：
  `skymythos projects repos --project <projectId> [--query <过滤>] --json`
  返回磁盘实际 checkout（`repositories`）、已取消关联路径（`detachedRepositories`）和克隆进度（`cloneProgress`）。

## 安全与边界

- 凭据通过运行环境短期注入，仅绑定当前执行与代次；禁止索取、打印或持久化环境令牌，禁止尝试直连数据库或内部服务地址。
- 跨场景只使用当前操作者自身工作区权限；失败或被拒绝时如实报告错误码，不得猜测或编造未查到的项目/文档内容。
