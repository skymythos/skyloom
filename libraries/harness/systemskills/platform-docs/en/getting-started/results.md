# Viewing Results

> Inspect Artifacts, workspace files, Git diffs, Unit Gate logs, and source-version citations in the result views to complete reliable human acceptance.

> Official URL: https://skymythos.ai/docs/results/

When a conversation Turn, Engineering Task, or Automation Run finishes, never rely solely on a final "Done" message—inspect the **Artifacts, workspace files, code diffs, and source citations** directly.

## Four Result & Evidence Views

| View Category | Applicable Surfaces | What You Can Inspect |
| --- | --- | --- |
| **Deliverables (Artifacts)** | SkyBot / Tasks / Autopilot | Contractual Markdown reports, `result.md`, `artifacts.json` manifests, and downloadable output files |
| **Workspace & Project Files** | SkyBot Projects / Cloud Computer & Local | Files created or edited inside shared project directories, `/workspace`, or consented local folders |
| **Code Changes (Diff) & Gate Logs** | Engineering Tasks | Git diffs against the target `Repository` and `Base branch`, real `Unit Gate` test/lint output logs, and MR/PR links |
| **Knowledge Citations & Traces** | All Surfaces / Observability | Matched passages linked to their exact published revision, plus the associated trace ID |

> **Screenshot**: Verify target branches, Unit Gate pass status, and review links from the Tasks list
> - 1. **Tasks in SkyBot**: Open the task list from the SkyBot sidebar.
> - 2. **Create engineering task**: Open the task creation form.
> - 3. **Status, base branch and actions**: Inspect progress, branches and view, rebuild or delete actions.

## Acceptance Checklist by Deliverable Type

#### Documents & Reports

1. Confirm every output file opens cleanly in the requested format.
2. Verify all required questions and constraints were addressed.
3. **Open every cited source**: confirm quoted policies or figures match the surrounding context in that exact published document revision.

#### Code Changes & Engineering

1. Confirm changes target the exact `Repository` and `Base branch`.
2. Review the Git diff file by file for scope adherence and secret hygiene.
3. Verify `Unit Gate` logs show unit tests, typechecks, and builds **actually ran and passed** (treat unexecuted checks as unverified).
4. Complete human code review in your Git host before merging.

#### Autopilot (Sessions & Flows)

1. For an `Automation Run`, verify inputs, step outputs and notification targets. For a `Managed Agent Session`, check conversation events and usage.
2. <Enterprise /> To identify slow calls, open the trace waterfall in [session details](en/features/autopilot-suite/managed-sessions.md).
3. Keep human confirmation intact for pending MCP `Ask` tool approvals or external sends before resuming downstream actions.

> **Separate Execution Completion from Business Acceptance**
> A `Completed` status or passing automated gate confirms the system executed as configured and captured evidence. Accountable human reviewers always decide whether deliverables meet business criteria, merge code, or publish externally.

Ready to run your first end-to-end task? Continue to [Start Your First Task](en/getting-started/getting-started.md).
