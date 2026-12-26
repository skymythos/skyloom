# Connectors

> Connect Git providers, enterprise IM, and governed MCP servers through separated admin catalogs and private member OAuth or token authorizations.

> Official URL: https://skymythos.ai/docs/connectors/

**Connectors** link SkyMythos to your existing enterprise toolchain—including Git hosts, Lark/Feishu, Slack, and MCP tool servers. By separating **admin-defined catalogs** from **personal member authorizations**, private tokens never leak when teams share workflows.

## Two-Layer Model: Enterprise Catalog vs. Personal Grants

| Layer | Operated By | What It Defines | Security Boundary |
| --- | --- | --- | --- |
| **Enterprise Catalog** (`settings?section=platform-connectors`) | `Organization Admin` | Approved provider URLs, API endpoints, custom CA bundles, and OAuth app configs | Catalog never holds or exposes any member's private tokens |
| **Personal Connections** (`connectors`) | Individual Members | Browse open enterprise connectors and bind personal OAuth grants or private tokens | Sharing Skills, AI employees, or Projects never transfers the author's personal credentials |

> **Screenshot**: Personal Connectors workbench keeping Enterprise LLM Gateways, Git OAuth, Lark/Feishu, and private keys cleanly isolated
> - 1. **Authorization filters**: Filter connections by availability or configuration status.
> - 2. **Browse Marketplace**: Open Marketplace to install MCP capabilities.
> - 3. **Connections and personal grants**: Review and manage model, code hosting and enterprise content connections.

## Authorizing an External Service

### Inspect Available Connectors & Scopes

Open **Connectors** (`connectors`) from the primary rail to view approved Git providers, enterprise IM integrations, and MCP servers alongside their required permission scopes.

### Complete OAuth or Save a Personal Token

Open the target connector detail page to run the OAuth flow or enter a private token (such as `User Git Credential`) in the credential dialog. Personal Git credentials follow you across authorized workspaces securely.

### Inspect MCP Tools & Parameter Schemas

For MCP connectors, inspect the list of exposed tools, descriptions, and parameter schemas directly on the detail view and verify connectivity with a safe read-only call before attaching to agents.

## Handling Missing or Revoked Connections

- **Missing Connector Prompt**: If an AI employee, Skill, or Flow requires a `Connector Slot` you have not yet authorized, SkyMythos surfaces an explicit connection prompt rather than falling back to another user's credentials.
- **Refresh, Rotation & Revocation**: When a token expires or status fails to load, refresh authoritative status and re-authorize. Revoking a grant blocks all new requests immediately, though prior completed external writes cannot be undone automatically.

To learn how Skills and MCP definitions are packaged and version-pinned, read [Skills & Capability Capabilities](en/features/marketplace-connectors.md).
