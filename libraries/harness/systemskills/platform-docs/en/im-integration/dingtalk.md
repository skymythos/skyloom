# DingTalk Integration Guide

> Enable DingTalk as the organization IM channel and bind internal Stream-mode robot credentials to managed AI employees.

SkyMythos integrates with **DingTalk** via **Internal Enterprise App Stream Mode**, subscribing to `/v1.0/im/bot/messages/get` over a persistent outbound connection without exposing public HTTP webhook endpoints.

## Positioning & Capability Boundaries

> **DingTalk Supports IM Collaboration Only (No Enterprise SSO)**
> DingTalk currently enables **independent Role Bots for managed AI employees** and does not provide DingTalk SSO login, directory sync, or document imports. Switching your organization channel to DingTalk disables SSO and legacy Role Bots on the prior provider while leaving local password sign-in unaffected.

- **Stream Long Connection**: The Control Plane connects outbound via DingTalk Stream and verifies trusted `Robot Code` callbacks—no public inbound HTTP callback URL is required.
- **Three-Field Credentials**: Requires `AppKey`, `AppSecret`, and `Robot Code` so SkyMythos can verify robot ownership accurately.

## Step 1: Enable DingTalk as the Organization IM Channel

### Save & Activate DingTalk

Sign in as `Organization Admin`, open **Settings → Enterprise IM → DingTalk** (`settings/enterprise-im/dingtalk`), click **Save**, and then click **Set as organization IM channel**.

> **Screenshot**: Enable DingTalk under Settings → Enterprise IM → DingTalk before binding individual role robot credentials
> - 1. **DingTalk Organization Channel**: Selects DingTalk as the active organization IM collaboration channel.
> - 2. **IM-Only Scope Notice**: Explains that DingTalk does not provide SSO; robot credentials live on each managed AI employee.
> - 3. **Active IM Channel Status**: Once active, managed AI employees can bind Stream-mode DingTalk robots.

## Step 2: Create an Internal App & Stream Robot in DingTalk

1. Sign in to the [DingTalk Open Platform](https://open.dingtalk.com), create an **Internal Enterprise App**, and copy `AppKey` (Client ID) and `AppSecret` (Client Secret) from **Credentials & Basic Info**.
2. Add the **Robot** capability under **Add Features**, enable it, and note the generated `Robot Code`.
3. **Required Setting**: Under the robot's **Message Receiving Mode**, select **Stream Mode** (do not leave HTTP mode selected), save, and publish an app release covering target departments and users.

## Step 3: Bind the DingTalk Robot to an AI Employee

### Open Channels Configuration & Enter Credentials

Open **Autopilot → Managed Agents** → select or create the target Managed Agent → go to **Overview → Channels** (or **Hosting & Channels** when creating). Select the DingTalk channel and enter `AppKey`, `AppSecret`, and `Robot Code`.

### Complete Format Check & Worker Verification

Clicking **Verify credentials** performs format validation and displays **Pending connection verification** (`verificationPending`)—because an App Token alone cannot prove arbitrary `Robot Code` ownership. Click **Confirm binding** and enable the bot so the Control Plane worker starts the Stream subscription and verifies incoming `robotCode` callbacks.

> **Screenshot**: Bind a Stream-mode DingTalk robot to a managed AI employee using AppKey, AppSecret, and Robot Code
> - 1. **Stream Mode & Group @ Notice**: Reminds admins to enable Stream mode in DingTalk and notes group chats receive @mentions only.
> - 2. **AppKey, AppSecret & Robot Code**: Provide all three fields from your DingTalk internal app and robot configuration.
> - 3. **Validate & Connect via Worker**: Validates format first, then subscribes via the Stream worker upon binding and activation.

## Usage Rules & Troubleshooting

- **Group Chats Receive `@mentions` Only**: In DingTalk groups, members must explicitly `@mention` the robot; unmentioned messages are neither delivered nor recorded as known context.
- **Personal Identity Binding**: First-time speakers without an `IdentityLink` receive a `/role-im/identity` link to sign in and post back a confirmation command so subsequent runs execute with their own workspace permissions.
- **Workspace Selection Command**: When prompted to select a target Workspace or project in DingTalk, reply in the same chat with the command provided by the bot:

```text
/fusion-setup <token> <value>
```

- **Markdown Delivery, Voice & Staff ID**: Supports DM speech-to-text transcripts and delivers structured responses in Markdown (oversized fixed reports are rejected per policy with a link to inspect full artifacts in the console). Proactive DM delivery requires a valid DingTalk `staffId`.
- **Troubleshooting**:
  - **Bot does not reply**: Confirm **Stream Mode** is selected in DingTalk's robot settings, the latest app version is published, and `Robot Code` matches the bound app.
  - **Worker lease paused after abnormal shutdown**: Verify the previous worker instance has completely exited before starting a replacement connection.
