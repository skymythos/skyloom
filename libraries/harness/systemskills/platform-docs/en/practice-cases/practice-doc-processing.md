# Practice 1: Document Parsing & Feedback Triage

> Combine a SkyBot Project with published Knowledge Bases to parse multi-format customer feedback, attribute root causes, and cite source specs.

When Support, Operations, or Product teams receive dozens of customer feedback items across exported logs, Markdown notes, and PDFs each week, manually cross-referencing product specs takes hours. This case walks through building a source-cited triage report in minutes using **SkyBot Projects + Enterprise Knowledge**.

## Goal & Prerequisites

- **Expected Deliverable**: A categorized triage report ("UX Bug / Feature Gap / Documentation Clarity") linking every finding to its feedback source and published product spec.
- **Prerequisites**:
  1. Publish the latest "Product Boundaries & Onboarding Guide" in [Enterprise Knowledge](/docs/knowledge) and wait for status `Searchable`.
  2. Prepare sanitized weekly feedback exports (text or PDF, stripped of PII and secrets).

> **Screenshot**: Confirm your specification Knowledge Base is published and testable before running triage
> - 1. **Scopes, Sync & Quality Nav**: Filter to Workspace or Public Knowledge Bases authorized for your project.
> - 2. **Retrieval Test & New Base**: Run a quick retrieval test against the published guide prior to agent execution.
> - 3. **Published Knowledge Bases**: Verify visibility scope and recent update date before attaching in SkyBot.

## Step-by-Step Walkthrough

### 1. Create a Persistent Project & Upload Inputs

In **SkyBot**, create a Project named "Customer Feedback Triage" and upload this week's exported feedback files into the shared project directory so future weeks can compare trends in the same workspace.

### 2. Submit a Four-Part Analysis Prompt

Attach the published "Product Boundaries & Onboarding Guide" Knowledge Base in the main thread and run:

```text
Goal: Parse this week's feedback files in the project directory and identify the top 5 priority improvements.
Materials: Cross-check intended behavior against the attached "Product Boundaries & Onboarding Guide" knowledge base.
Deliverables: Output a Markdown table with Category, Affected Module, Feedback Excerpt, Spec Citation, and Suggested Check.
Boundaries: Produce a reviewable report only; do not modify external ticket systems or reply to customers.
```

### 3. Verify & Refine via Follow-Up Turns

Inspect the generated table, then refine specific items in follow-up turns—such as asking SkyBot to draft engineering requirement constraints for items 1 and 3.

## Acceptance Checklist

- **Verify Every Citation**: Click each cited spec passage to confirm it matches the exact published document revision.
- **Keep Prioritization Human-Led**: Final backlog prioritization and external responses remain with accountable product leads.
