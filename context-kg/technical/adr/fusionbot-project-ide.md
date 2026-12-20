---
type: Architecture Decision
title: FusionBot 项目 IDE 与文件协作
description: 使用原版 code-server 按需打开个人项目，并以标准扩展承接文件定位、选区引用及工作区生命周期。
tags: [fusionbot, project, code-server, console]
status: stable
updated: 2026-09-29
---

# FusionBot 项目 IDE 与文件协作

页面预览合同由[Fusion Bot 路径预览 ADR](fusionbot-path-preview.md)统一维护；本页只记录独立的 IDE 与文件协作决策。

用户确认按[文件区方案](/technical/research/fusionbot-web-ide-preview-selection.md)实施。采用镜像中固定的原版 code-server，不引入完整 Coder 平台，不修改 IDE workbench 源码。以下为本轮接入合同；验证证据另见[验证报告](/quality/fusionbot-project-ide.md)和[实施计划](/tasks/todo.md)，代码实现不等于已部署。

## 工作区与生命周期

FusionBot 文件区提供代码、预览、资料、产物。文件区默认选中代码，首次可见、页面处于前台且环境状态可用时自动连接展示编辑器；收起文件区和普通聊天首屏不启动。资料或产物引用、显式 `files=inputs/artifacts` 链接直接打开对应轻量页，不隐式启动 IDE。自动连接只尝试一次，失败后显式重试；旧草稿仍需用户确认，连接完成不抢回用户已经切换的页签。同用户、同环境 generation、同 Workspace 和同权威根目录复用 code-server，独立浏览器窗口各有 clientId；不会为聊天创建 WorkNode、Attempt 或额外仓库副本。

项目根由 Conversation Store → ProjectContext → 受控项目目录解析，与 Agent 使用同一目录。无项目的已有会话使用自己的会话代码目录。IDE 持有个人开发环境 OS 用户的能力，打开的文件夹不是操作系统权限隔离。Control Plane 每次重新验证用户、Workspace、会话类型及环境 generation，Runner 重验可信 owner/generation。

已打开的编辑器在同会话切换标签和收起文件区时保持挂载；隐藏视图停止目录、预览和外部选区等业务查询；已打开的内嵌编辑器在 Console 页面前台时继续每 3 秒同步事件与保存状态，避免隐藏后保存状态失效。资料、产物不跟随 IDE 一起启动。每个环境最多驻留两个项目 IDE，容量不足返回明确状态；仅回收空闲且无未保存文件的实例，启动/关闭与 Unix 连接池均有受监督清理。用户主题和字体等设置保留。旧轻量编辑器的未保存草稿仍在原内存 store，保留继续编辑、保存与引用入口，不以磁盘内容覆盖草稿。刷新页面的草稿保护与会话切换保护分别验证。

## 离开保护（2026-09-26）

切换面板、收起文件区保留同一编辑器，不弹离开确认。切换会话或离开页面时，仅内嵌编辑器最后上报的 `dirty=true` 或旧轻量编辑器真实草稿触发保护；已保存、未修改、只打开编辑器均可直接离开。独立编辑窗口不会随主会话离开被关闭，其 dirty 不阻止主会话导航。

查询失败保留最后已知的未保存状态，不把失败当成保存成功；尚无状态时显示同步中或同步失败，不凭编辑器存在制造未保存状态。浏览器页面隐藏时暂停轮询，重新可见后恢复。状态来自现有扩展与轮询链路，存在同步延迟，不承诺离开瞬间的原子保存确认，也不更改用户自动保存设置。

## 多根 Workspace（2026-09-29）

Project IDE 默认打开实例运行时目录中的 `project.code-workspace`；code-server 的启动参数和浏览器 `workspace` 查询参数使用同一文件，进程 cwd、授权 resolver、会话握手和 scopeRoots 仍绑定原项目根。文件不写入用户仓库，首次原子生成，同代再次启动原样复用，包括 JSONC 注释、settings 与用户额外目录。

第一项固定为“项目文件”，指向项目根，保留 inputs、artifacts 及任意根文件的访问；之后把 `repositories/` 下非隐藏、非符号链接的真实直属目录分别作为根。它们也仍能从“项目文件”入口展开；此处接受两个导航入口，以保留全部项目文件且不修改仓库 `.vscode`。直接暴露仓库根让 rust-analyzer 等语言服务器在正确层级发现工程，不自动注入 `rust-analyzer.linkedProjects`，不改变 Cargo workspace 成员关系。

Fusion 扩展仅在运行时指定的 workspace 文件中每 3 秒同步仓库目录，通过标准 `updateWorkspaceFolders` 更新增删，不重新打开窗口。首根保持稳定，避免 Extension Host 重启；一次更新收到 `onDidChangeWorkspaceFolders` 后才允许下一次。自动同步保留用户额外根和重命名的根，不写 settings；缺失 repositories 代表空集合，读取故障保留原目录并记录诊断，符号链接容器拒绝扫描。目录移除只移出工作区，不关闭或保存文档。

文件状态路径始终相对项目根，例如 `repositories/api/src/lib.rs`；选区继续按 project/repositories scope 定位，不能用多根工作区的 `asRelativePath` 丢掉仓库前缀。同一 Project 的多个会话仍共享进程和 workspace 文件，各浏览器 clientId 保持隔离。

此变更需随个人开发环境 Runner 与扩展升级生效；只发布 Console 不会改变既有运行实例。运行时验证及未覆盖范围见[质量记录](/quality/fusionbot-project-ide.md)。

## 文件定位与选区引用

冷启动使用 code-server 官方 `workspace`/`payload` 打开托管多根工作区并定位私有握手文件。普通 `skymythos.fusion-workspace` 扩展读取握手，将当前窗口固定绑定一个 clientId。握手文件位于运行时私有目录，不能由项目中的同名 JSON 冒充；token 只存在于服务端扩展进程环境与 Unix socket，不进入 Console URL。

热定位经平台命令通道调用标准 VS Code API，支持相对路径、scope 和行范围。扩展通过 Unix HTTP 轮询命令、上报连接与所有已打开文件的未保存状态。用户点击“引用选区”或右键“添加到 Fusion 对话”才产生引用事件；普通选择变化不提交。事件按 clientId 和游标去重，只加入对应会话输入框，继续走现有用户发送链路。文件引用仍是数据快照，不是权限或 Agent 指令。

镜像中的扩展目录是只读种子，不能直接作为 code-server 的 `--extensions-dir`。项目与 WorkNode 实例首次启动时将种子原子复制到各自可写运行目录；同代重启复用目录，保留扩展索引、禁用状态及用户安装。复制失败不启动编辑器。

这次普通扩展是此前“无预装聊天扩展”约定的明确补充：只承接文件与草稿联动，不提供第二套 Agent、模型、聊天记录或登录授权。代码定义、引用与补全的实际可用范围仍由语言扩展和语言服务器决定，本轮不额外安装受限 Marketplace 扩展。

## 配置与运维

- `FUSION_PUBLIC_BASE_URL`：Console 公开 origin。
- IDE 协议兼容失败时显示运行时升级/不可用状态；新前端上线不会假装旧个人环境已具备新接口。运行时版本随正常个人环境镜像升级发布，本次不自动更新已有环境。

## 实现边界

- Console：`project-ide-workspace.tsx`、`project-ide-api.ts` 和既有 `SessionFilesPanel`。
- Control Plane：`internal/projectide` 负责认证边界、代理与预览授权；HTTP 挂载在 `cmd/control-plane`。
- Development Environment：`command/sandbox/project_ide.go` 负责权威目录解析、原版进程、Unix 命令通道、端口登记和代理。
- 扩展与包装：`components/agent-runner/extensions/fusion-workspace` 及相应镜像 Dockerfile。

[原轻量工作台 ADR](/technical/adr/agent-session-code-workbench.md)继续约束资料编辑与旧草稿；[个人项目合同](/technical/adr/bot-personal-projects.md)继续约束项目目录与多会话并行。本期不新增开发脚本推断/进程编排、不承诺语言服务器冷启动速度，也不把单纯框架挂载测试作为真实 IDE 验收。
