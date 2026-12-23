# Lark (International) Integration Guide

> Configure Lark International (larksuite.com) custom apps, OAuth callback URL, WebSocket Platform Bot, Docx imports, and built-in Feishu / Lark MCP access.

> Official URL: https://skymythos.ai/docs/im-integration/lark/

**Lark (International)** serves global deployments using `open.larksuite.com` and is completely isolated from Feishu (China). SkyMythos maintains a dedicated provider ID (`lark`), encrypted credentials, OAuth callback path, and identity binding namespace for Lark.

> **Keep Lark International and Feishu Separate**
> Lark International apps must be created in `open.larksuite.com` and use `/auth/enterprise/lark/callback`. If your organization uses Feishu (China), see the [Feishu Integration Guide](en/im-integration/feishu.md).

## Capability Overview

- **Enterprise SSO**: Sign in to SkyMythos with Lark accounts and configure bound-only or `Public Workspace` auto-provisioning rules.
- **Shared Platform Bot**: Receives DMs, group `@` mentions, and interactive card triggers (`card.action.trigger`) over Lark's persistent WebSocket connection—no public inbound message webhook required.
- <Enterprise /> **Explicit Docx Knowledge Sync**: Workspace Admins import specified Lark Docx URLs into Knowledge Bases without crawling entire drives.
- **Built-in MCP and Managed Agent bots**: Supports personal OAuth grants for built-in Feishu / Lark MCP as well as dedicated Lark bots bound under **Managed Agents → Overview → Channels → Configure**.

## Step 1: Create a Custom App in Lark Developer Console

### Create the Custom App & Copy Credentials

Open the [Lark Developer Console](https://open.larksuite.com/app), create a **Custom App**, and note its `App ID` and `App Secret` under **Credentials & Basic Info**.

### Enable Bot & Availability Scope

Under **Add Features → Bot**, enable the bot capability and set availability scope for your target departments and users.

## Step 2: Configure Credentials, Tenant Check & Single Callback

1. Sign in as `Organization Admin` and navigate to **Platform → Enterprise identity → Lark** (`settings/enterprise-im/lark`).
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
> - 3. **Bot and personal content grants**: Enable Platform Bot, Enterprise Login, document sync and built-in Feishu / Lark MCP as needed.

## Step 3: Enable Platform Bot, Permissions & Persistent Connection

### Import Recommended Permissions JSON

Under **Recommended permissions**, click **Copy permissions JSON**, and import it under **Permissions & Scopes** in Lark Developer Console (covering messaging, `cardkit:card:write`, `docs:document.content:read`, and `offline_access`).

### Enable Persistent Connection Events

Under **Events & Callbacks → Event Configuration**, choose **Receive events through persistent connection** and add `im.message.receive_v1`. Under **Callback Configuration**, also choose persistent connection and add `card.action.trigger`.

### Publish & Activate in SkyMythos

Publish the app release in Lark, then click **Save and Activate** (or **Save**) in SkyMythos.

## Step 4: Enterprise Login & Personal Content Grants

- **Login Policy**: Choose bound-only identities or automatic `Public Workspace` membership on first login. Enterprise [IdP mappings](en/features/roles-permissions.md) can add roles when returned groups match. Accounts never auto-merge by matching email.
- **Personal OAuth Grants**: Enable **Personal document authorization**, then enable **Allow document sync** and **Allow Agents to use built-in Feishu / Lark MCP** as needed. Members authorize individually under **Connectors** (`connectors`). Reading app metadata requires `application:application:self_manage`; re-authorize members whenever app scopes are updated.
- <Enterprise /> Once authorized, workspace admins can import a specific Lark Docx URL in [Knowledge Sync](en/features/knowledge-suite/knowledge-sync.md).
- **Seed Environment Variables**: `FUSION_LARK_APP_ID`, `FUSION_LARK_APP_SECRET`, `FUSION_PUBLIC_BASE_URL`, and `FUSION_LARK_AUTO_PROVISION` seed initial setups only when no admin database revision exists.

> **Screenshot**: Members authorize their personal Lark accounts under Connectors for Docx imports and built-in MCP access
> - 1. **Authorization filters**: Filter connections by availability or configuration status.
> - 2. **Browse Marketplace**: Open Marketplace to install MCP capabilities.
> - 3. **Connections and personal grants**: Review and manage model, code hosting and enterprise content connections.

## Step 5 (Optional): Bind an Independent Lark Bot to a Managed Agent

Save the agent draft to generate an Agent ID first. Binding, unbinding, and channel toggles take effect immediately. The IM version mode is saved in the draft and shared by all IM channels of the same agent. Once saved, it can route later messages to an existing published version without another release. Running sessions and sessions awaiting approval are not interrupted. If the target version changes, the next message after a session becomes idle switches to it. Changes to the agent definition still require publication. For app conflicts or personal tool authorization, see [channel troubleshooting](en/im-integration/index.md).

- **Bind a Managed Agent Bot**: To give a Managed Agent its own Lark bot identity, open **Managed Agents** (`agents/managed`) → select the agent → **Overview → Channels → Lark → Configure**, enter a dedicated Lark Custom App `App ID` and `App Secret`, click **Verify & bind channel**, and enable the channel (with follow-latest or pinned release tracking).
- **Troubleshooting**:
  - **Tenant verification fails**: Check that credentials come from `open.larksuite.com` rather than `open.feishu.cn`.
  - **Interactive cards do not respond**: Verify `card.action.trigger` is subscribed under persistent connection callbacks and `cardkit:card:write` is approved.
  - **Callback fails behind port-forwarding or reverse proxy**: Confirm `Public Base URL` matches the exact browser origin.
