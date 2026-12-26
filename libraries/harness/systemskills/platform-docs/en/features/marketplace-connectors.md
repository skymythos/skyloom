# Capabilities

> Browse, share, and publish MCP, Skill, Flow, and WorkNode assets across workspace and public scopes with CapabilityLock digest pinning.

> Official URL: https://skymythos.ai/docs/marketplace-connectors/

Once teams refine effective instructions, tool integrations, or engineering pipelines, the **Capabilities** packages them into governed, reusable assets for workspace or organization-wide discovery.

## Four Capabilities Asset Types

Open **Capabilities** (`marketplace`) from the primary rail to filter assets across four categories:

| Asset Type | Query Filter | Contents & Role | Typical Reuse |
| --- | --- | --- | --- |
| `MCP` | `?type=mcp` | Model Context Protocol tool definitions, parameter schemas, and logical `Connector Slots` | Enable employees and tasks to query internal ticket systems or read-only APIs |
| `Skill` | `?type=skill` | Curated domain instructions, checklists, and helper scripts | Inject code review standards, expense audit rules, or framework conventions |
| `Flow` | `?type=flow` | Multi-stage engineering DAG templates with typed input/output bindings | Standardize "Understand → Implement → Unit Gate → Deliver" pipelines |
| `WorkNode` | `?type=worknode` | Independently versioned single-stage Agent execution definitions | Reuse a "Security Audit Node" or "Test Coverage Node" across multiple Flows |

Internal method Skills created through Employee training or experience are excluded from the workspace and public Capabilities catalogs.

> **Screenshot**: Browse and govern workspace-shared and public MCP, Skill, Flow, and WorkNode assets
> - 1. **Asset types**: Switch between MCP, Skill, Task Flow and Task Node.
> - 2. **Search, filters and view**: Search by keyword, filter by scope, category or author, and switch card or list view.
> - 3. **Create Skill**: Open the Skill creation flow.
> - 4. **Asset cards**: Review name, visibility, author and update time, then install or open details.

## Import, save, and publish Skills

In Capabilities, select **Skill**, choose **Import / Sync**, and confirm the visibility scope:

1. **ZIP import**: Select one or more ZIP files. Each package needs a `SKILL.md` at its root or inside one top-level directory. Start the import and review each result. One failed package does not stop the others.
2. **Check publication and installation**: The system attempts to publish valid Skills and install them to SkyBot. If formal publication fails or the version in `SKILL.md` already exists, choose **Edit** beside the package, fix any validation errors or choose a new SemVer version, then publish a formal release. If the Skill was imported but not installed, install it from its detail page.
3. **Git synchronization**: Choose a configured Git service, enter the repository, branch or ref, discovery directory, and sync interval, then select an available credential source and synchronize. Maintain subsequent changes in the source repository, which is synchronized on the configured schedule.

When editing a Skill, **Save** makes the current content available for subsequent use, but a saved snapshot is not necessarily a formal release. For a stable version reference, choose **Publish formal version** in the editor. The detail page may show **Draft snapshot · Unpublished** or **Unpublished changes**. New SkyBot main Agent turns use the configuration read at startup. Saving does not change a task already running.

> **Screenshot**: Enter an unused version number, publish, then confirm the release on the detail page.

## Visibility, Collaboration & CapabilityLock

1. **Workspace vs. Public Visibility**: Assets support **Workspace-shared** and **Organization-public** visibility. Workspace members collaborate on drafts with creator/editor audit logs, while public Capabilities releases use immutable SemVer tags.
2. **User-Scoped Extension Installs & Declarative CLI Sync**: Members can install approved Skills or tools from Capabilities into their own SkyBot profile without duplicating definitions, and synchronize personal CLI toolchains declaratively via `/account/preferences`.
3. **Builtin `skymythos` Platform CLI & Bundled Git CLIs**: Instead of routing routine platform operations through heavy MCP wrappers, sandboxes now ship the builtin `skymythos` CLI (backed by `skymythos-platform-cli` and `skymythos-kg-query` system skills) for `skymythos knowledge bases|docs`, `skymythos tasks list`, and `skymythos projects lookup|repos`, alongside bundled **`gh` and `glab` CLIs** with authorized Git credential injection.
4. **Save-to-Use & Tiered Deletion**: Saved updates apply immediately for authorized maintainers, while deletion is governed by creator, Workspace Admin, and Platform Admin rules to protect active Flows.
5. **Launch-Time Digest Pinning (`CapabilityLock`)**: When an engineering Task starts, the Control Plane pins exact Skill and MCP revisions and digests into `CapabilityLock` so running sandboxes stay deterministic even if upstream drafts change.

> **Definitions Never Bundle Personal Secrets**
> Attaching an MCP or Skill asset that declares a `Connector Slot` never copies the original author's personal credentials. Each user authorizes their own tokens under [Connectors](en/features/connectors.md).
