# Knowledge 文档工作区验收矩阵

本文用于本地 OrbStack 与 CI 的验收，不是部署脚本，也不会读取 Secret、修改 Kubernetes 或写入业务数据。

## 语义边界

- 知识库是 Owner、Scope、Grant 和目录的逻辑容器，没有 Release 或版本号。
- 只有文档有 Draft、已发布版本、版本历史和“恢复为新的 Draft”。恢复不能覆盖历史版本。
- `public` 仅限同一 Organization 内的已登录成员；`share` 表示访问来源，不是新的资源 Scope。
- 每次读取与 Recall 都重新检查 Owner、Workspace、Organization 与 Grant；撤权后下一次请求必须拒绝。
- 首期接收文本、PDF（作为文本抽取文档）和图片。音频、视频及伪造 MIME 必须在 Control Plane 拒绝，不能进入对象存储或 LightRAG。

## 自动化覆盖矩阵

| 场景 | 前置条件 | 断言 | 覆盖层 |
| --- | --- | --- | --- |
| 库不带版本 | 创建同名库于不同 Workspace | 返回 Owner Workspace，详情和列表不出现库级 Release/版本字段 | RPC + Console |
| 同名路径隔离 | 两个 Workspace 都创建 `runbooks/restart.md` | 路径相同但文档身份、目录树、内容、Recall 结果均按 Owner Workspace 隔离 | Service + LightRAG namespace |
| 层级目录 | 创建 `architecture/api/auth.md` 与 `architecture/data/schema.md` | tree 返回稳定层级；目录可折叠；文档移动/重命名不得跨库 | RPC + Console |
| Draft 保存 | 管理者编辑 Markdown | 保存只更新 Draft，历史已发布内容保持可读，使用 revision/CAS 防止静默覆盖 | Service + Console |
| 文档发布 | 管理者发布单篇 Draft | 生成不可变文档版本并建立索引；只有成功发布内容参与检索 | Service + LightRAG |
| 历史与恢复 | 至少两个已发布版本 | 可读任意历史；恢复创建新的 Draft，不修改选中的历史版本，也不自动发布 | Service + Console |
| 共享只读 | Owner 向另一个 Workspace 发 Grant | Viewer 可查看已发布文档和历史，不出现新建、上传、编辑、发布、恢复、授权或撤权操作 | RPC + Console |
| 实时撤权 | 已建立 Viewer 会话/Task access 后撤销 Grant | 随后的详情、内容、检索和 Task Recall 都返回 Forbidden；不得依赖客户端缓存 | Service + HTTP Recall |
| Org Public | 同 Org 成员、跨 Org 成员、匿名请求 | 仅同 Org 的已登录成员可读；跨 Org 与匿名均失败关闭 | Service + RPC |
| 富 Markdown | GFM 表格/任务列表/代码/公式/Mermaid，及 SVG/PNG/WebP | Markdown 是事实源；预览安全渲染；Mermaid、代码高亮、数学公式和图片可阅读 | Console |
| 类型拒绝 | `.mp3`、`.mp4`、伪造 `audio/*`、伪造 `video/*` | HTTP 上传返回 4xx；对象存储与 LightRAG 写入计数保持不变 | HTTP + Service |
| 后端凭据 | 上传、读文档、检索 | 响应、浏览器 RPC payload、Console DOM 和日志脱敏输出均不含 LightRAG/S3 凭据 | HTTP + Console |

## OrbStack 真实验收前的只读门禁

不要在其他任务正在使用本地环境时执行部署、迁移、reset 或 `kubectl apply`。先完成以下只读检查，并显式指定 Context：

```sh
kubectl --context orbstack -n fusion get deployment fusion-control-plane lightrag-data-plane
kubectl --context orbstack -n fusion get pods -l app=fusion-control-plane
kubectl --context orbstack -n fusion get pods -l app=lightrag-data-plane
kubectl --context orbstack -n fusion get svc fusion-control-plane lightrag-data-plane
kubectl --context orbstack -n fusion get events --sort-by=.lastTimestamp | tail -n 40
```

上述命令不读取 Secret。确认环境空闲、镜像与迁移版本对应本次提交后，才允许由环境所有者运行部署。部署完成后，使用专门的同 Org Owner、同 Org Viewer、跨 Org Viewer 三个测试账户执行本矩阵；凭据仅放在本地受保护环境变量中，不回显、不写入脚本和知识库。

## 最小业务 E2E 顺序

1. Owner 在 Workspace A 创建知识库与 `architecture/overview.md`，保存 Draft、发布 v1、编辑、发布 v2，并从 v1 恢复为新 Draft。
2. Owner 上传 PNG、JPEG、SVG、WebP 与 PDF，确认文件预览或安全下载；提交 GFM、Mermaid、公式和代码块，确认预览；Draw.io、Excalidraw、音频和视频必须拒绝。
3. Viewer 在 Workspace B 通过 Grant 读取已发布内容，确认全屏查看可用且所有写操作不可见；Owner 撤权后立刻重试详情、内容和 Recall。
4. 同名 `architecture/overview.md` 在 Workspace C 创建不同内容，确认页面树、内容和 Recall 不串库。
5. 上传 MP3、MP4 以及伪造 MIME，确认均为 4xx，并检查 Control Plane/LightRAG 日志没有对应写入。
6. 使用跨 Organization 账户与未认证请求访问 Public 知识库，确认均被拒绝；同 Organization 已登录成员可读。
