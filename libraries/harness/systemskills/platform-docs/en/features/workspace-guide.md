# Console Layout

> Understand the four-zone SkyMythos Web Console layout, primary navigation modules, resizable context sidebars, and user preferences.

> Official URL: https://skymythos.ai/docs/workspace-guide/

The SkyMythos Web Console brings daily collaboration, software delivery, reusable capabilities, and platform governance into one layout that shows entries according to each user's effective platform and workspace permissions. Enterprise also supports custom roles.

## Four-Zone Console Layout

1. **Primary Navigation Rail**: Switch Workspaces and modules in the collapsible far-left rail.
2. **Context Sidebar**: To its right, browse the active module's groups, conversations, or Project tree; the sidebar is resizable.
3. **Main Canvas**: Work with conversations, tasks, editors, and deliverables.
4. **Context & Assistant Panels**: Open project files, memory, run details, or the Platform Assistant as needed.

> **Screenshot**: Annotated four-zone layout of the SkyMythos Web Console
> - 1. **Workspace and main navigation**: Switch Workspace and primary modules.
> - 2. **Conversations and Projects**: Browse SkyBot conversations, Projects and Tasks.
> - 3. **Goal composer and context**: Enter a goal and select model, context and runtime.
> - 4. **Collaboration, workspace and memory**: Open Collaboration, Workspace, AGENTS.md, Project memory and Live activity.

## Primary Navigation Module Reference

The collapsed primary navigation shows icons; use the upper-left button to expand the entry names. Choose a module, then use the adjacent sidebar to find projects, sessions, or tools. Open your avatar menu at the lower left for account settings. Available entries depend on your permissions and deployment; SkyBot → Tasks is a secondary entry.

| Navigation | Console path | What you can do |
| --- | --- | --- |
| [Inbox](en/getting-started/task-management.md) | `inbox` | Review approvals and follow pending tasks. |
| [SkyBot](en/features/projects.md) | `chat` | Start a conversation and use the sidebar for Schedules, Tasks, Other conversations, Projects, and Archived. |
| [SkyBot → Tasks](en/features/engineering-suite/tasks.md) | `tasks` | Track engineering tasks and choose a flow template. |
| [Employees](en/features/employees.md) | `my-ai?section=employees` | Set responsibilities, skills, and tools. |
| [Managed Agents](en/features/autopilot-suite/autopilot.md) | `agents/managed` | Manage versions, sessions, and channels. |
| [Automations](en/features/autopilot-suite/automations.md) | `agents/flows` | Build flows, run trials, and review traces. |
| [Knowledge](en/features/knowledge-suite/knowledge.md) | `knowledge` | Find, organize, and publish team knowledge. |
| [Capabilities](en/features/marketplace-connectors.md) | `marketplace?type=mcp` | Browse skills and MCP tools. |
| [Cloud PC](en/features/dev-environments.md) | `development-environments` | Manage cloud computers and local connections. |
| [Environments](en/features/autopilot-suite/autopilot.md) | `agents/environments` | Configure shared runtimes for agents. |
| [Connectors](en/features/connectors.md) | `connectors` | Authorize services and check connections. |
| [Observe](en/features/observability.md) | `observability` | Inspect runs, usage, and costs. |
| [Team](en/features/administration.md) | `settings?section=team-overview` | Manage members and team access. Enterprise can configure workspace roles under [Roles & permissions](en/features/roles-permissions.md). |
| [Platform](en/features/administration.md) | `settings?section=platform-home` | As a platform admin, configure enterprise identity and global settings. |

## Workspace Switching & User Preferences

- **Switch Workspaces**: Use the workspace switcher to move across authorized Workspaces (your default workspace renders as `Default`)—Projects, Tasks, Knowledge Bases, and connectors automatically scope to the selected Workspace while Cloud Computer remains globally unique per user.
- **Theme, Language & Conversation Detail Preferences**: Toggle Light, Dark, or System appearance, switch English/Chinese labels, and set conversation verbosity (`chatDetailMode`, defaulting to `verbose`) plus personal extension sync under `/account/preferences`.
- **Account, 1:1 IM Sign-In Linking & Credentials**: Open `/account/profile#login-methods` to link your 1:1 Enterprise IM identity (Feishu, Lark, Slack, WeCom, DingTalk), manage passwords, or jump straight to personal model and Git tokens.
- **Interactive User Guide**: Launch the built-in interactive User Guide from the console for step-by-step onboarding across workspace modules.
