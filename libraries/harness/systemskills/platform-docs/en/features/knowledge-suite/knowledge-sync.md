# External Sync & Quality Governance

> Collaborate across workspace knowledge bases, import explicit Lark/Feishu Docx links, monitor sync jobs, and govern quality and retirement.

Enterprise Knowledge supports collaborative team maintenance, controlled external document imports, and ongoing quality analytics so shared team documentation stays accurate and trustworthy.

## Workspace Collaboration & Ownership

Inside a `Workspace Knowledge Base`, members collaborate according to their workspace roles:

- **Drafting & Conflict Safety**: Authorized maintainers edit drafts with full revision tracking. If a concurrent save or publish conflict occurs, reload the latest revision and merge changes carefully instead of overwriting teammates' work.
- **External vs. Native Editing Rights**: Externally synced documents preserve their source provenance and may remain read-only inside SkyMythos so teams update truth in the upstream origin rather than creating diverging local forks.

## Explicit Lark / Feishu Import & Sync Jobs

### Verify App Scopes & Grants

Confirm an Org Admin enabled document grants (`docs:document.content:read` and `offline_access`) per the [Feishu Integration Guide](/docs/im-integration/feishu) or [Lark International Integration Guide](/docs/im-integration/lark).

### Import by Explicit Docx URL

Workspace Admins provide a specific Lark/Feishu Docx URL to pull Markdown into a target Knowledge Base. **SkyMythos never bulk-crawls entire external workspaces or claims to mirror external ACL trees automatically.**

### Monitor Sync Jobs

Open `Knowledge Sync` (`knowledge/sync`) in the context sidebar to track import jobs, destination bases, and failure reasons, retrying individual jobs once URL or token issues are fixed.

## Quality Analytics & Retirement Lifecycle

Use `Knowledge Quality` (`knowledge/quality`) to keep knowledge bases healthy over time:

> **Screenshot**: Navigate directly between Scopes, Knowledge Sync jobs, and Quality Analytics
> - 1. **Scopes, Sync & Quality Nav**: Jump between collection scopes, external sync job status, and quality diagnostics.
> - 2. **Retrieval Test & New Base**: Run retrieval checks after importing updated Markdown or publishing a new revision.
> - 3. **Published Knowledge Bases**: Confirm updated timestamps and visibility scope on destination Knowledge Bases.

- **Spot Stale or Unsourced Entries**: Audit outdated documents, entries missing maintainers, or guidelines superseded by newer decisions; update drafts, publish new revisions, and re-run key retrieval checks.
- **Archive Instead of Destructive Deletion**: When retiring obsolete documents referenced by past tasks, check downstream impact and archive cleanly rather than deleting bases teams still rely on.
- **Keep Transcripts Out of Knowledge**: Never dump raw chat logs directly into authoritative Knowledge Bases—route distilled insights through [Memory](/docs/memory) or [AI Employee](/docs/employees) review flows first.
