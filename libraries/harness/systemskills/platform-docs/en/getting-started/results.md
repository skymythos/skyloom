# Viewing Results

> Inspect Artifacts, workspace files, Git diffs, Unit Gate logs, and source-version citations in the result views to complete reliable human acceptance.

When a conversation Turn, Engineering Task, or Automation Run finishes, never rely solely on a final "Done" message—inspect the **Artifacts, workspace files, code diffs, and source citations** directly.

## Four Result & Evidence Views

| View Category | Applicable Surfaces | What You Can Inspect |
| --- | --- | --- |
| **Deliverables (Artifacts)** | SkyBot / Tasks / Automations | Contractual Markdown reports, `result.md`, `artifacts.json` manifests, and downloadable output files |
| **Workspace & Project Files** | SkyBot Projects / Dev Machines | Files created or edited inside shared project directories or `/workspace` |
| **Code Changes (Diff) & Gate Logs** | Engineering Tasks | Git diffs against the target `Repository` and `Base branch`, real `Unit Gate` test/lint output logs, and MR/PR links |
| **Knowledge Citations & Traces** | All Surfaces / Observability | Matched passages linked to their exact published revision, plus OpenTelemetry Trace/Span tool records |

> **Screenshot**: Verify target branches, Unit Gate pass status, and review links from the Tasks list
> - 1. **Tasks & Task Flow Nav**: Toggle between active Engineering Tasks and reusable Flow Templates.
> - 2. **Create Engineering Task**: Launch a new Task bound to a repository, Base branch, and Flow.
> - 3. **Status, Base Branch & Actions**: Inspect stage progress, Unit Gate execution rates, branch pairs, and view/rebuild actions.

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

#### Scheduled Automations

1. Open the specific `Automation Run` to verify actual runtime inputs and step outputs.
2. Check whether result notifications and token usage match expectations.
3. Keep human confirmation intact before external communications or production changes.

> **Separate Execution Completion from Business Acceptance**
> A `Completed` status or passing automated gate confirms the system executed as configured and captured evidence. Accountable human reviewers always decide whether deliverables meet business criteria, merge code, or publish externally.

Ready to run your first end-to-end task? Continue to [Start Your First Task](/docs/getting-started).
