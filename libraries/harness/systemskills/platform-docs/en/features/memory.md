# Memory

> Understand SkyMythos's scoped memory architecture—Personal Memory, sourced Project Memory, async distillation pipelines, and strict boundaries from Knowledge.

To preserve helpful preferences and project continuity without turning unverified chat logs into permanent truth, SkyMythos implements **Memory** as a **scoped, asynchronously distilled, and strictly separated** layer distinct from Enterprise Knowledge.

## Three Scoped Memory Layers

| Memory / Context Type | Scope | Contents & Purpose | Strict Isolation Boundary |
| --- | --- | --- | --- |
| **Personal Memory** | Individual `User` | Preferred output styles, coding habits, and personal working preferences | Consumed only in the owner's `PersonalContext`; never leaks across users |
| **Project Memory** | Individual `Project` | Sourced project facts, confirmed decisions, working leads, and effective patterns | Shared strictly among threads in that Project—never replaces workspace Knowledge |
| **Employee Memory** | Individual `AI Employee` | Work records, distilled experience, and recall traces tied to that specialist | Scoped per employee definition; never mixes another employee's history |

## Layered Virtual File Tree & Native Persistence Engine

Rather than stuffing raw conversation archives into future prompts, SkyMythos manages L0 / L1 / L2 layered Markdown memory documents directly inside the PostgreSQL `fusion_agent_memory` schema using a CJK-bigram and identifier `tsvector` GIN index plus a connection-free consolidation pipeline:

### Capture Memory Evidence (L2 Episodes)

Persisted session turns, tasks, and artifacts are sanitized and written directly as scoped L2 episodes with full provenance—never silently polluting core instructions.

### Lock-Free Consolidation & Read-Only Sandboxes (L0 / L1 / Index)

Background consolidation merges validated episodes into canonical L1 topic documents and L0 `MEMORY.md` indexes with `evidenceQuote` grounding. Sandboxes consume bounded read-only `.fusion/memory/` snapshots or invoke `skymythos memory ls|read|search` without direct database credentials.

## Memory vs. Enterprise Knowledge

> **Keep Memory and Knowledge Distinct**
> - **Enterprise Knowledge** stores authoritative specs, policies, and business facts using Draft → Per-Document Release → LightRAG indexing with source revision citations.
> - **Memory** stores working preferences and continuity cues. When a Task starts, personal preferences enter via an immutable `PersonalContext` projection, keeping raw session archives strictly out of authoritative team Knowledge.
