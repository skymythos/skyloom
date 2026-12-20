# Slack 接入指南

> 配置 Slack 企业统一登录（SSO）、单一 OAuth 回调与 Workspace ID 核验，并为托管数字员工绑定基于 HTTP Events API 的独立 Slack Bot。

SkyMythos 对 **Slack** 提供两条相互配合、权限边界清晰的接入链路：**组织级企业统一登录与个人授权**（`设置 → 企业 IM → Slack`），以及**托管数字员工独立 Slack Role Bot**（通过 HTTP Events API 接入频道与私聊协同）。

## 能力架构与前置要求

- **组织身份与个人授权**：支持通过 `Client ID`、`Client Secret` 与必填 `Slack Workspace ID` 打通 Slack 企业 SSO 登录与成员个人 OAuth 授权（统一使用单一回调 `/auth/enterprise/slack/callback`）。
- **独立 Role Bot**：Slack 侧暂不作为全平台共享「平台 Bot」使用，而是支持在各**托管数字员工**详情页为其绑定独立的 Slack App Bot（`App ID` + `xoxb-` Bot Token + `Signing Secret`），实现频道协作、群文件收录、Thread 续聊与进度更新。
- **公网/可达回调要求**：Slack Role Bot 采用 HTTP Events API 接收事件，因此 Slack 服务器必须能够通过 HTTPS 访问 SkyMythos 的角色连接回调地址。

## 第一部分：配置组织企业登录（SSO）与个人授权

### 在 Slack API 控制台创建应用并获取凭据

登录 [Slack API Apps](https://api.slack.com/apps) 创建 Slack App，进入 **Basic Information → App Credentials** 记录 `Client ID` 与 `Client Secret`，并确认目标工作区的 **Slack Workspace ID**（形如 `T01234567`，必须与 OAuth 返回的 Team ID 完全一致）。

### 登记唯一 OAuth Redirect URL

在 Slack App 后台 **OAuth & Permissions → Redirect URLs** 中添加 SkyMythos 唯一回调地址：

```text
https://<your-domain>/auth/enterprise/slack/callback
```

### 在 SkyMythos 保存并启用能力

打开 **设置 → 企业 IM → Slack**（`settings/enterprise-im/slack`），填入 `Client ID`、`Client Secret`（只写不回显）与 `Slack Workspace ID`，按需开启「企业登录（含首次登录策略）」与「个人内容授权」，保存并在需要作为组织身份源时点击**设为当前身份源**。

> **界面说明**：Slack 组织接入配置页：校验 Workspace ID 一致性并配置唯一 OAuth 回调地址
> - 1. **Client 凭据与 Workspace ID**：填写 Client ID、只写加密的 Client Secret 与必填的 Slack Workspace ID（如 T08SKYMYTHOS）。
> - 2. **Slack OAuth 回调地址**：复制并登记 /auth/enterprise/slack/callback 至 Slack App 的 Redirect URLs。
> - 3. **企业登录与个人授权**：控制 Slack SSO 登录策略（自动开户/仅限绑定）与成员个人 OAuth 授权入口。

> **Slack Canvas 官方 MCP 与权限隔离**
> 若团队需要由成员本人创建或编辑 Slack Canvas，请通过 Slack 官方 MCP 服务（`https://mcp.slack.com/mcp`）搭配用户 OAuth `canvases:read` / `canvases:write` 权限接入。SkyMythos 绝不会把 Role Bot 的消息权限冒充为成员个人 Canvas 授权。

## 第二部分：为数字员工绑定独立 Slack Bot

当组织渠道设置为 Slack 后，可为已发布的托管数字员工绑定各自独立的 Slack 机器人：

### 在 Slack App 后台配置 Bot 权限与 Events API

为该数字员工对应的 Slack App 配置 **Bot Token Scopes** 并安装到工作区获取 `Bot User OAuth Token`（必须以 `xoxb-` 开头）：
- 基础消息收发：`chat:write`、频道历史/消息读取权限（`channels:history`、`groups:history`、`im:history`、`mpim:history` 等）。
- **重要提醒**：在 **Event Subscriptions** 中除 `app_mention` 外，请按需订阅频道消息事件（如 `message.channels`、`message.groups`、`message.im`），否则机器人将无法收录群内非 `@` 讨论上下文。
- 群文件收录：如需读取频道内分享的文件，须开通 `files:read`；服务端会通过 `files.info` 严格校验文件归属当前频道与消息后才下载（拒绝外部未知重定向或超限文件）。

### 在接入通道配置中执行两步校验并绑定

进入 **Autopilot → Managed Agents** → 打开或创建目标托管 Agent → 进入 **概览 → 接入通道**（新建时为 **托管与接入**），选择 Slack 渠道并依次填入 `App ID`（如 `A...`）、`Bot User OAuth Token`（`xoxb-...`）与 `Signing Secret`，点击**校验凭据**完成只读探测，核对 Bot 身份与工作区信息无误后点击**确认绑定**并开启启用开关。

> **界面说明**：在 Managed Agent 的「概览 → 接入通道」（新建时为「托管与接入」）中填入独立 Slack 应用凭据并完成两步验证
> - 1. **Managed Agent 独立 Bot 配置**：采用「校验凭据 → 确认绑定」两步流程，确认归属与工作区一致后再落库。
> - 2. **App ID · xoxb Token · Secret**：仅接受 Bot User OAuth Token（xoxb- 开头），Signing Secret 用于入站请求签名校验。
> - 3. **提交只读凭据校验**：探测应用身份与所属 Slack Workspace；校验成功后立即清空页面表单中的明文密钥。

## 群聊与私聊协作特性及排障

- **原生工作空间选择器与 Thread**：多工作空间或显式项目任务下，Slack Bot 会展示原生选择器供发起人确认目标空间；在频道 Thread 内发起或续聊时，进度更新与终答均严格保留在原 Thread 位置。
- **单条消息实时更新**：共享群运行期间，Slack Bot 使用 `chat.update` 持续刷新同一条进度消息并最终落定结果；若进度消息更新结果未知，终答仍会以独立消息可靠送达。
- **常见排障**：
  - 校验失败提示工作区不匹配：检查填写的 `xoxb-` Token 是否安装到了组织配置中登记的同一个 `Slack Workspace ID`（`T...`）。
  - 群里发消息无反应或漏消息：核对 Slack Event Subscriptions 是否同时订阅了 `message.channels` / `message.groups` 而不仅有 `app_mention`，并确认 `Signing Secret` 与 Slack App 后台完全一致。
  - 点击交互或调用任务提示未绑定账号：成员需先完成个人 Slack 与 SkyMythos 账号关联（`IdentityLink`）。
