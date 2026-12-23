# WeCom Integration Guide

> Enable WeCom as the organization IM channel and bind Smart Bot WebSocket credentials on Autopilot Managed Agents for group @mentions and DM collaboration.

> Official URL: https://skymythos.ai/docs/im-integration/wecom/

SkyMythos connects to **WeCom** as an organization IM channel using the **WeCom Smart Bot API WebSocket** (`wss://openws.work.weixin.qq.com`), enabling teammates to collaborate with Autopilot Managed Agents directly in WeCom DMs and group chats.

## Positioning & Capability Boundaries

> **WeCom Supports IM Collaboration Only (No Enterprise SSO)**
> WeCom currently enables **independent bots for Autopilot Managed Agents** and does not provide WeCom SSO sign-in, directory sync, or external document imports. Switching your organization channel to WeCom disables the previous provider's SSO and role bot connections. Local password sign-in remains available. Check each Managed Agent channel separately.

- **Smart Bot WebSocket Transport**: The Control Plane connects outbound to `wss://openws.work.weixin.qq.com`, so **no public inbound message webhook port is required**.
- **Credential Scope**: You must use WeCom **Smart Bot API mode** credentials (`Bot ID` and `Secret`). Standard group webhook bots cannot be used as a substitute.

## Step 1: Enable WeCom as the Organization IM Channel

### Select WeCom in Settings

Sign in as `Organization Admin` and open **Platform → Enterprise identity → WeCom** (`settings/enterprise-im/wecom`).

### Save & Set as Organization IM Channel

Click **Save** on first setup, then click **Set as organization IM channel** (confirming the switch prompt if another provider is currently active). Once active, managed AI employees can bind WeCom Smart Bots.

> **Screenshot**: Enable WeCom under Platform → Enterprise identity → WeCom; individual Smart Bot credentials are bound on each Managed Agent
> - 1. **WeCom Organization Channel**: Selects WeCom as the active organization IM collaboration channel.
> - 2. **IM-Only Scope Notice**: Clarifies that enterprise SSO is not enabled on WeCom and bot secrets live on each Managed Agent.
> - 3. **Active IM Channel Status**: Once saved and activated, Managed Agents can bind WeCom Smart Bot credentials.

## Step 2: Create an API-Mode Smart Bot in WeCom

1. Open the WeCom Admin Console, navigate to Smart Bot management, and create a bot configured for **API / persistent connection mode**.
2. Copy the generated `Bot ID` and `Secret`, and assign visibility to the target employees or departments.
3. **Single-Connection Replacement Rule**: WeCom allows only one active WebSocket subscription per Smart Bot—**a new connection immediately replaces the bot's existing connection**. Never run the same `Bot ID` across staging and production clusters simultaneously.

## Bind the WeCom Smart Bot to a Managed Agent

Save the agent draft to generate an Agent ID first. Binding, unbinding, and channel toggles take effect immediately. The IM version mode is saved in the draft and shared by all IM channels of the same agent. Once saved, it can route later messages to an existing published version without another release. Running sessions and sessions awaiting approval are not interrupted. If the target version changes, the next message after a session becomes idle switches to it. Changes to the agent definition still require publication. For app conflicts or personal tool authorization, see [channel troubleshooting](en/im-integration/index.md).

### Open Channel Configuration & Enter Credentials

Open **Managed Agents** (`agents/managed`) → select a saved Managed Agent → open **Overview → Channels → WeCom → Configure**. Enter the bot name, IM version strategy, `Bot ID`, and `Secret`.

### Validate & Connect via `autopilotim`

Click **Verify & bind channel** and toggle the channel on. Credentials are encrypted at rest, and the single authoritative `autopilotim` Control Plane worker acquires a lease and connects to `wss://openws.work.weixin.qq.com`, routing every conversation into stateful `DomainSession`s.

> **Screenshot**: Configure a WeCom Smart Bot from the agent overview
> - 1. **WeCom channel configuration**: Open Configure for WeCom under the agent overview’s Channels.
> - 2. **Name, version mode and credentials**: Enter the bot name, Bot ID and Secret; version settings are saved to the agent draft.
> - 3. **Verify and bind**: Submit credentials for verification; binding and channel toggles take effect immediately.

## Usage Rules & Troubleshooting

- **Group Chats Receive `@mentions` Only**: In WeCom group chats, only messages explicitly `@mentioning` the bot are delivered to SkyMythos; unmentioned group chatter is not captured as context.
- **Sender identity**. This independent bot uses the channel sender ID and cannot delegate calls through personal OBO credentials. Use Feishu or Lark for tools that require personal authorization.
- **DM Workspace Selection & Voice Transcripts**:
  - When workspace selection is needed in DMs, up to 6 options render as native template card buttons; longer lists or names gracefully fall back to text commands.
  - WeCom voice messages that include provider speech-to-text transcripts are processed as text prompts.
- **Troubleshooting**:
  - **Frequent disconnects**: Confirm no other environment or stale worker instance is connecting with the same `Bot ID` and `Secret`.
  - **Stuck in "Waiting for first connection check"**: Verify outbound network egress to `wss://openws.work.weixin.qq.com` and ensure the role bot toggle is enabled.
