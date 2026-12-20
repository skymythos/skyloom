# WeCom Integration Guide

> Enable WeCom as the organization IM channel and bind Smart Bot WebSocket credentials to managed AI employees for group @mentions and DM collaboration.

SkyMythos connects to **WeCom** as an organization IM channel using the **WeCom Smart Bot API WebSocket** (`wss://openws.work.weixin.qq.com`), enabling teammates to collaborate with managed AI employees directly in WeCom DMs and group chats.

## Positioning & Capability Boundaries

> **WeCom Supports IM Collaboration Only (No Enterprise SSO)**
> WeCom currently enables **independent Role Bots for managed AI employees** and does not provide WeCom SSO sign-in, directory sync, or external document imports. Switching your organization channel to WeCom disables SSO and legacy Role Bots from the previous provider, while local username/password sign-in remains unaffected.

- **Smart Bot WebSocket Transport**: The Control Plane connects outbound to `wss://openws.work.weixin.qq.com`, so **no public inbound message webhook port is required**.
- **Credential Scope**: You must use WeCom **Smart Bot API mode** credentials (`Bot ID` and `Secret`). Standard group webhook bots cannot be used as a substitute.

## Step 1: Enable WeCom as the Organization IM Channel

### Select WeCom in Settings

Sign in as `Organization Admin` and open **Settings → Enterprise IM → WeCom** (`settings/enterprise-im/wecom`).

### Save & Set as Organization IM Channel

Click **Save** on first setup, then click **Set as organization IM channel** (confirming the switch prompt if another provider is currently active). Once active, managed AI employees can bind WeCom Smart Bots.

> **Screenshot**: Enable WeCom under Settings → Enterprise IM → WeCom; individual Smart Bot credentials are bound per AI employee
> - 1. **WeCom Organization Channel**: Selects WeCom as the active organization IM collaboration channel.
> - 2. **IM-Only Scope Notice**: Clarifies that enterprise SSO is not enabled on WeCom and bot secrets live on each AI employee.
> - 3. **Active IM Channel Status**: Once saved and activated, AI employees can bind WeCom Smart Bot credentials.

## Step 2: Create an API-Mode Smart Bot in WeCom

1. Open the WeCom Admin Console, navigate to Smart Bot management, and create a bot configured for **API / persistent connection mode**.
2. Copy the generated `Bot ID` and `Secret`, and assign visibility to the target employees or departments.
3. **Single-Connection Replacement Rule**: WeCom allows only one active WebSocket subscription per Smart Bot—**a new connection immediately replaces the bot's existing connection**. Never run the same `Bot ID` across staging and production clusters simultaneously.

## Step 3: Bind the WeCom Smart Bot to an AI Employee

### Open Channels Configuration & Enter Credentials

Open **Autopilot → Managed Agents** → select or create the target Managed Agent → go to **Overview → Channels** (or **Hosting & Channels** when creating). Select the WeCom channel and enter the Smart Bot's `Bot ID` and `Secret`.

### Understand Pending Connection Verification

Clicking **Verify credentials** validates credential format and marks the preview as **Pending connection verification** (`verificationPending`)—it does not open a temporary socket or confirm bot ownership until committed. Click **Confirm binding** and enable the bot so the single authoritative Control Plane worker acquires the lease and connects to `wss://openws.work.weixin.qq.com`.

> **Screenshot**: Bind a WeCom Smart Bot to a managed AI employee using its Bot ID and Secret
> - 1. **Group @ Mention & Socket Notice**: Warns that group chats only receive @mentions and a new socket replaces any existing connection.
> - 2. **Smart Bot ID & Secret**: Enter API-mode Smart Bot credentials (group webhook URLs are not supported).
> - 3. **Validate & Connect via Worker**: Checks credential shape, then connects through the Control Plane worker once confirmed and enabled.

## Usage Rules & Troubleshooting

- **Group Chats Receive `@mentions` Only**: In WeCom group chats, only messages explicitly `@mentioning` the bot are delivered to SkyMythos; unmentioned group chatter is not captured as context.
- **First-Time Identity Binding**: Unbound speakers receive an identity binding link (`/role-im/identity`). After signing in to SkyMythos and posting the confirmation command back to the chat, subsequent requests run strictly under that user's own workspace permissions.
- **DM Workspace Selection & Voice Transcripts**:
  - When workspace selection is needed in DMs, up to 6 options render as native template card buttons; longer lists or names gracefully fall back to text commands.
  - WeCom voice messages that include provider speech-to-text transcripts are processed as text prompts.
- **Troubleshooting**:
  - **Frequent disconnects**: Confirm no other environment or stale worker instance is connecting with the same `Bot ID` and `Secret`.
  - **Stuck in "Waiting for first connection check"**: Verify outbound network egress to `wss://openws.work.weixin.qq.com` and ensure the role bot toggle is enabled.
