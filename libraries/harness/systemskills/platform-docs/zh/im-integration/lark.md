# 国际版 Lark 接入指南

> 配置国际版 Lark（larksuite.com）自建应用、独立 OAuth 回调、长连接平台 Bot、知识库指定文档导入与内置飞书/Lark MCP（`lark-mcp`）个人连接授权。

**国际版 Lark（Lark International）**面向海外及跨国团队部署，与中国区飞书在开发者后台、API 域名与授权端点上完全分离。SkyMythos 为 Lark 维护独立的 Provider ID（`lark`）、凭据记录、OAuth 回调与成员绑定命名空间。

> **Lark 与飞书不能混用配置**
> 请务必确认企业账号所属区域：国际版 Lark 应用必须创建在 `open.larksuite.com`，回调路径必须使用 `/auth/enterprise/lark/callback`。若企业使用中国区飞书，请参考[飞书接入指南](zh/im-integration/feishu.md)。

## 接入能力概览

- **企业统一登录（SSO）**：支持 Lark 账号单点登录及 `Public Workspace` 自动开户策略配置。
- **平台共享 Bot**：通过 Lark WebSocket 长连接实时接收私聊、群聊 `@` 消息与卡片交互回调（`card.action.trigger`），无需暴露公网入站消息 Webhook。
- **知识库 Docx 受控同步**：Workspace Admin 可粘贴指定 Lark Docx URL 拉取正文至知识库，不自动爬取整个云盘空间。
- **内置飞书/Lark MCP（`lark-mcp`）与独立 Role Bot**：支持成员个人内置飞书/Lark MCP（`lark-mcp`）连接授权，也支持为单个托管 Agent 绑定独立 Lark 机器人应用。

## 第一步：在 Lark Developer Console 创建自建应用

### 创建 Custom App 并获取凭据

访问 [Lark Developer Console](https://open.larksuite.com/app) 创建企业自建应用（Custom App），在 **Credentials & Basic Info** 获取 `App ID` 与 `App Secret`。

### 启用 Bot 能力并设置可用范围

在 **Add Features → Bot** 启用机器人功能，并将应用可用范围覆盖需要协作的部门与成员。

## 第二步：配置 Lark 凭据、租户核验与单一回调

1. 以 `Organization Admin` 身份打开 Web Console **设置 → 企业 IM → Lark**（`settings/enterprise-im/lark`）。
2. 输入 `App ID` 与 `App Secret`，点击**校验凭据**确认 Lark 租户 Key 自动识别成功。
3. 在 Lark Developer Console 的 **Security Settings → Redirect URLs** 登记唯一回调地址：

```text
https://<your-domain>/auth/enterprise/lark/callback
```

4. 如私有化部署需要显式校验国际版授权与 API 端点，请核对以下环境变量：
   - `FUSION_LARK_AUTHORIZATION_URL=https://accounts.larksuite.com/open-apis/authen/v1/authorize`
   - `FUSION_LARK_API_BASE_URL=https://open.larksuite.com`

> **界面说明**：国际版 Lark 详情配置页：统一管理应用凭据、专属 OAuth 回调以及 Bot/登录/内置飞书/Lark MCP 能力
> - 1. **国际版 Lark 应用凭据**：输入 Lark Custom App 的 App ID 与只写加密保存的 App Secret 并校验租户。
> - 2. **Lark 专属回调路径**：仅需在 Lark 开发者后台登记 /auth/enterprise/lark/callback 这一个重定向 URL。
> - 3. **平台 Bot 与工具/文档能力**：按需启用平台 Bot、企业登录，以及文档同步与「允许 Agent 使用内置飞书/Lark 工具」能力开关。

## 第三步：配置平台 Bot、权限导入与长连接

### 批量导入推荐权限

在页面展开「推荐权限配置」，点击**复制权限 JSON** 后前往 Lark 后台 **Permissions & Scopes** 批量导入，重点核对消息收发、`cardkit:card:write`、`docs:document.content:read` 与 `offline_access`。

### 配置 WebSocket 长连接与回调

在 **Events & Callbacks → Event Configuration** 选择 **Receive events through persistent connection**（长连接模式），添加事件 `im.message.receive_v1`；在回调配置中同样启用长连接并订阅 `card.action.trigger`。

### 发布版本并保存激活

在 Lark 后台发布新版本后，回到控制台点击**保存并设为当前身份源**（如已有其他激活渠道，可按页面引导保存后再切换激活）。

## 第四步：企业登录、知识库同步与内置飞书/Lark MCP 个人连接授权

- **登录策略**：可选择「仅允许已绑定身份登录」或「首次登录自动创建组织成员（仅加入 `Public Workspace`）」，平台不会因邮箱相同自动合并本地已有账号。
- **成员个人授权**：开启「个人内容授权」及其子开关「允许知识库文档同步」「允许 Agent 使用内置飞书/Lark 工具」（原名「允许 Agent 使用 Lark CLI」）后，成员需前往 **连接器**（`connectors`）完成本人 **内置飞书/Lark MCP（`lark-mcp`）** 个人连接授权。权限清单以 Lark 后台实际批准的用户权限为准；若需读取应用自身元信息，需开通 `application:application:self_manage`，变更权限后请成员重新授权。
- **灾备初始化变量**：首次启动可使用 `FUSION_LARK_APP_ID`、`FUSION_LARK_APP_SECRET`、`FUSION_PUBLIC_BASE_URL` 与 `FUSION_LARK_AUTO_PROVISION` 预置配置，数据库已有管理员修订时不会被覆盖。

> **界面说明**：成员在「连接器」完成本人 Lark 账号授权，方可使用内置飞书/Lark MCP（`lark-mcp`）或同步授权文档
> - 1. **授权状态筛选页签**：快速定位待配置或需重新授权的企业连接。
> - 2. **前往能力市场关联 MCP**：配合外部 MCP 工具扩展企业工作流。
> - 3. **Lark 个人连接管理**：通过 OAuth 完成个人身份与文档授权，支持随时一键撤销。

## 第五步（可选）：绑定托管 Agent 独立 Lark Bot 与排障

- **绑定独立 Role Bot**：如需让托管 Agent 拥有独立的 Lark 机器人形象与会话入口，可在 **Autopilot → Managed Agents → 概览 → 接入通道**（新建时为 **托管与接入**）中填入该 Agent 专属 Lark 应用的 `App ID` 与 `App Secret`。
- **常见排障**：
  - 若 Lark 提示租户不匹配或登录失败，请检查是否错误使用了中国区飞书凭据或 `open.feishu.cn` 端点。
  - 若群内发送消息后卡片无法点击交互，请核对是否同时订阅了长连接回调 `card.action.trigger` 且应用已批准 `cardkit:card:write`。
  - 若端口转发或反向代理下 OAuth 回调失败，请确认 `Public Base URL` 与浏览器地址栏 Origin 完全一致。
