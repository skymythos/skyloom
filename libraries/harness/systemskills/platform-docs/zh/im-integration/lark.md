# 国际版 Lark 接入指南

> 配置国际版 Lark（larksuite.com）自建应用、独立 OAuth 回调、长连接平台 Bot、知识库指定文档导入与内置飞书 / Lark MCP 授权。

> 官方文档：https://skymythos.ai/zh/docs/im-integration/lark/

**国际版 Lark（Lark International）**面向海外及跨国团队部署，与中国区飞书在开发者后台、API 域名与授权端点上完全分离。SkyMythos 为 Lark 维护独立的 Provider ID（`lark`）、凭据记录、OAuth 回调与成员绑定命名空间。

> **Lark 与飞书不能混用配置**
> 请务必确认企业账号所属区域：国际版 Lark 应用必须创建在 `open.larksuite.com`，回调路径必须使用 `/auth/enterprise/lark/callback`。若企业使用中国区飞书，请参考[飞书接入指南](zh/im-integration/feishu.md)。

## 接入能力概览

- **企业统一登录（SSO）**：支持 Lark 账号单点登录及 `Public Workspace` 自动开户策略配置。
- **平台共享 Bot**：通过 Lark WebSocket 长连接实时接收私聊、群聊 `@` 消息与卡片交互回调（`card.action.trigger`），无需暴露公网入站消息 Webhook。
- <Enterprise /> **知识库 Docx 受控同步**：Workspace Admin 可粘贴指定 Lark Docx URL 拉取正文至知识库，不自动爬取整个云盘空间。
- **内置 MCP 与托管代理独立机器人**：成员可通过个人 OAuth 授权内置飞书 / Lark MCP，也支持在 **Managed Agents → 概览 → 接入通道 → 配置** 为托管智能体绑定独立 Lark 机器人应用。

## 第一步：在 Lark Developer Console 创建自建应用

### 创建 Custom App 并获取凭据

访问 [Lark Developer Console](https://open.larksuite.com/app) 创建企业自建应用（Custom App），在 **Credentials & Basic Info** 获取 `App ID` 与 `App Secret`。

### 启用 Bot 能力并设置可用范围

在 **Add Features → Bot** 启用机器人功能，并将应用可用范围覆盖需要协作的部门与成员。

## 第二步：配置 Lark 凭据、租户核验与单一回调

1. 以 `Organization Admin` 身份打开 Web Console **平台 → 企业身份 → Lark**（`settings/enterprise-im/lark`）。
2. 输入 `App ID` 与 `App Secret`，点击**验证凭据**确认 Lark 租户 Key 自动识别成功。
3. 在 Lark Developer Console 的 **Security Settings → Redirect URLs** 登记唯一回调地址：

```text
https://<your-domain>/auth/enterprise/lark/callback
```

4. 如私有化部署需要显式校验国际版授权与 API 端点，请核对以下环境变量：
   - `FUSION_LARK_AUTHORIZATION_URL=https://accounts.larksuite.com/open-apis/authen/v1/authorize`
   - `FUSION_LARK_API_BASE_URL=https://open.larksuite.com`

> **界面说明**：国际版 Lark 详情配置页：统一管理应用凭据、专属 OAuth 回调以及 Bot、登录和个人内容授权
> - 1. **国际版 Lark 应用凭据**：输入 Lark Custom App 的 App ID 与只写加密保存的 App Secret 并校验租户。
> - 2. **Lark 专属回调路径**：仅需在 Lark 开发者后台登记 /auth/enterprise/lark/callback 这一个重定向 URL。
> - 3. **平台 Bot 与个人内容授权**：按需启用平台 Bot、企业登录、文档同步及内置飞书 / Lark MCP。

## 第三步：配置平台 Bot、权限导入与长连接

### 批量导入推荐权限

在「推荐权限配置」中点击**复制权限 JSON** 后前往 Lark 后台 **Permissions & Scopes** 批量导入，重点核对消息收发、`cardkit:card:write`、`docs:document.content:read` 与 `offline_access`。

### 配置 WebSocket 长连接与回调

在 **Events & Callbacks → Event Configuration** 选择 **Receive events through persistent connection**（长连接模式），添加事件 `im.message.receive_v1`；在回调配置中同样启用长连接并订阅 `card.action.trigger`。

### 发布版本并保存激活

在 Lark 后台发布新版本后，回到控制台点击**保存并设为当前身份源**（如已有其他激活渠道，可按页面引导保存后再切换激活）。

## 第四步：企业登录与个人内容授权

- **登录策略**：可选择「仅允许已绑定身份登录」或「首次登录自动创建组织成员」。自动开户会加入 `Public Workspace`，企业版登录返回的组匹配规则时还可追加角色，详见 [IdP 组映射](zh/features/roles-permissions.md)。平台不会因邮箱相同自动合并本地已有账号。
- **成员个人授权**：开启「个人内容授权」，并按需开启「允许文档同步」和「允许 Agent 使用内置飞书 / Lark MCP」后，成员需前往 **连接器**（`connectors`）完成本人 Lark OAuth 授权。权限清单以 Lark 后台实际批准的用户权限为准；若需读取应用自身元信息，需开通 `application:application:self_manage`，变更权限后请成员重新授权。
- <Enterprise /> 授权完成后，工作空间管理员可在[知识库同步](zh/features/knowledge-suite/knowledge-sync.md)中输入指定的 Lark Docx 链接，拉取文档。
- **灾备初始化变量**：首次启动可使用 `FUSION_LARK_APP_ID`、`FUSION_LARK_APP_SECRET`、`FUSION_PUBLIC_BASE_URL` 与 `FUSION_LARK_AUTO_PROVISION` 预置配置，数据库已有管理员修订时不会被覆盖。

> **界面说明**：成员在「连接器」完成本人 Lark 账号授权，以使用内置 MCP 或同步授权文档
> - 1. **授权状态筛选**：按全部、可使用、待配置或状态待确认查看连接。
> - 2. **浏览能力市场**：前往能力市场安装需要的 MCP。
> - 3. **连接与个人授权**：查看模型、代码托管和企业内容连接的状态并管理授权。

## 第五步（可选）：为 Managed Agent 绑定独立 Lark 机器人与排障

先保存智能体草稿以生成 Agent ID。绑定、解绑和通道开关立即生效。IM 版本模式保存在草稿中，由同一智能体的所有 IM 通道共享。保存后可将后续消息路由至已有发布版本，不必为调整策略再次发布。运行中或待审批的会话不会立即切断，如目标版本已变化，空闲后的下一条消息才会按目标版本切换。智能体定义的变更仍需发布。应用占用或个人授权问题参阅[通道排障](zh/im-integration/index.md)。

- **绑定 Managed Agent 独立机器人**：如需让托管智能体拥有独立的 Lark 机器人形象与会话入口，请在 **Managed Agents**（`agents/managed`）进入目标智能体的 **概览 → 接入通道 → Lark → 配置**，填入该专属 Lark Custom App 的 `App ID` 与 `App Secret`，点击**校验并绑定通道**并开启通道开关即可（支持按“跟随最新发布版本”或“固定版本”运行）。
- **常见排障**：
  - 若 Lark 提示租户不匹配或登录失败，请检查是否错误使用了中国区飞书凭据或 `open.feishu.cn` 端点。
  - 若群内发送消息后卡片无法点击交互，请核对是否同时订阅了长连接回调 `card.action.trigger` 且应用已批准 `cardkit:card:write`。
  - 若端口转发或反向代理下 OAuth 回调失败，请确认 `Public Base URL` 与浏览器地址栏 Origin 完全一致。
