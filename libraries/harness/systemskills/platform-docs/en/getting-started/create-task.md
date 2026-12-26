# Create a Task

> Express goals clearly using natural language and the four-part prompt pattern, pick the right work surface, and attach authorized context.

> Official URL: https://skymythos.ai/docs/create-task/

Starting work in SkyMythos does not require complex orchestration syntax. State your goal and boundaries clearly, pick the right surface for the job, and attach only the materials needed.

## Describe Your Goal: From One Line to Four Parts

You can start with a concise natural-language request or use the four-part **Goal + Materials + Deliverables + Boundaries** structure for higher reliability:

- "Group this week's customer feedback by module and propose three priority fixes against the Onboarding Guide."
- "Using the Attendance & Transfer section of the Employee Handbook, draft a Role Adjustment Agreement and list documents HR must verify."
- "Inspect the OAuth callback validation logic in the linked repository and summarize potential edge cases."
- "Add empty-name validation and unit tests to the config save endpoint while keeping success payloads unchanged; deliver diffs and test logs only."
- "Every Monday morning, summarize new entries in the target folder into a reviewable product briefing."

For work with strict acceptance criteria, adapt this template:

```text
Goal: State the specific problem to solve or change to implement.
Materials: Name the authorized Knowledge Bases, uploaded files, or target repo and branch.
Deliverables: Specify whether you expect a Markdown report, comparison table, or Git diff + test logs.
Boundaries: List forbidden actions (e.g., draft only, do not touch production, do not auto-merge).
```

## Choose the Right Work Surface

Pick the surface that matches how structured and repeatable the job is:

| Work Pattern | Recommended Surface | Where & What to Prepare |
| --- | --- | --- |
| One-off analysis, Q&A, or quick exploration | **SkyBot conversations** | `SkyBot → New conversation`; state your goal and attach relevant Knowledge Bases |
| Ongoing initiative sharing files and project memory | **SkyBot Projects** | Select “+” beside `SkyBot → Projects`; set a clear project name, directory, and optional repositories (see [Projects](en/features/projects.md)) |
| Staged software delivery against a Git repo | **Engineering Tasks** | `SkyBot → Tasks → Create task`; bind Repository, Base branch, Flow, and required inputs (see [Engineering Tasks](en/features/engineering-suite/tasks.md)) |
| Recurring workflows or always-on IM channel assistants | **Autopilot (Automations & Managed Agents)** | `Automations` or `Managed Agents`; validate with the Inline Trial Workbench or deploy directly to Feishu, Lark, Slack, WeCom, and DingTalk (see [Autopilot](en/features/autopilot-suite/autopilot.md) and [Automations](en/features/autopilot-suite/automations.md)) |

## Attach Context & Materials Safely

Provide context through four governed channels:

1. **Attach Published Knowledge Bases**: Select only the Knowledge Bases needed and authorized for the task (unpublished drafts are excluded from search).
2. **Upload Files or Screenshots**: Attach text files, PDFs, or images directly for inspection.
3. **Bind Repository & Base Branch**: In Projects or Tasks, pick an authorized Git repository and choose a safe base branch rather than a protected release branch.
4. **Select AI Employees & Skills**: Assign a specialized [AI Employee](en/features/employees.md) or Capabilities Skill instead of retyping long instruction blocks every time.

> **Never Paste Plaintext Secrets in Prompts**
> Never enter API keys, Git tokens, or OAuth secrets inside chat messages or task descriptions. Store all credentials securely under [Model Configuration](en/features/models-tools.md) and [Connectors](en/features/connectors.md).

## What Happens After Creation

Once submitted, the Console transitions into the active work view:
- **Left Sidebar**: Your new conversation, project, or task appears in its corresponding list for easy switching.
- **Main Workspace**: Streams live turn progress, tool calls, stage status, or human confirmation requests.
- **Right Panel & Details**: Surfaces bound context files, generated Artifacts, code diffs, and trace telemetry.

> **Screenshot**: Where to select surfaces, bind context, and compose structured prompts
> - 1. **Workspace and main navigation**: Switch Workspace and primary modules.
> - 2. **Conversations and Projects**: Browse SkyBot conversations, Projects and Tasks.
> - 3. **Goal composer and context**: Enter a goal and select model, context and runtime.
> - 4. **Collaboration, workspace and memory**: Open Collaboration, Workspace, AGENTS.md, Project memory and Live activity.
