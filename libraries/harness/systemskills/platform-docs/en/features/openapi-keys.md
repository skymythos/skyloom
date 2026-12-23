# OpenAPI Keys

> Manage external workspace API keys centrally under Team Settings with granular resource grants across Autopilot, Automations, Knowledge Sync, and published retrieval.

> Official URL: https://skymythos.ai/docs/openapi-keys/

Workspace administrators issue and audit keys for external services under **Team → OpenAPI Keys**. Each key belongs to one workspace. Once you have a key, see [Harness OpenAPI](en/openapi/index.md) for the specification and request examples.

A key’s scopes limit the APIs and resources available to external calls. They are separate from a console member’s [role permissions](en/features/roles-permissions.md). Configure each separately using least privilege.

> **Screenshot**: Team → OpenAPI Keys (openapi-keys): issue and audit workspace API keys with least-privilege scope and resource grants
> - 1. **Team → OpenAPI Keys**: Open key management from Team navigation.
> - 2. **Create an OpenAPI key**: Choose the required permission scopes and resources.
> - 3. **Key inventory**: Review scopes, status, usage and expiry.

## Three Domains & Granular Resource Grants

The OpenAPI Scope Workbench maps every key grant to explicit endpoints and target resources:

| Domain | Granted Capabilities | Target Resource Scope |
| --- | --- | --- |
| **Autopilot** | Create and drive Managed Agent sessions (native plus OpenAI/Anthropic compat APIs) and inspect session status | Selected `Managed Agent` IDs |
| **Automation** | Trigger published automation flows with idempotency keys and query run details | Selected automation `Flow` IDs |
| **Knowledge** | Search and read published documents | IDs of knowledge bases owned by this workspace |
| **Knowledge** <Enterprise /> | Push documents to a [knowledge sync task](en/openapi/index.md) | ID of an API sync task |

> **Published Workspace Knowledge Only**
> OpenAPI keys with Knowledge retrieval grants can **only list, search, and read published document revisions inside the workspace's own knowledge bases**. Unpublished drafts, personal knowledge bases, and cross-workspace shared bases remain strictly inaccessible.

## Lifecycle Governance & Dual-Auth Gateway

1. **One-Time Secret Reveal**: Newly created (`fok_v1`) and rotated keys display their plaintext secret only once at creation/rotation time; the backend stores only one-way hashes and `displayPrefix`.
2. Each workspace can have **50 unrevoked keys**, including expired keys. When specifying a duration in days, choose 1 to 365 days. Administrators can renew, rotate or permanently revoke keys.
3. **Inactive Owner Protection & Rebind**: Keys remain bound to a delegated Workspace Admin's active membership. If that owner becomes inactive (`owner_inactive`), calls are blocked until another Workspace Admin rebinds ownership.
4. **Full Audit Trail**: Key creation, scope edits, renewals, rotations, owner rebindings, and revocations are recorded chronologically on each key's detail view.
