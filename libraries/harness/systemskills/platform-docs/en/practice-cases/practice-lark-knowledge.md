# Case 7: Syncing Feishu / Lark Docs into Knowledge

> Connect enterprise Lark/Feishu Docx links to Knowledge Bases, publish indexed revisions, and power source-traceable answers across Projects and Tasks.

> Official URL: https://skymythos.ai/docs/practice-lark-knowledge/

<Enterprise /> This walkthrough [imports a document](en/features/knowledge-suite/knowledge-sync.md) from a Feishu or Lark link. In Community, create and publish the document manually, then start at step 3 to test search and citations.

## Goal & Prerequisites

- **Expected Deliverable**: Key Lark/Feishu documents imported, published, indexed, and verified for source-traceable answers inside SkyBot Projects.
- **Prerequisites**:
  1. An Org Admin configured the integration per the [Feishu Integration Guide](en/im-integration/feishu.md) or [Lark International Integration Guide](en/im-integration/lark.md) with `docs:document.content:read` and `offline_access`.
  2. You hold `Workspace Admin` (or authorized maintainer) rights for the target Knowledge Base and have the exact Docx URLs to import.

## Step-by-Step Walkthrough

### 1. Import Explicit Docx URLs

In the target Knowledge Base's [sync view](en/features/knowledge-suite/knowledge-sync.md), paste the explicit Lark/Feishu Docx URL to pull its content into a controlled Markdown document (SkyMythos imports only the specified URL and never crawls your entire drive).

### 2. Verify Sync Job & Publish Release

Confirm job completion under `Knowledge Sync`, inspect the imported content, and click **Publish New Version** to trigger vector indexing until the status reads `Searchable`.

### 3. Validate Retrieval & Source Provenance

Run a **Retrieval Test** query targeting a concrete rule in that document, and verify clicking the hit opens the exact published revision with intact context.

### 4. Use Across Projects & Engineering Tasks

Attach the Knowledge Base in SkyBot Projects or Engineering Tasks—every teammate can now ground analysis in the verified document without copying text into prompts manually.

## Maintenance Checklist

- **Resync When Upstream Changes**: When the original Lark/Feishu doc receives major updates, trigger a clean resync and publish a new release instead of maintaining divergent local copies.
- **Access Control Awareness**: Once imported, access follows the target SkyMythos Workspace's membership roles rather than mirroring upstream Lark document ACLs automatically.
