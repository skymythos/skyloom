# Case 6: Delivering Features Against a Git Repo

> Bind a Git repository and base branch in Engineering Tasks, run staged Flows with deterministic Unit Gates in an isolated Sandbox, and hand over diffs for review.

> Official URL: https://skymythos.ai/docs/practice-git-delivery/

This case walks software engineers through using **Tasks + Flows + Isolated Sandboxes** to deliver a bounded validation enhancement—from written requirements to reviewed Git diffs and passing unit test logs.

## Goal & Prerequisites

- **Expected Deliverable**: A Git diff implementing parameter validation, new unit tests, verified `Unit Gate` execution logs, and a delivery summary.
- **Prerequisites**:
  1. Authorize your personal Git credential in [Connectors](en/features/connectors.md) with read access to the target repository.
  2. Confirm a compatible model gateway is active and choose a published team Flow (or dynamic Preflight orchestration).

## Step-by-Step Walkthrough

### 1. Bind Repository & Base Branch in Tasks

  Open **Tasks** (`tasks`), click **New Task**, select the target `Repository` and a `dev` base branch (avoid protected production release branches), and pick your engineering Flow.

> **Screenshot**: Verify target branches and Unit Gate pass status in Engineering Tasks
> - 1. **Tasks in SkyBot**: Open the task list from the SkyBot sidebar.
> - 2. **Create engineering task**: Open the task creation form.
> - 3. **Status, base branch and actions**: Inspect progress, branches and view, rebuild or delete actions.

### 2. Write Actionable Requirements with Clear Boundaries

```text
Goal: Add empty and whitespace-only name validation to the configuration save endpoint, returning HTTP 400 with a clear error message.
Constraints: Preserve existing auth checks and success payload schemas; do not modify unrelated modules.
Deliverables: Git diff, Unit Gate execution logs covering new and existing unit tests, and a delivery summary.
Acceptance: Empty/whitespace names are rejected; valid saves and the full unit test suite pass.
Follow-up: Prepare diff and summary for human code review; do not auto-merge or deploy.
```

### 3. Monitor Isolated Stages & Resume Cleanly if Needed

The Control Plane freezes `TaskSpec` and launches an isolated Sandbox. Track "Understand → Implement → Unit Gate" progress on the detail page. If a gate fails, inspect the exact error logs and invoke `Targeted Resume` on that WorkNode with targeted guidance.

### 4. Review Diffs, Verify Gates & Merge Manually

Confirm tests genuinely executed and changes stayed in scope, then follow the generated MR/PR link to complete human code review and merging in your Git host.

## Acceptance Checklist

- **Verify Real Test Execution**: Confirm the `Unit Gate` log shows tests actually ran and exited 0—never accept skipped checks.
- **Human Merge Control**: SkyMythos prepares verified changes; repository maintainers always control merges and CI/CD releases.
