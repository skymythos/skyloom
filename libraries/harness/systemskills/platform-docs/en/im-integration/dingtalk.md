# DingTalk Integration Guide

> Enable DingTalk as the organization IM channel and bind internal Stream-mode robot credentials to Autopilot Managed Agents.

> Official URL: https://skymythos.ai/docs/im-integration/dingtalk/

SkyMythos integrates with **DingTalk** via **Managed Agent Internal Enterprise App Stream Mode**, where the `autopilotim` runtime subscribes to `/v1.0/im/bot/messages/get` over a persistent outbound connection without exposing public HTTP webhook endpoints.

## Positioning & Capability Boundaries

> **DingTalk Supports IM Collaboration Only (No Enterprise SSO)**
> DingTalk currently enables **independent bots for Autopilot Managed Agents** and does not provide DingTalk SSO login, directory sync, or document imports. Switching your organization channel to DingTalk disables the previous provider's SSO and role bot connections. Local password sign-in remains available. Check each Managed Agent channel separately.

- **Stream Long Connection**: The Control Plane connects outbound via DingTalk Stream and verifies trusted `Robot Code` callbacks—no public inbound HTTP callback URL is required.
- **Three-Field Credentials**: Requires `AppKey`, `AppSecret`, and `Robot Code` so SkyMythos can verify robot ownership accurately.

## Step 1: Enable DingTalk as the Organization IM Channel

### Save & Activate DingTalk

Sign in as `Organization Admin`, open **Platform → Enterprise identity → DingTalk** (`settings/enterprise-im/dingtalk`), click **Save**, and then click **Set as organization IM channel**.

> **Screenshot**: Enable DingTalk under Platform → Enterprise identity → DingTalk before binding robot credentials on Managed Agents
> - 1. **DingTalk Organization Channel**: Selects DingTalk as the active organization IM collaboration channel.
> - 2. **IM-Only Scope Notice**: Explains that DingTalk does not provide SSO; robot credentials live on each Managed Agent.
> - 3. **Active IM Channel Status**: Once active, Managed Agents can bind Stream-mode DingTalk robots.

## Step 2: Create an Internal App & Stream Robot in DingTalk

1. Sign in to the [DingTalk Open Platform](https://open.dingtalk.com), create an **Internal Enterprise App**, and copy `AppKey` (Client ID) and `AppSecret` (Client Secret) from **Credentials & Basic Info**.
2. Add the **Robot** capability under **Add Features**, enable it, and note the generated `Robot Code`.
3. **Required Setting**: Under the robot's **Message Receiving Mode**, select **Stream Mode** (do not leave HTTP mode selected), save, and publish an app release covering target departments and users.

## Bind the DingTalk Robot to a Managed Agent

Save the agent draft to generate an Agent ID first. Binding, unbinding, and channel toggles take effect immediately. The IM version mode is saved in the draft and shared by all IM channels of the same agent. Once saved, it can route later messages to an existing published version without another release. Running sessions and sessions awaiting approval are not interrupted. If the target version changes, the next message after a session becomes idle switches to it. Changes to the agent definition still require publication. For app conflicts or personal tool authorization, see [channel troubleshooting](en/im-integration/index.md).

### Open Channel Configuration & Enter Credentials

Open **Managed Agents** (`agents/managed`) → select a saved Managed Agent → open **Overview → Channels → DingTalk → Configure**. Enter the bot name, `AppKey`, `AppSecret`, and `RobotCode`.

### Validate & Connect via `autopilotim` Stream Worker

Click **Verify & bind channel** and enable the channel. Secrets are encrypted at rest (the UI displays only the masked `AppKey`), and the lease-supervised `autopilotim` worker starts the Stream subscription and verifies incoming `robotCode` callbacks.

> **Screenshot**: Configure a DingTalk Stream bot from the agent overview
> - 1. **DingTalk channel configuration**: Open Configure for DingTalk under the agent overview’s Channels.
> - 2. **DingTalk app credentials**: Enter App Key, App Secret and Robot Code; check the bot name and version mode.
> - 3. **Verify and bind**: Submit credentials for verification; binding and channel toggles take effect immediately.

## Usage Rules & Troubleshooting

- **Group Chats Receive `@mentions` Only**: In DingTalk groups, members must explicitly `@mention` the robot; unmentioned messages are neither delivered nor recorded as known context.
- **Sender identity**. This independent bot uses the channel sender ID and cannot delegate calls through personal OBO credentials. Use Feishu or Lark for tools that require personal authorization.
- **Workspace Selection Command**: When prompted to select a target Workspace or project in DingTalk, reply in the same chat with the command provided by the bot:

```text
/fusion-setup <token> <value>
```

- **Markdown Delivery, Voice & Staff ID**: Supports DM speech-to-text transcripts and delivers structured responses in Markdown (oversized fixed reports are rejected per policy with a link to inspect full artifacts in the console). Proactive DM delivery requires a valid DingTalk `staffId`.
- **Troubleshooting**:
  - **Bot does not reply**: Confirm **Stream Mode** is selected in DingTalk's robot settings, the latest app version is published, and `Robot Code` matches the bound app.
  - **Worker lease paused after abnormal shutdown**: Verify the previous worker instance has completely exited before starting a replacement connection.
