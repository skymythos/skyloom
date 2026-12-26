# Task Management

> Monitor active work across Inbox and module lists; interpret execution statuses; handle approvals; and resume interrupted tasks cleanly.

> Official URL: https://skymythos.ai/docs/task-management/

When multiple Project threads, Engineering Tasks, and Automations are running concurrently in a workspace, use **Inbox** and the module lists to follow their progress.

## View & Filter Active Work

- **Inbox (`inbox`)**: Centralizes every pending `ActionProposal` / approval request, mid-run agent question, and runtime upgrade notice so nothing gets buried in background threads.
- **Module Lists**: Browse conversations, Projects, and Tasks in the **SkyBot** sidebar; inspect hosted sessions under **Managed Agents → Sessions** (`agents/sessions`) and automation runs under **Automations → Traces** (`agents/runs`).

> **Screenshot**: Manage cross-surface questions, authorizations, and acceptance items in Inbox
> - 1. **Inbox category filters**: Choose Needs attention, Questions, Authorization, Acceptance or Following.
> - 2. **Search, source and sort**: Search by keyword, filter by source and choose an ordering.
> - 3. **Actionable items**: Review questions, authorization requests and deliverables and open their work context.

## Interpret Five Core Statuses

| Status | Actual Meaning | Recommended Action |
| --- | --- | --- |
| **Queued / Accepted** | Control Plane validated inputs and queued execution; provisioning Sandbox or scheduling | Wait briefly rather than submitting duplicate tasks |
| **Running** | Agent or Sandbox WorkNode is actively executing steps or tools | Inspect live session logs and tool calls in the detail view |
| **Waiting for Input / Approval** | Execution paused at a human gate for clarification or action confirmation | Read the target object and scope in Inbox or the task card before approving |
| **Completed** | Agent Turn or all Flow stages exited cleanly | Open deliverables, citations, or diffs to complete human acceptance (see [Viewing Results](en/getting-started/results.md)) |
| **Failed / Cancelled** | A Unit Gate failed, credentials broke, or a stop signal was issued | Preserve failure logs to diagnose root cause, then resume cleanly |

> **Keep State Boundaries Distinct**
> Sandbox readiness does not mean the task succeeded, and run completion does not equal human business acceptance or a merged branch.

## Continue, Resume & Archive Existing Work

1. **Continue in the Same Context**: For SkyBot chats or Projects, reply inside the existing thread to refine direction instead of opening disconnected duplicates.
2. **Targeted Task Recovery (`Targeted Resume`)**: When an engineering Task fails at a specific WorkNode or Unit Gate, you do not need to rerun earlier passing stages from scratch. Trigger a new Execution Generation from that WorkNode with updated guidance—prior attempt logs stay preserved.
3. **Cancelling a Run vs. Pausing an Automation**: Cancelling an active Automation Run does not undo external tool actions already executed; to stop future scheduled or event triggers, pause the Automation workflow itself.
4. **Archive Completed Projects**: Use **Archive** in project settings after final sign-off to clean up active sidebars while keeping full audit trails intact (ensure active worker threads have stopped first).
