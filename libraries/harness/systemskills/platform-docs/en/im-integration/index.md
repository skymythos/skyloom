# Enterprise IM Integration Overview

> Connect Feishu, Lark International, Slack, WeCom, and DingTalk in SkyMythos with clear boundaries for SSO, Platform Bots, Role Bots, and personal grants.

SkyMythos integrates with five enterprise IM platforms—**Feishu (China)**, **Lark (International)**, **Slack**, **WeCom**, and **DingTalk**. Organization Admins manage every channel centrally under **Settings → Enterprise IM** (`settings?section=platform-im`), and saved changes take effect immediately without restarting services.

## Five-Channel Capability Matrix

Each IM platform supports a distinct combination of Enterprise SSO, shared Platform Bot, per-role independent Role Bots, and user-authorized document access. Choose the guide matching your organization's messaging platform:

| IM Channel | Developer Console | Enterprise SSO | Shared Platform Bot | Independent Role Bot (Transport) | Personal Doc Grants / Sync | Built-in Lark MCP (`lark-mcp`) |
| --- | --- | --- | --- | --- | --- | --- |
| **Feishu (China)** | `open.feishu.cn` | Supported (with auto-provisioning) | Supported (WebSocket) | Supported (WebSocket) | Supported (explicit Docx URLs) | Supported (personal connection grant) |
| **Lark (International)** | `open.larksuite.com` | Supported (with auto-provisioning) | Supported (WebSocket) | Supported (WebSocket) | Supported (explicit Docx URLs) | Supported (personal connection grant) |
| **Slack** | `api.slack.com/apps` | Supported (with auto-provisioning) | Not applicable (use Role Bots) | Supported (HTTP Events API) | Supported (personal grants & Canvas MCP) | Not applicable |
| **WeCom** | WeCom Admin Console | Not supported (IM collaboration only) | Not applicable (use Role Bots) | Supported (Smart Bot WebSocket) | Not supported | Not applicable |
| **DingTalk** | `open.dingtalk.com` | Not supported (IM collaboration only) | Not applicable (use Role Bots) | Supported (Internal App Stream mode) | Not supported | Not applicable |

> **Screenshot**: Manage all five enterprise IM channels from Settings → Enterprise IM (settings?section=platform-im)
> - 1. **5 Enterprise IM Channels**: Lists Lark, Feishu, Slack, WeCom, and DingTalk with capability summaries.
> - 2. **Active Org Identity Provider**: Highlights the single active identity provider or IM channel and Platform Bot status.
> - 3. **Open Channel Settings**: Select Configure on any channel to enter its dedicated credentials and callback form.

## Security & Identity Governance Boundaries

- **PostgreSQL Persistence Requirement**: Enterprise IM integrations require PostgreSQL-backed identity persistence. One `Organization` can store configurations for multiple channels, while **only one channel is active** as the organization identity provider or IM channel at any given time.
- **Write-Only Secrets**: `App Secret`, `Bot User OAuth Token`, and `Signing Secret` values are encrypted at rest upon saving or rotation and are never echoed back through UI forms or RPC responses.
- **Channel Switching Impact**: Switching an organization from an SSO-enabled channel (Feishu, Lark, or Slack) to an IM-only channel (**WeCom** or **DingTalk**) immediately disables enterprise SSO login and legacy Role Bot connections on the previous channel. Local password sign-in remains unaffected, and existing external `IdentityLink` records must be rebound if switching SSO providers.
- **First-Login Provisioning Policy**: When auto-provisioning is enabled on Feishu, Lark, or Slack, first-time enterprise logins create a `Member` solely inside `Public Workspace`. When disabled, an explicit `IdentityLink` must exist beforehand. **SkyMythos never auto-merges local accounts and enterprise accounts merely because email addresses match.**
- **Per-Speaker Permission Restoration**: Both the Platform Bot and independent Role Bots restore the speaking user's own `IdentityLink` and workspace permissions when handling execution requests. Messages from unbound members in shared group chats may be captured per group policy without elevating privileges or borrowing another user's credentials.

## Channel-Specific Setup Guides

Follow the illustrated step-by-step guide for your IM platform:

- **Feishu (China) Integration Guide** (`/docs/im-integration/feishu`) — Set up a Feishu custom app, WebSocket Platform Bot, SSO callback, Docx knowledge imports, and built-in Feishu/Lark MCP (`lark-mcp`) personal connection grants.
- **Lark (International) Integration Guide** (`/docs/im-integration/lark`) — Configure LarkSuite endpoints, single OAuth callback, persistent Platform Bot, SSO, and built-in Feishu/Lark MCP (`lark-mcp`) personal connection grants.
- **Slack Integration Guide** (`/docs/im-integration/slack`) — Configure Slack Workspace SSO and personal grants, then bind independent Events API bots to AI employees.
- **WeCom Integration Guide** (`/docs/im-integration/wecom`) — Activate WeCom as the organization IM channel and connect Smart Bot WebSocket bots to managed AI employees.
- **DingTalk Integration Guide** (`/docs/im-integration/dingtalk`) — Activate DingTalk as the organization IM channel and bind internal Stream-mode robots to managed AI employees.
