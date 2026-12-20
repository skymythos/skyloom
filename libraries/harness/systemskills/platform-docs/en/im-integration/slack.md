# Slack Integration Guide

> Configure Slack Enterprise SSO, single OAuth callback, and Workspace ID matching, plus independent Events API Role Bots for AI employees.

SkyMythos connects with **Slack** across two cleanly separated surfaces: **Organization SSO & Personal OAuth Grants** (`Settings → Enterprise IM → Slack`) and **Independent Role Bots** bound per managed AI employee via the Slack HTTP Events API.

## Architecture & Prerequisites

- **Organization SSO & Personal Grants**: Authenticates workspace members via `Client ID`, `Client Secret`, and a mandatory `Slack Workspace ID`, sharing one OAuth redirect URL (`/auth/enterprise/slack/callback`).
- **Independent Role Bots**: Slack is not used as a single shared Platform Bot; instead, each managed AI employee can bind its own Slack App (`App ID`, `xoxb-` Bot User OAuth Token, and `Signing Secret`) to join channels, capture files, keep thread context, and stream progress updates.
- **Reachable Callback Endpoint**: Slack Role Bots receive events via the HTTP Events API, so Slack must be able to reach SkyMythos's HTTPS callback endpoint.

## Part 1: Configure Enterprise SSO & Personal Grants

### Create a Slack App & Note Credentials

Open [Slack API Apps](https://api.slack.com/apps), create an app, and copy `Client ID` and `Client Secret` from **Basic Information → App Credentials**, along with your target **Slack Workspace ID** (e.g., `T01234567`, which must match the Team ID returned by OAuth).

### Register the Single OAuth Redirect URL

Under **OAuth & Permissions → Redirect URLs**, add SkyMythos's single callback endpoint:

```text
https://<your-domain>/auth/enterprise/slack/callback
```

### Save & Enable in SkyMythos

Open **Settings → Enterprise IM → Slack** (`settings/enterprise-im/slack`), fill in `Client ID`, write-only `Client Secret`, and `Slack Workspace ID`, toggle **Enterprise Login** and **Personal document authorization** as needed, and click **Save** (or **Set as active identity provider**).

> **Screenshot**: Slack organization settings: verify Slack Workspace ID matching and copy the single OAuth redirect URL
> - 1. **Client Keys & Workspace ID**: Enter Client ID, write-only Client Secret, and the exact Slack Workspace ID (e.g. T08SKYMYTHOS).
> - 2. **Slack OAuth Callback URL**: Add /auth/enterprise/slack/callback to OAuth & Permissions -> Redirect URLs in Slack.
> - 3. **Enterprise SSO & Grants**: Configure first-login provisioning policy and personal OAuth authorization.

> **Official Slack Canvas MCP & Permission Isolation**
> When members need to create or update Slack Canvases, configure the official Slack MCP server (`https://mcp.slack.com/mcp`) with user OAuth scopes `canvases:read` and `canvases:write`. SkyMythos never treats a Role Bot's messaging token as user Canvas authorization.

## Part 2: Bind an Independent Slack Bot to an AI Employee

Once Slack is selected for the organization, bind dedicated Slack bots to managed AI employees:

### Configure Bot Token Scopes & Event Subscriptions

In the role's Slack App, add **Bot Token Scopes** and install to your workspace to obtain a **Bot User OAuth Token** starting with `xoxb-`:
- **Messaging & Channel Read**: Grant `chat:write` and appropriate history scopes (`channels:history`, `groups:history`, `im:history`, `mpim:history`).
- **Important**: Under **Event Subscriptions**, subscribe to channel message events (`message.channels`, `message.groups`, `message.im`) in addition to `app_mention`—subscribing only to `app_mention` prevents capturing surrounding discussion context.
- **Group File Capture**: Grant `files:read` if members share files in channels; SkyMythos verifies channel and message ownership via `files.info` before downloading and rejects external redirects or oversized files.

### Validate & Bind in Channels Configuration

Open **Autopilot → Managed Agents** → select or create the target Managed Agent → go to **Overview → Channels** (or **Hosting & Channels** when creating). Select the Slack channel, enter `App ID` (`A...`), `Bot User OAuth Token` (`xoxb-...`), and `Signing Secret`, click **Verify credentials** for a read-only probe, review the verified workspace identity, then click **Confirm binding** and toggle the bot on.

> **Screenshot**: Bind an independent Slack App to a Managed Agent under **Overview → Channels** (or **Hosting & Channels**) using the two-step Verify and Confirm flow
> - 1. **Role IM Bot Credential Dialog**: Two-step validation verifies bot identity and workspace match before persisting credentials.
> - 2. **App ID, xoxb Token & Secret**: Requires a Bot User OAuth Token (xoxb-) and Signing Secret for inbound request verification.
> - 3. **Run Read-Only Validation**: Probes app identity and Slack workspace; clears plain-text secrets immediately upon validation.

## Collaboration Behavior & Troubleshooting

- **Native Workspace Picker & Threads**: In multi-workspace tasks, Slack bots render a native workspace selector. Conversations started in a Slack thread keep all progress updates and final replies in that exact thread.
- **In-Place Progress Updates**: Shared channel runs use `chat.update` to refresh a single status message in place; if a progress update outcome is uncertain, the final response is delivered as a standalone message to guarantee delivery.
- **Troubleshooting**:
  - **Workspace mismatch error**: Ensure the `xoxb-` token belongs to the exact `Slack Workspace ID` (`T...`) saved in organization settings.
  - **Bot misses regular channel messages**: Confirm Event Subscriptions include `message.channels` / `message.groups` rather than `app_mention` alone, and verify the `Signing Secret` matches Slack's Basic Information page.
  - **Execution blocked for unbound speaker**: Members must bind their Slack identity to SkyMythos via `IdentityLink` before triggering tasks.
