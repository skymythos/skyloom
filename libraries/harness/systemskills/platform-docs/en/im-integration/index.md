# Enterprise IM Integration Overview

> Connect Feishu, Lark International, Slack, WeCom, and DingTalk in SkyMythos with clear boundaries for SSO, 1:1 account linking, Platform Bots, and Managed Agent IM Runtimes.

> Official URL: https://skymythos.ai/docs/im-integration/

SkyMythos integrates with five enterprise IM platforms—**Feishu (China)**, **Lark (International)**, **Slack**, **WeCom**, and **DingTalk**. Organization or system administrators with the `platform.im_connectors:manage` permission manage channel settings under **Platform → Enterprise identity** (`settings?section=platform-im`), while independent IM bots are bound under **Managed Agents → Overview → Channels → Configure** (`agents/managed`) and supervised by the `autopilotim` runtime.

An agent can bind a channel while in draft. Publish at least one version before accepting conversations. One Managed Agent can configure multiple IM platforms. Save its draft to generate an Agent ID before configuring channels. Binding, unbinding, and channel toggles take effect immediately. The IM version mode, either follow the latest published version or pin a version, is stored in the agent draft and shared by all its IM channels. The saved policy applies to later routing. Pinning an existing published version does not require another release. Running sessions and sessions awaiting approval are not interrupted. If the target version changes, the next message after a session becomes idle switches to it. Changes to the agent definition still require publication. Check organization identity-source activation separately from the agent’s channel configuration.

## Five-Channel Capability Matrix

Both editions support direct messages with a managed agent. Whether a single bot receives group mentions depends on the channel and event subscriptions.

<Enterprise /> **Group collaboration** lets you bind multiple agents to a group, schedule group tasks and reports, and share a [group sandbox](en/features/dev-environments.md).

| IM Channel | Developer Console | Enterprise SSO | Shared Platform Bot | Managed Agent IM Bot (Transport & Credentials) | Personal Doc Grants / Sync | Built-in Feishu / Lark MCP |
| --- | --- | --- | --- | --- | --- | --- |
| **Feishu (China)** | `open.feishu.cn` | Supported (with auto-provisioning) | Supported (WebSocket) | Supported (WebSocket: `App ID` + `App Secret`) | Personal grants supported. Docx sync <Enterprise /> | Supported (personal authorization) |
| **Lark (International)** | `open.larksuite.com` | Supported (with auto-provisioning) | Supported (WebSocket) | Supported (WebSocket: `App ID` + `App Secret`) | Personal grants supported. Docx sync <Enterprise /> | Supported (personal authorization) |
| **Slack** | `api.slack.com/apps` | Supported (with auto-provisioning) | Not applicable (use Managed Agent bots) | Supported (HTTP Events API: `App ID` + `Bot Token` + `Signing Secret`) | Supported (personal grants & Canvas MCP) | Not applicable |
| **WeCom** | WeCom Admin Console | Not supported (IM collaboration only) | Not applicable (use Managed Agent bots) | Supported (Smart Bot WebSocket: `Bot ID` + `Secret`) | Not supported | Not applicable |
| **DingTalk** | `open.dingtalk.com` | Not supported (IM collaboration only) | Not applicable (use Managed Agent bots) | Supported (Stream mode: `AppKey` + `AppSecret` + `RobotCode`) | Not supported | Not applicable |

> **Screenshot**: Manage all five enterprise IM channels from Platform → Enterprise identity (settings?section=platform-im)
> - 1. **5 Enterprise IM Channels**: Lists Lark, Feishu, Slack, WeCom, and DingTalk with capability summaries.
> - 2. **Active Org Identity Provider**: Highlights the single active identity provider or IM channel and Platform Bot status.
> - 3. **Open Channel Settings**: Select Configure on any channel to enter its dedicated credentials and callback form.

## Open a shared group sandbox

<Enterprise /> Go to **Cloud PC → Group Sandbox → My groups** and select a connected IM group. Open **Group memories** for shared context or **Linked work** to find ongoing tasks. Send messages and discuss results in the original IM group.

## Set up multi-agent group chats

<Enterprise /> Open the [group sandbox](#group-sandbox) with an account that can manage the group. If the group has no workspace yet, select **Bind current workspace** in **Group overview**.

1. Open **Resident agents → Manage agents → Register agent**. Add each published agent or the platform default assistant.
2. Allow the sender to delegate and the recipient to accept delegations. Save, then select the responding agent under **Group message handling**.
3. Mention the bot in the IM group to start a task. In **Group overview**, select **View delegations** to see which agent took over.

## Schedule tasks and deliver group reports

<Enterprise /> Open a [group sandbox](#group-sandbox) bound to a workspace. In **Group overview**, select **Scheduled tasks → Manage schedules → New schedule**.

1. Name the task and select the platform default assistant or an active resident agent. Managed agents need a published version and an active IM connection. MCP tools that depend on per-user delegated credentials (OBO) cannot run unattended.
2. Set a cron expression, time zone and prompt. For example, use `0 9 * * 1-5` with `Asia/Shanghai` and ask the agent to post a summary of open tickets at 9 a.m. Monday through Friday.
3. Save and select **Run now**. Check **Run history** and confirm that the report arrived in the original IM group.

## Security & Identity Governance Boundaries

- **PostgreSQL Persistence Requirement**: Enterprise IM integrations require PostgreSQL-backed identity persistence. One `Organization` can store configurations for multiple channels, while **only one channel is active** as the organization identity provider or IM channel at any given time.
- **Write-Only Secrets**: `App Secret`, `Bot User OAuth Token`, and `Signing Secret` values are encrypted at rest upon saving or rotation and are never echoed back through UI forms or RPC responses.
- **Switching identity providers** changes the sign-in entry. Review active bindings on the previous provider and resolve any blockers shown in the console. Check sign-in, the platform bot, personal grants, and Managed Agent channels separately after the switch.
- **First-Login Provisioning & 1:1 Account Linking**: When auto-provisioning is enabled on Feishu, Lark, or Slack, first-time enterprise logins join `Public Workspace`. In Enterprise, groups returned at login can match [IdP mappings](en/features/roles-permissions.md) and add platform or other workspace roles. Existing local account members can bind, rebind, or unbind their **1:1 Enterprise IM sign-in identity** under **Account → Profile → Sign-in methods** (`/account/profile#login-methods`, unbinding requires a configured local password). **SkyMythos never auto-merges local accounts and enterprise accounts merely because email addresses match.**
- **Sender identity for Managed Agents**. Feishu and Lark can resolve a platform account using the tenant and user identifiers. Open groups may allow unlinked guests to participate. Personal tools still require the caller’s own account link and authorization. Independent Slack, WeCom, and DingTalk bots use channel sender IDs and do not support personal OBO identity mapping.

> **Screenshot**: Bind, rebind, or unbind your 1:1 Enterprise IM identity under Account → Profile → Sign-in methods (/account/profile#login-methods)
> - 1. **Account Profile Login Methods**: Centrally manage your local sign-in password and 1:1 enterprise IM identity link.
> - 2. **1:1 Enterprise IM Link & Controls**: Shows the linked provider; requires a local password before unbinding and never auto-merges accounts by email.

## Channel binding and personal authorization troubleshooting

- **App credential conflict**: If an App ID is already used by another Managed Agent or a shared platform connection, use a dedicated app for the new bot. To reuse an app bound to another agent, first assess the impact and unbind its old channel to release the claim. Use a new app when the existing one is used by a shared platform connection, so login and other capabilities are not disrupted.
- **Personal tool authorization**: If an MCP call requests authorization, follow the prompt to the console. Enterprise connector authorization is under **Connectors → Enterprise connections**, MCP OAuth is under the corresponding **Connectors** entry, and personal credentials are configured for the MCP under **Personal environment**. Feishu or Lark may send an authorization link in a private message from the platform assistant. If that fails, follow the chat instructions to the console. Complete your own identity link and authorization, then return to the bot and ask again.

## Channel-Specific Setup Guides

Follow the illustrated step-by-step guide for your IM platform:

- **Feishu (China) Integration Guide** (`en/im-integration/feishu.md`) — Set up a Feishu custom app, WebSocket Platform Bot, SSO callback, Docx knowledge imports, and built-in Feishu / Lark MCP.
- **Lark (International) Integration Guide** (`en/im-integration/lark.md`) — Configure LarkSuite endpoints, single OAuth callback, persistent Platform Bot, SSO, and built-in Feishu / Lark MCP access.
- **Slack Integration Guide** (`en/im-integration/slack.md`) — Configure Slack Workspace SSO and personal grants, then bind independent Events API bots in Managed Agents.
- **WeCom Integration Guide** (`en/im-integration/wecom.md`) — Activate WeCom as the organization IM channel and bind Smart Bot WebSocket credentials to Managed Agents.
- **DingTalk Integration Guide** (`en/im-integration/dingtalk.md`) — Activate DingTalk as the organization IM channel and bind internal Stream-mode robots to Managed Agents.
