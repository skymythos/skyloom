---
type: Architecture Decision
title: Agent Session 轻量代码工作台
description: 在现有 Agent Bot 中组合文件树、可编辑 Monaco、多标签草稿及文件选区引用，保存写入同一个个人开发机目录。
tags: [console, agent-session, editor, conversation-workspace]
status: stable
updated: 2026-09-15
---

# Agent Session 轻量代码工作台

2026-09-20：用户确认以[项目 IDE 与独立预览](/technical/adr/fusionbot-project-ide.md)增强代码区域；本页继续约束资料、产物和旧编辑器草稿行为。

用户确认首版必须可编辑和保存；默认手动保存，文件引用继续使用现有 Agent Bot 输入框与发送链路。

## 工作面与状态

- 桌面使用可调宽度的对话、文件树、编辑器；窄屏通过现有会话 Drawer 打开文件工作台，文件树与编辑器按可用宽度切换。
- 多标签以 Workspace、Conversation、文件 scope 和相对路径隔离。草稿只在当前页面进程内存中保留；切换标签、会话或关闭 Drawer 不写磁盘、不丢内存草稿。刷新或退出页面时提示未保存状态。
- 文件内容的权威是用户唯一个人开发机中的 `sessions/<workspace>/<conversation>/{inputs,repositories,artifacts}`，前端缓冲区不是另一份持久文件系统。
- 文本编辑上限为完整 256 KB，较大文件只读预览与下载；二进制只支持下载。第一版支持新建、重命名、删除文件及空目录，不提供递归目录删除。
- Monaco 提供行号、语法高亮、查找替换、撤销重做和代码折叠；不声明具备 VS Code 扩展、语言服务器、调试器或完整 Git 工作台。

## Composer 文件与仓库入口

- 上传文件、上传文件夹与克隆仓库统一放在输入框加号菜单。Agent Session 上传实际写入 `inputs/`，支持二进制、目录结构、8 MiB 单文件限制与逐文件结果；同名文件须确认覆盖且保留 revision 与未保存草稿保护。
- 新会话在选定文件或打开克隆表单后按需准备；准备请求使用稳定幂等键，保留输入草稿。Router 延迟跳转期间保留待上传目标；切到无关会话后不自动打开弹窗或派发。
- 输入框上方提供可搜索的代码仓库选择，显示当前分支，仅列出当前会话真实仓库。选择同时过滤文件树与搜索，并传给 Git 变更面板；从变更面板选择也同步回 Composer。
- 仓库选择只指定本次任务的工作路径，不执行 Git checkout。普通发送与点名派发均附带所选 `repositories/<path>` 和已上传资料的 `inputs/<path>`；这不构成权限凭据。仓库读取失败或已消失时阻止带失效路径发送，要求刷新或重新选择。
- 已上传资料显示为可移除的任务资料标签，移除标签不会删除文件。选择与标签按 Workspace/Conversation 隔离，保存在页面内存中；刷新后可从会话文件重新浏览上传结果。
- 文件面板保留浏览、编辑、拖放和失败克隆重试，取消上传工具栏与克隆主入口。顶部分组显示「资料 / 代码 / 产物」，不暴露内部目录名。

## 文件显示模式

- 编辑器工具栏提供浏览器原生全屏及退出入口，Escape 由浏览器退出；使用同一个编辑器实例，退出时恢复入口焦点。关闭未保存文件前先退出全屏，再显示既有放弃修改确认。
- `.md` 与 `.markdown` 支持源码、预览、分屏；预览从当前草稿渲染，不额外读取磁盘、不触发保存。打开引用回到源码；变更比较仍为独立只读视图。
- 分屏按编辑器实际容器宽度响应：不足 800px 时上下排列，否则左右排列；源码与预览各自滚动。
- 源码默认开启 Monaco 原生 minimap，展示全文轮廓、当前视口与点击跳转，工具栏可关闭；纯预览时缩略图开关禁用。

## 按仓库审查 Git 变更

- 用户确认以 repository 为审查单位。「代码」目录内提供「文件浏览 / 仓库变更」两个入口；仓库选择仅来自当前 Conversation 的 `repositories/` 下真实 Git 仓库，不把普通文件夹或其他会话的仓库当成可访问资源。
- 比较基线为当前仓库 HEAD，修改侧为开发机上已保存的工作树文件，包含暂存、未暂存及未跟踪文件。它显示整个仓库的当前变化，不能归因于某一 Agent Turn；已提交变化不再属于当前 HEAD diff。无提交仓库以空基线展示新文件。
- 先选择仓库，再选择变更文件。修改、新增、删除、重命名、未跟踪、冲突与类型变化有文字状态；二进制、超限、无变更和读取失败分别呈现，禁止将失败伪装成空 diff。普通未暂存的文件移动可以按删除与未跟踪分别展示。
- 文件列表通过共享 Radix Tabs 保持键盘选择，差异通过现有 Monaco 只读视图展示。容器不足 640px 时文件列表与正文上下排列，其余宽度左右排列；列表与正文在各自边界滚动。
- 文件编辑器原有比较入口称「草稿变更」，仅比较缓冲区草稿与磁盘基线。切换仓库审查不保存或覆盖草稿；Git 审查不包含尚未保存到开发机的编辑器内容。
- 三个只读 GET 为 `session-repositories-list`、`session-repository-changes`、`session-repository-diff`，应用层每次重新检查当前用户、Workspace、会话归属与 Agent Session 类型，再访问个人开发机。后端限制 Git 命令时长、输出、发现范围和文本大小，不开放任意 Git 命令、路径或 revision。
- 当前仅支持实体 `.git` 目录的普通仓库；linked worktree/gitfile、Git filter 配置及不满足元数据边界的仓库明确失败，不作为无仓库空态。单侧文本上限 1 MiB；超限不显示片段 diff。
- 本期只提供查看与刷新，不提供 stage、commit、push 或任意历史比较。代码与受控测试可证明的范围、部署与登录态证据分别记录在 [任务 Review](/tasks/todo.md)。

## 文件写入边界

新增 `POST /api/v1/chat/session-file-edit`，action 为 write/create/mkdir/rename/delete。应用层每次重新验证会话所属用户与 Workspace，拒绝 Platform Assistant 会话；开发机边界验证用户与 runtime generation。

文件读取返回内容 SHA-256 revision，写入要求携带读取版本。版本变化返回 409，客户端保留草稿并提供磁盘/草稿差异；用户确认新基线后才允许再次保存。周期刷新只自动更新无修改缓冲区，不覆盖未保存草稿。

写入采用同目录临时文件和原子替换，避免半写内容；Web 编辑请求串行比较版本。Agent/终端不持有此编辑锁，因此这是保存前的乐观检查，不是与任意外部进程之间的文件系统事务；仍存在最终检查与替换之间的极小竞争窗口，不承诺跨进程强一致 CAS。

路径限定于三个业务根，拒绝越界、符号链接、`.git` 和 `.fusion` 路径。重命名以固定父目录描述符和不覆盖目标的原子操作完成；目标已存在时失败。

## 文件与选区提问

- 整文件、选区及 Monaco 右键动作都先添加到输入框，包含相对路径、scope、行号、内容快照、读取版本与未保存标记。
- 引用不是权限凭据；用户补充问题并发送后，序列化到普通 User Message，复用 `chat.send` 的 Conversation、Turn、权限、审批与幂等链路。引用中的文本按用户提供的数据处理。
- 最多 8 个引用，序列化合计 24 KB；问题与引用合计遵守现有 32 KB 消息上限，不静默截断。
- 历史消息以可展开的引用快照呈现；打开文件展示当前工作区内容，历史快照仍保留发送时文本。

## 实现依据与验证边界

- `components/console/web/src/components/session-files-panel.tsx`、`session-editor-state.ts`、`session-code-editor.tsx` 与 `pages/workspace-chat-page.tsx`。
- Control Plane 的 conversationworkspace、workspaceagent、HTTP taskruntime 文件编辑入口；Development Environment 的 session workspace 编辑服务。
- 后端用临时目录和 HTTP 测试验证写入、冲突、隔离与授权；前端交互和 production fixture 验证不等同于线上登录态读写及 Agent 真实执行。

相关约束见 [个人开发机持久化](/technical/adr/personal-development-environment-persistence.md)、[Console 前端设计规范](/technical/adr/console-frontend-design-system.md)。
