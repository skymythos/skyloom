# Case 4: Scheduled Weekly Briefing Drafts

> Build a recurring briefing workflow in Automations, validate single steps with the Inline Trial Workbench and upstream mocks, then enable timezone-safe Cron triggers and inspect Runs and Usage.

> Official URL: https://skymythos.ai/docs/practice-daily-briefing/

For recurring Monday morning tasks—such as summarizing weekly team updates or compiling triage digests—turning the routine into an **Automation** replaces manual copy-pasting with auditable, repeatable Runs.

## Goal & Prerequisites

- **Expected Deliverable**: An automated weekly briefing generated every Monday at 09:00, stored in its own `Automation Run` record (and optionally routed to an approved notification target).
- **Prerequisites**:
  1. An active runtime environment and, if reusing a role, an existing Managed Agent.
  2. A sanitized sample payload ready for initial Test Run validation.

## Step-by-Step Walkthrough

### 1. Create a Single-Agent Flow in Automations

Open **Automations** (`agents/flows`) and click **New flow**. Name it "Weekly Operations Briefing". Use an existing Managed Agent, or choose **Write instructions directly** and create and bind an executor. Choose an environment, write the Prompt, and declare inputs.

### 2. Validate Single Steps via the Inline Trial Workbench

Below the Prompt, review or edit test inputs and click **Test run**. Inspect the result, steps, and rendered instructions; optionally ask AI to rewrite the instructions and test again. Select **Save draft** to retain edits, then **Save and apply** when ready. Test runs suppress final notifications but can still invoke bound tools, so use test resources.

### 3. Enable Timezone-Checked Cron Triggers & Inspect Runs

Configure a Cron schedule and select **Save and apply**, explicitly verifying frequency, run time, and **timezone** (e.g., Monday 09:00 `Asia/Shanghai`). After the first scheduled or manual run completes, inspect its exact inputs and outputs under **`Automations → Traces`** (`agents/runs`) and track weekly spend in **`Managed Agents → Usage`** (`cowork/dashboard`).

> **Screenshot**: Manage weekly digest schedules, Test Runs, and trace links inside Automations
> - 1. **Automation and traces**: Open Automations or traces from the contextual navigation.
> - 2. **New Automation Flow**: Create a flow in the editor.
> - 3. **Scheduled and event workflows**: Review status, trigger, recent runs and cost.

## Acceptance Checklist

- **Separate Definition from Run**: Keep workflow schedule edits distinct from individual Run retries or cancellations.
- **Review Before External Sharing**: Have an accountable owner review generated digests before distributing broadly.
