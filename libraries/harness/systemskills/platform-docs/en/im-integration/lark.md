# Lark (International) Integration Guide

> Configure Lark International (larksuite.com) custom apps, OAuth callback URL, WebSocket Platform Bot, Docx imports, and built-in Feishu/Lark MCP (`lark-mcp`) personal connection grants.

**Lark (International)** serves global deployments using `open.larksuite.com` and is completely isolated from Feishu (China). SkyMythos maintains a dedicated provider ID (`lark`), encrypted credentials, OAuth callback path, and identity binding namespace for Lark.

> **Keep Lark International and Feishu Separate**
> Lark International apps must be created in `open.larksuite.com` and use `/auth/enterprise/lark/callback`. If your organization uses Feishu (China), see the [Feishu Integration Guide](/docs/im-integration/feishu).

## Capability Overview

- **Enterprise SSO**: Sign in to SkyMythos with Lark accounts and configure bound-only or `Public Workspace` auto-provisioning rules.
- **Shared Platform Bot**: Receives DMs, group `@` mentions, and interactive card triggers (`card.action.trigger`) over Lark's persistent WebSocket connection—no public inbound message webhook required.
- **Explicit Docx Knowledge Sync**: Workspace Admins import specified Lark Docx URLs into Knowledge Bases without crawling entire drives.
- **Built-in Feishu/Lark MCP (`lark-mcp`) & Role Bots**: Supports personal connection authorization for the built-in Feishu/Lark MCP (`lark-mcp`) as well as dedicated Role IM Bots per Managed Agent.

## Step 1: Create a Custom App in Lark Developer Console

### Create the Custom App & Copy Credentials

Open the [Lark Developer Console](https://open.larksuite.com/app), create a **Custom App**, and note its `App ID` and `App Secret` under **Credentials & Basic Info**.

### Enable Bot & Availability Scope

Under **Add Features → Bot**, enable the bot capability and set availability scope for your target departments and users.

## Step 2: Configure Credentials, Tenant Check & Single Callback

1. Sign in as `Organization Admin` and navigate to **Settings → Enterprise IM → Lark** (`settings/enterprise-im/lark`).
2. Enter `App ID` and `App Secret`, then click **Verify Credentials** to confirm SkyMythos resolves your Lark tenant key automatically.
3. In Lark Developer Console under **Security Settings → Redirect URLs**, register the single OAuth callback URL:

```text
https://<your-domain>/auth/enterprise/lark/callback
```

4. For self-hosted or explicit endpoint environments, verify the international Lark URLs:
   - `FUSION_LARK_AUTHORIZATION_URL=https://accounts.larksuite.com/open-apis/authen/v1/authorize`
   - `FUSION_LARK_API_BASE_URL=https://open.larksuite.com`

> **Screenshot**: Lark International settings: verify tenant identity, register /auth/enterprise/lark/callback, and enable capabilities
> - 1. **Lark App Credentials**: Enter the Lark Custom App ID and write-only App Secret, then verify tenant identity.
> - 2. **Lark OAuth Callback URL**: Register /auth/enterprise/lark/callback as the single redirect URL in Lark Developer Console.
> - 3. **Bot, Sync & Built-in MCP Scopes**: Enable Platform Bot, Enterprise Login, Knowledge Sync, and Built-in Feishu/Lark Tools.

## Step 3: Enable Platform Bot, Permissions & Persistent Connection

### Import Recommended Permissions JSON

Expand **Recommended permissions**, click **Copy permissions JSON**, and import it under **Permissions & Scopes** in Lark Developer Console (covering messaging, `cardkit:card:write`, `docs:document.content:read`, and `offline_access`).

### Enable Persistent Connection Events

Under **Events & Callbacks → Event Configuration**, choose **Receive events through persistent connection** and add `im.message.receive_v1`. Under **Callback Configuration**, also choose persistent connection and add `card.action.trigger`.

### Publish & Activate in SkyMythos

Publish the app release in Lark, then click **Save and Activate** (or **Save**) in SkyMythos.

## Step 4: Enterprise Login, Document Sync & Built-in Feishu/Lark MCP Grants

- **Login Policy**: Choose bound-only identities or automatic `Public Workspace` member creation on first login; accounts never auto-merge by matching email.
- **Personal OAuth Grants**: Once **Personal document authorization** and its sub-toggles (**Allow Knowledge Base document sync** / **Allow Agents to use built-in Feishu/Lark tools**, legacy toggle name: *Allow Agents to use Lark CLI*) are enabled, members complete personal **Built-in Feishu/Lark MCP (`lark-mcp`)** connection authorization individually under **Connectors** (`connectors`). Reading app metadata requires `application:application:self_manage`; re-authorize members whenever app scopes are updated.
- **Seed Environment Variables**: `FUSION_LARK_APP_ID`, `FUSION_LARK_APP_SECRET`, `FUSION_PUBLIC_BASE_URL`, and `FUSION_LARK_AUTO_PROVISION` seed initial setups only when no admin database revision exists.

> **Screenshot**: Members authorize their personal Lark accounts under Connectors for Docx imports and built-in Feishu/Lark MCP (`lark-mcp`) actions
> - 1. **Authorization Status Tabs**: Quickly inspect Ready, Needs Setup, or Pending personal authorizations.
> - 2. **Browse Capabilities MCPs**: Explore companion MCP servers in Capabilities.
> - 3. **Git, Enterprise & Personal Tokens**: Manage or revoke your personal Lark OAuth grant at any time.

## Step 5 (Optional): Bind an Independent Lark Role Bot & Troubleshoot

- **Bind a Role Bot**: To give a Managed Agent its own Lark bot identity, open **Autopilot → Managed Agents → Overview → Channels** (or **Hosting & Channels** when creating) and supply a dedicated Lark Custom App `App ID` and `App Secret`.
- **Troubleshooting**:
  - **Tenant verification fails**: Check that credentials come from `open.larksuite.com` rather than `open.feishu.cn`.
  - **Interactive cards do not respond**: Verify `card.action.trigger` is subscribed under persistent connection callbacks and `cardkit:card:write` is approved.
  - **Callback fails behind port-forwarding or reverse proxy**: Confirm `Public Base URL` matches the exact browser origin.
