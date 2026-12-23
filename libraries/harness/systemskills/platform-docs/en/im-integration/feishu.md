# Feishu (China) Integration Guide

> Configure a Feishu custom enterprise app, single OAuth callback, WebSocket Platform Bot, Docx knowledge sync, built-in Feishu / Lark MCP access, and Managed Agent IM Bots.

> Official URL: https://skymythos.ai/docs/im-integration/feishu/

**Feishu (China)** delivers SkyMythos's full enterprise IM feature set—supporting **Enterprise SSO**, a shared **Platform Bot**, independent **Autopilot Managed Agent IM Bots**, scoped **Docx Knowledge Sync**, and **Built-in Feishu / Lark MCP** personal authorization.

> **Strict Isolation Between Feishu and Lark International**
> Feishu (`open.feishu.cn`) and Lark International (`open.larksuite.com`) maintain separate provider IDs, stored configurations, OAuth callback paths, and identity bindings. If your team uses Lark International, follow the [Lark International Integration Guide](en/im-integration/lark.md).

## Capability Overview

| Capability | Details & Boundaries |
| --- | --- |
| **Enterprise SSO** | Uses `/auth/enterprise/feishu/callback` for Web Console sign-in with configurable bound-only or `Public Workspace` auto-provisioning rules. |
| **Shared Platform Bot** | Receives DMs, `@` mentions, and interactive cards via WebSocket long connection—no public inbound message webhook required. |
| **Knowledge sync** <Enterprise /> | After a member grants access in Connectors, workspace admins can import a selected Feishu Docx document into a knowledge base. |
| **Built-in Feishu / Lark MCP** | Allows Agents to invoke Feishu user-scoped APIs under the member's own OAuth grant, recording exact granted scopes returned by Feishu. |

## Step 1: Create a Feishu Custom Enterprise App

### Create the Custom App & Copy Credentials

Sign in to the [Feishu Open Platform](https://open.feishu.cn/app), create a **Custom Enterprise App**, and copy its `App ID` (`cli_xxx`) and `App Secret` from **Credentials & Basic Info**.

### Enable the Bot Feature

Under **Add Features**, enable **Bot** and configure availability scope so target team members and groups can access the app.

## Step 2: Enter Credentials & Register One OAuth Callback

1. Sign in as `Organization Admin` and open **Platform → Enterprise identity → Feishu** (`settings/enterprise-im/feishu`).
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

Toggle **Platform Bot** on, then click **Copy permissions JSON** under **Recommended permissions**. Paste it into **Permissions & Scopes → Batch Import/Export** in the Feishu console (covers messaging, `cardkit:card:write`, document, and user scopes) and submit approval.

### Subscribe to Events via Persistent Connection

Under **Events & Callbacks → Event Configuration**, choose **Receive events through persistent connection** (WebSocket—no public webhook URL needed) and add:
- `im.message.receive_v1` (DM and group chat messages)
- In **Callback Configuration**, also select persistent connection and add `card.action.trigger` (card button, approval, and form callbacks)

### Publish App Version & Save Configuration

Create and publish a release version in the Feishu developer console. Return to SkyMythos and click **Save and Activate** (or **Save**), then confirm **Server status** transitions to `Connected`.

## Step 4: Enable Enterprise Login & Personal Content Grants

- **Enterprise Login & First-Login Policy**: Toggle **Enterprise Login** and choose `Allow bound identities only (default)` or `Create organization member on first login` (joins the new member to `Public Workspace`). In Enterprise, matching groups returned at login can add roles through [IdP mappings](en/features/roles-permissions.md). Accounts are never merged by matching email.
- **Personal document access.** Check that Feishu grants `docs:document.content:read` and `offline_access` before enabling **Personal document authorization** and **Allow document sync**. Members then authorize their accounts in **Connectors**.
- <Enterprise /> Once authorized, workspace admins can import a specific Feishu Docx URL in [Knowledge Sync](en/features/knowledge-suite/knowledge-sync.md).
- **Built-in Feishu / Lark MCP**: Enable **Allow Agents to use built-in Feishu / Lark MCP** as needed and have members authorize their own accounts under **Connectors**. Reading app metadata requires `application:application:self_manage`; ask members to re-authorize whenever app scopes change.
- **Bootstrap / Disaster Recovery Env Vars**: Initial deployments may seed config via `FUSION_LARK_APP_ID`, `FUSION_LARK_APP_SECRET`, `FUSION_PUBLIC_BASE_URL`, and `FUSION_LARK_AUTO_PROVISION` (overridden once an admin saves a database revision).

> **Screenshot**: Once Personal document authorization is enabled, members complete their own Feishu OAuth grant under Connectors
> - 1. **Authorization filters**: Filter connections by availability or configuration status.
> - 2. **Browse Marketplace**: Open Marketplace to install MCP capabilities.
> - 3. **Connections and personal grants**: Review and manage model, code hosting and enterprise content connections.

## Step 5 (Optional): Bind an Independent Feishu Bot to a Managed Agent

Save the agent draft to generate an Agent ID first. Binding, unbinding, and channel toggles take effect immediately. The IM version mode is saved in the draft and shared by all IM channels of the same agent. Once saved, it can route later messages to an existing published version without another release. Running sessions and sessions awaiting approval are not interrupted. If the target version changes, the next message after a session becomes idle switches to it. Changes to the agent definition still require publication. For app conflicts or personal tool authorization, see [channel troubleshooting](en/im-integration/index.md).

To let a Managed Agent (including one bound to an existing Employee role) join chats with its own Feishu bot identity:

1. Create a separate Feishu custom app for that agent, enable Bot + persistent connection events, and publish it.
2. In SkyMythos, open **Managed Agents** (`agents/managed`), select the target agent, and open **Overview → Channels → Feishu → Configure**.
3. Enter the bot name, `App ID`, and `App Secret`, choose whether IM tracks the latest published version or a pinned release, click **Verify & bind channel**, and toggle the bot on so teammates can `@mention` it in Feishu chats.

> **Platform Bot & Web Collaboration Boundaries**
> Configure independent IM bots under Managed Agents. Binding multiple agents to the same group through the platform bot requires Enterprise group collaboration.

## Verification & Troubleshooting

- **OAuth Redirect Mismatch**: Verify the browser origin matches `Public Base URL` and that Feishu lists `https://<your-domain>/auth/enterprise/feishu/callback` (not `/lark/callback`).
- **Platform Bot Connection Failed**: Confirm the Bot feature is enabled, persistent connection is active for events, the latest app version is published, and no other channel currently holds the shared Platform Bot slot.
- **Member Actions Rejected in Chat**: Confirm the speaking member has completed `IdentityLink` binding and personal OAuth in **Connectors**; SkyMythos never substitutes another member's token.
