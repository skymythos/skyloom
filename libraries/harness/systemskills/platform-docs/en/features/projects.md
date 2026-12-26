# SkyBot Chats & Projects

> Distinguish Quick Chats from persistent Projects in SkyBot, and organize shared directories, repositories, coordination threads, and project memory.

> Official URL: https://skymythos.ai/docs/projects/

SkyBot is the starting point for most daily work. It supports both lightweight **Quick Chats** for instant exploration and persistent **Projects** for multi-day goals—keeping context, files, digital employees, and deliverables together.

## Choosing Between Quick Chats, Projects, and Engineering Tasks

| Dimension | Quick Chats | Projects | Engineering Tasks |
| --- | --- | --- | --- |
| Best For | One-off questions, quick document reviews, code explanations | Ongoing goals requiring shared working directories and project memory | Formal requirements demanding frozen flows, Unit Gates, and code diffs |
| Files & Workspace | Scoped to the single conversation context | Multiple threads share a fixed project working directory | Isolated per-task Sandbox cloning a target repository and branch |
| Determinism | Free-form interactive Turns | Main thread coordinates goals and delegates to worker threads | Executes versioned Flow/WorkNode DAGs with deterministic checks |
| Object Boundary | Does not appear in the engineering Task list | Project threads do not automatically turn into Tasks | Produces an immutable TaskSpec and typed Artifacts |

## Create and Configure a Project

### Open SkyBot and Create a Project

Navigate to **SkyBot** in the primary rail and click “+” beside `Projects` in the context sidebar.

### Set a Clear Long-Lived Name

Name the project after the enduring goal (for example, "Customer Onboarding Revamp") rather than a temporary status, and add a concise project description.

### Attach Authorized Repositories (Optional)

If the project involves reading or analyzing source code, select authorized Git connections and repositories in project settings. Non-code business projects do not need a dummy repository.

### Confirm Creation and Start the Main Thread

Verify the new project appears in the sidebar, then enter the main thread to submit your first goal. Opening an empty project page does not start any background work.

## Collaborating Effectively in Project Context

### 1. State Goals and Human Decision Gates

The main thread holds the overarching goal, accepts follow-up clarifications, and synthesizes outcomes, while focused implementation or analysis can run in worker threads. On your first turn, ask the main thread to outline a checkable plan and state explicit approval boundaries (such as confirming before external notifications or config writes).

### 2. Steer Active Work & Read Receipts

In environments supporting mid-run steering, you can add clarifications while work progresses. Distinguish these delivery states carefully:

- **Received / Queued**: Confirms your message entered the active coordination turn—not that background steps are already complete.
- **Unknown Delivery State**: Keep your original message and refresh status first rather than firing duplicate conflicting instructions across multiple windows.
- **Stopping Main vs. Worker Threads**: Stopping the active main coordination turn does not automatically cancel already-dispatched worker threads or roll back external actions. Manage active background jobs directly in their respective thread controls.

### 3. Shared Directories, Project Memory & Durable Checkpoints

Threads inside the same Project read and write to a shared working directory and leverage sourced **Project Memory** (capturing confirmed facts, decisions, and leads). At the same time, each thread keeps its own isolated conversation history so unrelated discussions stay clean.

SkyBot threads now benefit from **Full-Chain Durable Execution**:
- **Thread Checkpoints**: Long-running worker threads record checkpoints across major steps so reconnects or container restarts pick up cleanly.
- **Durable OAuth & Approval Pause/Resume**: When an action requires user OAuth consent or `smart_approval` / MCP permission review, the thread pauses cleanly without dropping state and **automatically resumes** once approved.

## SkyBot Schedules, Quick Archiving & Personal Extensions

- **SkyBot Schedules (`skybot/schedules`)**: Create recurring scheduled prompts for daily check-ins, triage digests, or personal briefings directly inside SkyBot without building a full multi-step Automation Flow.
- **Conversation Archiving**: Archive finished exploratory threads from **Other conversations** in the sidebar while retaining searchable read-only transcripts.
- **User-Scoped Extensions & Declarative CLI Sync**: Install user-scoped Capabilities extensions directly into your SkyBot workspace, and sync your personal CLI packages declaratively across sessions via `/account/preferences`.

## Reviewing Results, Archiving, and FAQ

After reading the main thread summary, open the linked worker threads, tool logs, and generated files to verify everything against your original criteria.

> **Archiving vs. Deleting Projects**
> Use **Archive** in project settings when an initiative wraps up to hide it from active lists while keeping traceable history and source files intact. Archiving is not a shortcut to abort running threads—verify no background work remains active first.

- **Project Entry or Cloud Environment Unavailable**: Verify your workspace permissions and Cloud Computer readiness; never work around access blocks using someone else's credentials.
- **Background Work Continues After Stopping Main Thread**: Inspect and stop individual worker threads directly instead of repeatedly clicking stop on the main thread.
- **Deliverables Exist Without a Task Entry**: Project threads and formal engineering Tasks are separate domain objects by design. To run frozen Flows with Unit Gates, create a task in [Engineering Tasks](en/features/engineering-suite/tasks.md).

Verified materials from a project can be published into [Enterprise Knowledge](en/features/knowledge-suite/knowledge.md), and proven workflows can be packaged into [AI Employees](en/features/employees.md).
