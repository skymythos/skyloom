# Slack 接入指南

> 配置 Slack 企业统一登录（SSO）、单一 OAuth 回调与 Workspace ID 核验，并在 Managed Agent 详情页绑定基于 HTTP Events API 的独立 Slack Bot。

> 官方文档：https://skymythos.ai/zh/docs/im-integration/slack/

SkyMythos 对 **Slack** 提供两条相互配合、权限边界清晰的接入链路：**组织级企业统一登录与个人授权**（`平台 → 企业身份 → Slack`），以及 **Autopilot Managed Agent 独立 Slack 机器人**（通过 HTTP Events API 接入频道与私聊协同）。

## 能力架构与前置要求

- **组织身份与个人授权**：支持通过 `Client ID`、`Client Secret` 与必填 `Slack Workspace ID` 打通 Slack 企业 SSO 登录与成员个人 OAuth 授权（统一使用单一回调 `/auth/enterprise/slack/callback`）。
- **Managed Agent 独立 Slack Bot**：Slack 侧不作为全平台共享「平台 Bot」使用，而是在 **Managed Agents → 概览 → 接入通道 → Slack → 配置** 为每个托管智能体绑定独立的 Slack App Bot（`App ID` + `xoxb-` Bot Token + `Signing Secret`），实现频道协作、群文件收录、Thread 续聊与进度更新。
- **公网/可达回调要求**：Managed Agent 的 Slack 通道采用 HTTP Events API 接收事件。配置平台公网基址并完成绑定后，可在通道配置弹窗中复制系统生成的 **Slack 事件回调 URL**（`/api/v1/autopilot/im/connections/{connectionId}/events`），并粘贴到 Slack App 的 **Event Subscriptions → Request URL**。

## 第一部分：配置组织企业登录（SSO）与个人授权

### 在 Slack API 控制台创建应用并获取凭据

登录 [Slack API Apps](https://api.slack.com/apps) 创建 Slack App，进入 **Basic Information → App Credentials** 记录 `Client ID` 与 `Client Secret`，并确认目标工作区的 **Slack Workspace ID**（形如 `T01234567`，必须与 OAuth 返回的 Team ID 完全一致）。

### 登记唯一 OAuth Redirect URL

在 Slack App 后台 **OAuth & Permissions → Redirect URLs** 中添加 SkyMythos 唯一回调地址：

```text
https://<your-domain>/auth/enterprise/slack/callback
```

### 在 SkyMythos 保存并启用能力

打开 **平台 → 企业身份 → Slack**（`settings/enterprise-im/slack`），填入 `Client ID`、`Client Secret`（只写不回显）与 `Slack Workspace ID`，按需开启「企业登录（含首次登录策略）」与「个人内容授权」，保存并在需要作为组织身份源时点击**设为当前身份源**。

> **界面说明**：Slack 组织接入配置页：校验 Workspace ID 一致性并配置唯一 OAuth 回调地址
> - 1. **Client 凭据与 Workspace ID**：填写 Client ID、只写加密的 Client Secret 与必填的 Slack Workspace ID（如 T08SKYMYTHOS）。
> - 2. **Slack OAuth 回调地址**：复制并登记 /auth/enterprise/slack/callback 至 Slack App 的 Redirect URLs。
> - 3. **企业登录与个人授权**：控制 Slack SSO 登录策略（自动开户/仅限绑定）与成员个人 OAuth 授权入口。

> **Slack Canvas 官方 MCP 与权限隔离**
> 若团队需要由成员本人创建或编辑 Slack Canvas，请通过 Slack 官方 MCP 服务（`https://mcp.slack.com/mcp`）搭配用户 OAuth `canvases:read` / `canvases:write` 权限接入。SkyMythos 绝不会把 Managed Agent 机器人令牌冒充为成员个人 Canvas 授权。

自动开户会将新成员加入 `Public Workspace`。企业版登录返回的组匹配规则时还可通过 [IdP 组映射](zh/features/roles-permissions.md)追加角色。

## 第二部分：为 Managed Agent 绑定独立 Slack Bot

先保存智能体草稿以生成 Agent ID。绑定、解绑和通道开关立即生效。IM 版本模式保存在草稿中，由同一智能体的所有 IM 通道共享。保存后可将后续消息路由至已有发布版本，不必为调整策略再次发布。运行中或待审批的会话不会立即切断，如目标版本已变化，空闲后的下一条消息才会按目标版本切换。智能体定义的变更仍需发布。应用占用或个人授权问题参阅[通道排障](zh/im-integration/index.md)。

当组织渠道或企业 IM 配置就绪后，可为已创建的 Managed Agent 绑定独立 Slack 机器人：

### 在 Slack App 后台配置 Bot 权限与 Events API

为该智能体对应的 Slack App 配置 **Bot Token Scopes** 并安装到工作区获取 `Bot User OAuth Token`（必须以 `xoxb-` 开头）：
- 基础消息收发：`chat:write`、频道历史/消息读取权限（`channels:history`、`groups:history`、`im:history`、`mpim:history` 等）。
- <Enterprise /> **群聊上下文**。如需收录未提及机器人的频道讨论，在 **Event Subscriptions** 中除 `app_mention` 外，按需订阅 `message.channels` 和 `message.groups`。私信使用 `message.im`。
- 群文件收录：如需读取频道内分享的文件，须开通 `files:read`；服务端会通过 `files.info` 严格校验文件归属当前频道与消息后才下载（拒绝外部未知重定向或超限文件）。

### 在 Managed Agent 详情页绑定并复制 Events 回调地址

进入 **Managed Agents** → 打开目标 Managed Agent（先保存基础定义以生成 Agent ID）→ 打开 **概览 → 接入通道 → Slack → 配置**。填入机器人名称、`App ID`（`A...`）、`Bot Token`（`xoxb-...`）与 `Signing Secret`，点击**校验并绑定通道**。绑定成功后面板会展示 `已绑定凭据 ID` 与可一键复制的 **Slack Events 回调 URL**，将其填回 Slack App 的 **Event Subscriptions → Request URL** 并通过校验即可。

> **界面说明**：在智能体概览中配置 Slack 机器人并复制 Events 回调地址
> - 1. **Slack 渠道配置**：在概览的接入通道中选择 Slack 的配置入口。
> - 2. **通道开关与回调地址**：启停或解绑立即生效；复制 Events 回调 URL 至 Slack Event Subscriptions。
> - 3. **Slack 应用凭据**：填写 App ID、Bot Token 与 Signing Secret，点击校验并绑定通道。

## 群聊与私聊协作特性及排障

- **原生工作空间选择器与 Thread**：多工作空间或显式项目任务下，Slack Bot 会展示原生选择器供发起人确认目标空间；在频道 Thread 内发起或续聊时，进度更新与终答均严格保留在原 Thread 位置。
- **单条消息实时更新**：共享群运行期间，Slack Bot 使用 `chat.update` 持续刷新同一条进度消息并最终落定结果；若进度消息更新结果未知，终答仍会以独立消息可靠送达。
- **常见排障**：
  - 校验失败提示工作区不匹配：检查填写的 `xoxb-` Token 是否安装到了组织配置中登记的同一个 `Slack Workspace ID`（`T...`）。
  - 群里发消息无反应或漏消息：核对 Slack Event Subscriptions 是否同时订阅了 `message.channels` / `message.groups` 而不仅有 `app_mention`，并确认 `Signing Secret` 与 Slack App 后台完全一致。
  - **发言人身份**。独立机器人使用渠道发言人标识，不支持个人 OBO 委托。若工具要求个人授权，改用支持该授权方式的飞书或 Lark 通道。
