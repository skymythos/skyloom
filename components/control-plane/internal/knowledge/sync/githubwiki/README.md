# GitHub Wiki 只读适配器

此包只读取 Wiki，不创建授权、不维护知识同步任务，也不写入知识库。

## 调用合同

1. `NewReader(registry, Options{})` 创建可共享的读取器。
2. `Prepare(ctx, Request{Credential: personalCredential, Repository: "org/handbook"})` 解析当前个人凭据，并冻结 Connector 与凭据版本。
3. `Read(ctx, prepared)` 读取 `org/handbook.wiki.git` 的默认 HEAD，返回同一提交的正文快照；文件版本使用 blob OID，其他页面变化不导致该正文版本变化。
4. 调用方在每次知识写入前执行 `Authorize(ctx, prepared)`，并核验任务状态、目标访问权及平台同步许可。读取器返回前也会重验当前授权。

这里只接受 `CredentialUser`。不自动回退匿名或工作区凭据；Connector 必须是启用的 GitHub 类型。当前授权从版本 4 变成 5 时，已有快照的授权检查返回 `gitconnector.ErrRevisionConflict`，即使 Registry 仍保留版本 4 的历史凭据。

## 正文与来源

Wiki 是独立 Git 仓库，不能通过主仓库 Contents API 获取。[GitHub 官方克隆说明](https://docs.github.com/en/communities/documenting-your-project-with-wikis/adding-or-editing-wiki-pages)与 [Enterprise Server 说明](https://docs.github.com/en/enterprise-server@3.19/communities/documenting-your-project-with-wikis/adding-or-editing-wiki-pages)使用同一方式，站点及实例前缀来自已配置 Connector。

- Markdown（`.markdown`、`.mdown`、`.mkdn`、`.md`）作为 `text/markdown` 保留原文。
- [GitHub Markup 列出的其他格式](https://github.com/github/markup#markups)及 `.txt` 作为 `text/plain` 保留 UTF-8 原文，不声称已转换为 GitHub 渲染结果。
- 图片、未知类型、`_Sidebar`、`_Footer` 不作为正文导入；不下载相对资源或改写 Wiki 链接。
- 非 UTF-8/NUL 正文、符号链接、子模块及异常 Git 树返回错误；不返回部分成功快照。
- Wiki 未初始化、远端拒绝认证或不可达时返回错误。仅有布局/图片的 Wiki 返回 `ErrNoDocuments`。这些错误不能作为删除已导入知识的依据。

Wiki 私有内容沿用仓库访问权限；服务端 HTTP 404 可能同时代表不存在或无权访问，读取器不伪造更具体的结论。[官方访问说明](https://docs.github.com/en/communities/documenting-your-project-with-wikis/about-wikis)明确这些权限边界；[停用 Wiki](https://docs.github.com/en/communities/documenting-your-project-with-wikis/disabling-wikis)也不会删除上游原文。

## 资源与生命周期

默认正文上限为 5000 篇、单篇 4 MiB、合计 32 MiB；Git 树输出最多 8 MiB / 10000 个条目；单次读取最多 90 秒。临时仓库预算默认 128 MiB，在 clone 和每次 blob 读取后校验。Git 使用浅克隆和 `blob:none` 过滤；上游忽略过滤时传输阶段仍可能超过仓库预算，传输由总超时约束，预算不是操作系统磁盘配额。

临时 bare 仓库不 checkout，避免执行文件过滤器及跟随 Wiki 符号链接。取消会终止 Git 进程组，包括 `git-remote-https`，读取结束后清理目录；清理失败不报告成功。token 仅通过子进程环境和 Git credential helper 的标准输出传递，不进入参数、URL、配置或公开返回值。禁用继承的 Git 配置、外部凭据 helper、hooks、重定向和非 HTTP(S) 协议，诊断内容脱敏并限长。

测试使用真实本地 Git smart HTTP，不访问真实 GitHub 账号；这能证明 Git 协议、认证传递、取消及内容快照合同，不能替代真实账号/组织策略的业务验收。
