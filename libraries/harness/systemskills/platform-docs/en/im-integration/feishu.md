# Feishu (China) Integration Guide

> Configure a Feishu custom enterprise app, single OAuth callback, WebSocket Platform Bot, Docx knowledge sync, built-in Feishu/Lark MCP (`lark-mcp`) personal connection grants, and Managed Agent bots.

**Feishu (China)** delivers SkyMythos's full enterprise IM feature set—supporting **Enterprise SSO**, a shared **Platform Bot**, independent **Managed Agent Bots**, scoped **Docx Knowledge Sync**, and **Built-in Feishu/Lark MCP (`lark-mcp`)** personal connection authorization.

> **Strict Isolation Between Feishu and Lark International**
> Feishu (`open.feishu.cn`) and Lark International (`open.larksuite.com`) maintain separate provider IDs, stored configurations, OAuth callback paths, and identity bindings. If your team uses Lark International, follow the [Lark International Integration Guide](/docs/im-integration/lark).

## Capability Overview

| Capability | Details & Boundaries |
| --- | --- |
| **Enterprise SSO** | Uses `/auth/enterprise/feishu/callback` for Web Console sign-in with configurable bound-only or `Public Workspace` auto-provisioning rules. |
| **Shared Platform Bot** | Receives DMs, `@` mentions, and interactive cards via WebSocket long connection—no public inbound message webhook required. |
| **Personal Grants & Knowledge Sync** | After members authorize in `Connectors`, Workspace Admins can import explicit Feishu Docx URLs into Knowledge Bases without crawling entire drives. |
| **Built-in Feishu/Lark MCP (`lark-mcp`)** | Allows Agents to invoke Feishu user-scoped capabilities under the member's own OAuth grant, recording exact granted scopes returned by Feishu. |

## Step 1: Create a Feishu Custom Enterprise App

### Create the Custom App & Copy Credentials

Sign in to the [Feishu Open Platform](https://open.feishu.cn/app), create a **Custom Enterprise App**, and copy its `App ID` (`cli_xxx`) and `App Secret` from **Credentials & Basic Info**.

### Enable the Bot Feature

Under **Add Features**, enable **Bot** and configure availability scope so target team members and groups can access the app.

## Step 2: Enter Credentials & Register One OAuth Callback

1. Sign in as `Organization Admin` and open **Settings → Enterprise IM → Feishu** (`settings/enterprise-im/feishu`).
2. Enter `App ID` and `App Secret` (`App Secret` is write-only after saving; leaving it blank retains the stored secret), and verify the read-only **Public Base URL** matches your browser origin.
3. Click **Verify Credentials** so SkyMythos validates the app and automatically resolves your enterprise `Tenant Key`.
4. Copy the single OAuth Redirect URL shown on the page and add it under **Security Settings → Redirect URLs** in the Feishu developer console (shared by SSO login and personal grants via single-use OAuth state tokens):

```text
https://<your-domain>/auth/enterprise/feishu/callback
```

> **Screenshot**: Feishu detail configuration: verify app credentials, copy the single OAuth callback URL, and toggle capabilities
> - 1. **Credentials & Tenant Check**: Enter App ID / App Secret and click Verify Credentials to auto-identify the Feishu tenant key.
> - 2. **Single OAuth Callback URL**: Copy this URL into Feishu Security Settings -> Redirect URLs for both SSO and member grants.
> - 3. **Bot, SSO & Content Grants**: Enable Platform Bot (with one-click permissions JSON), Enterprise Login, and Content Grants.

## Step 3: Configure Platform Bot, Scopes & Long Connection

### Bulk-Import Recommended Permissions JSON

Toggle **Platform Bot** on, expand **Recommended permissions**, and click **Copy permissions JSON**. Paste it into **Permissions & Scopes → Batch Import/Export** in the Feishu console (covers messaging, `cardkit:card:write`, document, and user scopes) and submit approval.

### Subscribe to Events via Persistent Connection

Under **Events & Callbacks → Event Configuration**, choose **Receive events through persistent connection** (WebSocket—no public webhook URL needed) and add:
- `im.message.receive_v1` (DM and group chat messages)
- In **Callback Configuration**, also select persistent connection and add `card.action.trigger` (card button, approval, and form callbacks)

### Publish App Version & Save Configuration

Create and publish a release version in the Feishu developer console. Return to SkyMythos and click **Save and Activate** (or **Save**), then confirm **Server status** transitions to `Connected`.

## Step 4: Enable Enterprise Login, Document Sync & Built-in Feishu/Lark MCP

- **Enterprise Login & First-Login Policy**: Toggle **Enterprise Login** and choose `Allow bound identities only (default)` or `Create organization member on first login` (creates a `Member` solely in `Public Workspace`; never merges accounts by matching email). **Prerequisites**: Members signing in via Feishu Enterprise Login must have a valid email bound to their Feishu account, and the Feishu custom enterprise app must have the permission to read user email addresses (such as `contact:user.email:readonly`); otherwise sign-in fails with `profile_incomplete`.
- **Personal Document Grants & Knowledge Sync**: Enable **Personal document authorization** and its sub-toggle **Allow Knowledge Base document sync** (`docs:document.content:read` and `offline_access` required in Feishu). Members then open **Connectors** (`connectors`) to authorize their own account before admins run explicit Docx imports per [External Sync & Quality Governance](/docs/knowledge-sync).
- **Allow Agents to Use Built-in Feishu/Lark Tools**: Enable **Allow Agents to use built-in Feishu/Lark tools** (legacy label: *Allow Agents to use Lark CLI*) so members can complete personal **Built-in Feishu/Lark MCP (`lark-mcp`)** connection authorization in **Connectors** without duplicating scope lists in SkyMythos. Reading app metadata requires `application:application:self_manage`; ask members to re-authorize whenever app scopes change.
- **Bootstrap / Disaster Recovery Env Vars**: Initial deployments may seed config via `FUSION_LARK_APP_ID`, `FUSION_LARK_APP_SECRET`, `FUSION_PUBLIC_BASE_URL`, and `FUSION_LARK_AUTO_PROVISION` (overridden once an admin saves a database revision).

> **Screenshot**: Once Personal document authorization is enabled, members complete their own Feishu OAuth grant under Connectors
> - 1. **Authorization Status Tabs**: Filter personal connectors across All, Ready, Needs Setup, and Pending.
> - 2. **Browse Capabilities MCPs**: Jump to Capabilities to discover workspace or public MCP tool servers.
> - 3. **Git, Enterprise & Personal Tokens**: Click Manage on the Feishu enterprise connector to complete or revoke personal OAuth.

## Step 5 (Optional): Bind an Independent Feishu Bot to a Managed Agent

To let a shared Managed Agent (for example, a Code Reviewer or HR Specialist) join chats with its own Feishu bot identity:

1. Create a separate Feishu custom app for that agent, enable Bot + persistent connection events, and publish it.
2. In SkyMythos, open **Autopilot → Managed Agents**, select or create the target Managed Agent, and go to **Overview → Channels** (or **Hosting & Channels** when creating).
3. Select the Feishu channel, enter that app's `App ID` and `App Secret`, complete read-only verification and confirm binding, then toggle the bot on so teammates can `@mention` the agent in Feishu chats.

## Verification & Troubleshooting

- **Enterprise Login Fails with `profile_incomplete`**: Confirm that the signing-in member has a valid email bound in Feishu (client or admin console), and that the Feishu custom enterprise app has the `contact:user.email:readonly` permission granted and published in the latest app version.
- **OAuth Redirect Mismatch**: Verify the browser origin matches `Public Base URL` and that Feishu lists `https://<your-domain>/auth/enterprise/feishu/callback` (not `/lark/callback`).
- **Platform Bot Connection Failed**: Confirm the Bot feature is enabled, persistent connection is active for events, the latest app version is published, and no other channel currently holds the shared Platform Bot slot.
- **Member Actions Rejected in Chat**: Confirm the speaking member has completed `IdentityLink` binding and personal OAuth in **Connectors**; SkyMythos never substitutes another member's token.
