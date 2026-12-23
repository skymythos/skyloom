# Team & Platform Admin

> Govern organization and workspace dual-layer roles, team quotas and cost views, sandbox runtime pools, and Feishu, Lark, Slack, WeCom, and DingTalk IM integrations.

> Official URL: https://skymythos.ai/docs/administration/

SkyMythos divides governance into **Workspace Team Settings** and **Organization Platform Settings**, giving business and engineering teams autonomy inside their workspaces while keeping infrastructure, security policies, and external connectors centrally controlled.

## Two layers of roles

Both editions include platform `Admin`, `Operations`, and `Member` roles and workspace `Admin`, `Member`, and `Viewer` roles. Platform governance and workspace collaboration use separate grants. Private content remains subject to resource access rules.

<Enterprise /> Enterprise adds a fine-grained permission matrix, global templates, workspace roles, multiple role assignment, and authorization audit logs. See [Roles and permissions](en/features/roles-permissions.md) for built-in responsibilities, setup, and grant safeguards.

> **Account Disable vs. Permanent Deletion**
> The directory may include service identities; check the identity type and permissions before making changes. **Disabling** preserves memberships and can be reversed; **deleting** revokes all login and membership grants while keeping an immutable tombstone with timestamp and operator. Re-registering with a freed email creates a fresh UUID without transferring historical permissions or private data.

## Team Settings: Workspace Governance

Members with the relevant permissions open **Team** from the primary rail to manage collaboration:

- **Member management**: Invite members or adjust their workspace roles. Enterprise supports custom roles and multiple roles on an invitation. Removing a member only revokes access to the current workspace, leaving their platform account and other workspaces intact.
- <Enterprise /> **Roles & permissions** lets you inspect global templates or create workspace roles. See [configuration and assignment](en/features/roles-permissions.md).
- **Member usage** (`team-members`) shows activity and token usage by member.
- <Enterprise /> **Cost analysis** (`team-cost`) shows authorized members how much each member spent on models with known rates.
- **Unified OpenAPI Keys (`openapi-keys`)**: Manage workspace-scoped keys with the Scope Workbench across Autopilot execution, Automation Flows, Knowledge sync, and published Knowledge retrieval—replacing legacy point tokens. See [Unified OpenAPI Keys](en/features/openapi-keys.md).
- **Model Quotas & Policies**: Control workspace-approved models, quotas (`workspace-settings?section=models`), shared workspace credentials, and security policies (personal default workspaces appear as `Default`).

> **Screenshot**: Workspace Team Settings: govern members, token usage, cost breakdowns (Enterprise), model quotas, and policies
> - 1. **Team navigation**: Open members, usage, quotas and OpenAPI keys. Cost analysis requires Enterprise.
> - 2. **Workspace identity**: Edit the workspace name and description.
> - 3. **Save settings**: Save workspace details.

## Platform Settings: Infrastructure & Enterprise Integrations

Org Admins and Operations engineers manage deployment-wide services under **Platform**:

#### Sandbox Runtimes & Clusters

Under **Runtime Environments**, operators configure:
- **Kubernetes & E2B Sandbox Pools**: Manage built-in Kubernetes `agent-sandbox` clusters or attach external multi-cluster cloud pools via the standard E2B protocol (`e2bpool`).
- **Runtime Images**: Maintain versioned base images and upgrade plans across SkyBot Dev Machines, Tasks, and Automations.
- **Runtime Monitor**: Inspect live sandbox instances and health across the deployment (`runtimes?view=overview`).

#### Models & Memory Engine

Under **Model services**, operators configure:
- **MaaS Gateway**: Manage deployment-wide LLM and 3-tier Embedding gateway endpoints and platform credentials.
- **Assistant Runtime Settings (`platform-chat-agent`)**: Configure the backend runtime, model, and capability scope powering the global Platform Assistant.
- **Memory & Agent CLI**: Administer PostgreSQL-backed Mem0 memory distillation settings and curated Agent CLI catalogs (`Claude Code`, `Codex`, `Qwen Code CLI`, `Pi`, `DeepSeek`).

#### Enterprise IM & Connectors

Under **Organization & integrations** and **Connector management**, Org Admins manage SSO and external doc providers:
- <Enterprise /> **Roles & permissions**: Govern platform roles, global workspace templates, IdP mappings, and authorization audit logs.
- **Feishu, Lark, Slack, WeCom & DingTalk Setup**: Manage all five organization IM channels under `Platform → Enterprise identity`. Feishu, Lark, and Slack support Enterprise SSO with a single callback (`/auth/enterprise/feishu/callback`, `/auth/enterprise/lark/callback`, or `/auth/enterprise/slack/callback`), while channel bots are deployed under **Managed Agents → Overview → Channels → Configure** with multi-replica lease supervision (`autopilotim`), and users link 1:1 IM identities via `/account/profile#login-methods`. See [Enterprise IM Integration Overview](en/im-integration/index.md).
- **Auto-provisioning policy**: When enabled, a new identity gets an account and joins `Public Workspace`. In Enterprise, matching external groups returned at login can add roles through group mappings. When disabled, an explicit `IdentityLink` must already exist. Accounts never auto-merge by email. See [IdP group mappings](en/features/roles-permissions.md).
- **Built-in Feishu / Lark MCP access**: Member OAuth requests user-scoped permissions defined by the enterprise app; SkyMythos records only the actual scopes returned by the provider.
