# Slack Integration Guide

> Configure Slack Enterprise SSO, single OAuth callback, and Workspace ID matching, plus independent Events API bots for Autopilot Managed Agents.

> Official URL: https://skymythos.ai/docs/im-integration/slack/

SkyMythos connects with **Slack** across two cleanly separated surfaces: **Organization SSO & Personal OAuth Grants** (`Platform → Enterprise identity → Slack`) and **Independent Managed Agent Slack Bots** configured under **Managed Agents** via the Slack HTTP Events API.

## Architecture & Prerequisites

- **Organization SSO & Personal Grants**: Authenticates workspace members via `Client ID`, `Client Secret`, and a mandatory `Slack Workspace ID`, sharing one OAuth redirect URL (`/auth/enterprise/slack/callback`).
- **Independent Managed Agent Bots**: Slack is not used as a single shared Platform Bot; instead, each Managed Agent can bind its own Slack App (`App ID`, `xoxb-` Bot Token, and `Signing Secret`) under **Managed Agents → Overview → Channels → Slack → Configure** to join channels, capture files, keep thread context, and stream progress updates.
- **Reachable Callback Endpoint**: Managed Agent Slack channels receive events via the HTTP Events API. After configuring the public base URL and binding the channel, copy the generated **Event callback URL** (`/api/v1/autopilot/im/connections/{connectionId}/events`) from the channel configuration dialog into Slack's **Event Subscriptions → Request URL**.

## Part 1: Configure Enterprise SSO & Personal Grants

### Create a Slack App & Note Credentials

Open [Slack API Apps](https://api.slack.com/apps), create an app, and copy `Client ID` and `Client Secret` from **Basic Information → App Credentials**, along with your target **Slack Workspace ID** (e.g., `T01234567`, which must match the Team ID returned by OAuth).

### Register the Single OAuth Redirect URL

Under **OAuth & Permissions → Redirect URLs**, add SkyMythos's single callback endpoint:

```text
https://<your-domain>/auth/enterprise/slack/callback
```

### Save & Enable in SkyMythos

Open **Platform → Enterprise identity → Slack** (`settings/enterprise-im/slack`), fill in `Client ID`, write-only `Client Secret`, and `Slack Workspace ID`, toggle **Enterprise Login** and **Personal document authorization** as needed, and click **Save** (or **Set as active identity provider**).

> **Screenshot**: Slack organization settings: verify Slack Workspace ID matching and copy the single OAuth redirect URL
> - 1. **Client Keys & Workspace ID**: Enter Client ID, write-only Client Secret, and the exact Slack Workspace ID (e.g. T08SKYMYTHOS).
> - 2. **Slack OAuth Callback URL**: Add /auth/enterprise/slack/callback to OAuth & Permissions -> Redirect URLs in Slack.
> - 3. **Enterprise SSO & Grants**: Configure first-login provisioning policy and personal OAuth authorization.

> **Official Slack Canvas MCP & Permission Isolation**
> When members need to create or update Slack Canvases, configure the official Slack MCP server (`https://mcp.slack.com/mcp`) with user OAuth scopes `canvases:read` and `canvases:write`. SkyMythos never treats a Managed Agent bot token as user Canvas authorization.

Auto-provisioning joins new members to `Public Workspace`. Enterprise [IdP mappings](en/features/roles-permissions.md) can also add roles when groups returned at login match a rule.

## Part 2: Bind an Independent Slack Bot to a Managed Agent

Save the agent draft to generate an Agent ID first. Binding, unbinding, and channel toggles take effect immediately. The IM version mode is saved in the draft and shared by all IM channels of the same agent. Once saved, it can route later messages to an existing published version without another release. Running sessions and sessions awaiting approval are not interrupted. If the target version changes, the next message after a session becomes idle switches to it. Changes to the agent definition still require publication. For app conflicts or personal tool authorization, see [channel troubleshooting](en/im-integration/index.md).

Once Slack is configured at the organization level, bind dedicated Slack bots to Managed Agents:

### Configure Bot Token Scopes & Event Subscriptions

In the agent's Slack App, add **Bot Token Scopes** and install to your workspace to obtain a **Bot User OAuth Token** starting with `xoxb-`:
- **Messaging & Channel Read**: Grant `chat:write` and appropriate history scopes (`channels:history`, `groups:history`, `im:history`, `mpim:history`).
- <Enterprise /> **Shared channel context.** To include discussions that do not mention the bot, subscribe to `message.channels` and `message.groups` as needed alongside `app_mention` under **Event Subscriptions**. Use `message.im` for direct messages.
- **Group File Capture**: Grant `files:read` if members share files in channels; SkyMythos verifies channel and message ownership via `files.info` before downloading and rejects external redirects or oversized files.

### Bind Credentials & Copy the Events Callback URL

Open **Managed Agents** → select your saved Managed Agent → open **Overview → Channels → Slack → Configure**. Enter the bot name, `App ID` (`A...`), `Bot Token` (`xoxb-...`), and `Signing Secret`, then click **Verify & bind channel**. Once bound, copy the displayed **Event callback URL** into your Slack App's **Event Subscriptions → Request URL**.

> **Screenshot**: Configure a Slack bot and copy its Events callback from the agent overview
> - 1. **Slack channel configuration**: Open Configure for Slack under the agent overview’s Channels.
> - 2. **Channel toggle and callback**: Toggles and unbinding take effect immediately; copy the Events URL to Slack Event Subscriptions.
> - 3. **Slack app credentials**: Enter the App ID, Bot Token and Signing Secret, then verify and bind the channel.

## Collaboration Behavior & Troubleshooting

- **Native Workspace Picker & Threads**: In multi-workspace tasks, Slack bots render a native workspace selector. Conversations started in a Slack thread keep all progress updates and final replies in that exact thread.
- **In-Place Progress Updates**: Shared channel runs use `chat.update` to refresh a single status message in place; if a progress update outcome is uncertain, the final response is delivered as a standalone message to guarantee delivery.
- **Troubleshooting**:
  - **Workspace mismatch error**: Ensure the `xoxb-` token belongs to the exact `Slack Workspace ID` (`T...`) saved in organization settings.
  - **Bot misses regular channel messages**: Confirm Event Subscriptions include `message.channels` / `message.groups` rather than `app_mention` alone, and verify the `Signing Secret` matches Slack's Basic Information page.
  - **Sender identity**. This independent bot uses the channel sender ID and cannot delegate calls through personal OBO credentials. Use Feishu or Lark for tools that require personal authorization.
