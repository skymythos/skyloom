# 企业 IM 接入总览

> 在 SkyMythos 中规划并接入飞书、国际版 Lark、Slack、企业微信与钉钉，理解统一登录、平台 Bot、数字员工独立 Bot 与个人授权边界。

SkyMythos 支持接入 **飞书（Feishu）**、**国际版 Lark**、**Slack**、**企业微信（WeCom）** 与 **钉钉（DingTalk）** 五大企业 IM 渠道。所有渠道均由组织管理员在 `设置 → 企业 IM`（`settings?section=platform-im`）统一维护，保存后即时生效，无需重启服务。

## 五大渠道能力对比总表

不同 IM 平台在企业统一登录（SSO）、平台共享 Bot、数字员工独立 Role Bot 与外部文档授权上的能力边界如下表所示，请按组织实际使用的办公软件选择对应接入路径：

| IM 渠道 | 开放平台入口 | 企业统一登录（SSO） | 平台共享 Bot | 数字员工独立 Role Bot（接入协议） | 个人内容授权 / 知识同步 | 内置飞书/Lark MCP（`lark-mcp`）个人连接授权 |
| --- | --- | --- | --- | --- | --- | --- |
| **飞书（Feishu）** | `open.feishu.cn` | 支持（含自动开户策略） | 支持（WebSocket 长连接） | 支持（WebSocket 长连接） | 支持（指定 Docx URL 拉取） | 支持（个人连接授权） |
| **国际版 Lark** | `open.larksuite.com` | 支持（含自动开户策略） | 支持（WebSocket 长连接） | 支持（WebSocket 长连接） | 支持（指定 Docx URL 拉取） | 支持（个人连接授权） |
| **Slack** | `api.slack.com/apps` | 支持（含自动开户策略） | 不适用（使用独立 Role Bot） | 支持（HTTP Events API） | 支持个人授权与 Canvas MCP | 不适用 |
| **企业微信（WeCom）** | 企业微信管理后台 | 不支持（仅开放 IM 协同） | 不适用（使用独立 Role Bot） | 支持（智能机器人 WebSocket） | 不支持 | 不适用 |
| **钉钉（DingTalk）** | `open.dingtalk.com` | 不支持（仅开放 IM 协同） | 不适用（使用独立 Role Bot） | 支持（企业内部应用 Stream 模式） | 不支持 | 不适用 |

> **界面说明**：在「设置 → 企业 IM」（settings?section=platform-im）统一查看全部 5 个渠道状态并进入独立配置页
> - 1. **企业 IM 5 大渠道目录**：集中列出 Lark、飞书、Slack、企业微信与钉钉五类组织渠道及其能力说明。
> - 2. **当前激活组织身份源**：明确标示当前唯一生效的组织身份源/IM 渠道以及平台 Bot 启用状态。
> - 3. **进入单渠道详情配置**：点击任意渠道右侧「配置」按钮，进入该平台的独立凭据、回调与能力设置页。

## 安全与身份治理边界

- **持久化模式要求**：企业 IM 连接器要求部署启用 PostgreSQL 持久化身份模式。同一个 `Organization` 可保存多组渠道配置，但同一时间**仅激活一组**当前组织身份源或 IM 渠道。
- **App Secret 只写不回显**：`App Secret`、`Bot Token`、`Signing Secret` 等敏感凭据保存或轮换后均加密落库，控制台页面与 RPC 接口绝不回显明文。
- **单一渠道切换影响**：当组织当前已激活飞书 / Lark / Slack 企业登录时，若切换至「企业微信」或「钉钉」等仅 IM 渠道，原渠道的企业统一登录与旧渠道下的 Role Bot 连接将立即停用（本地账户登录不受影响）；已有企业身份绑定时须先完成身份重绑。
- **首次登录策略（Auto Provision）**：开启自动开户时，首次通过飞书、Lark 或 Slack 登录的成员仅会在 `Public Workspace` 自动创建 `Member` 身份；关闭自动开户时，管理员必须预先建立显式的 `IdentityLink`。**SkyMythos 绝不会仅凭邮箱相同而自动合并本地账号与企业账号。**
- **成员发言不放大权限**：无论是平台共享 Bot 还是数字员工独立 Role Bot，在私聊或群聊中处理执行请求时均按当前发言人的 `IdentityLink` 恢复其本人平台账号与工作空间权限；普通群内未绑定成员的发言只可按群规则收录，绝不越权触发任务或透传他人授权。

## 按渠道查看接入指南

请选择贵司使用的 IM 平台，按照图文分步指南完成开发者后台配置、控制台登记与验收：

- **飞书（Feishu）接入指南** (`zh/im-integration/feishu.md`) — 配置中国区飞书自建应用、WebSocket 长连接平台 Bot、SSO 回调、知识库 Docx 同步与内置飞书/Lark MCP（`lark-mcp`）个人连接授权。
- **国际版 Lark 接入指南** (`zh/im-integration/lark.md`) — 配置 Lark International 独立端点与回调、平台长连接 Bot、企业登录及内置飞书/Lark MCP（`lark-mcp`）个人连接授权。
- **Slack 接入指南** (`zh/im-integration/slack.md`) — 配置 Slack Workspace SSO 登录与个人授权，并为数字员工绑定基于 Events API 的独立 Slack Bot。
- **企业微信（WeCom）接入指南** (`zh/im-integration/wecom.md`) — 启用企业微信组织 IM 渠道，并通过智能机器人 API WebSocket 长连接绑定托管数字员工。
- **钉钉（DingTalk）接入指南** (`zh/im-integration/dingtalk.md`) — 启用钉钉组织 IM 渠道，通过企业内部应用 Stream 模式接入数字员工独立机器人与群 @ 协作。
