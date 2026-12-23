# 10 Practical Tips

> Ten practical habits with good-vs-bad examples to help you turn vague ideas into reliable, verifiable deliverables in SkyMythos.

> Official URL: https://skymythos.ai/docs/efficient-tips/

If you are new to SkyMythos, adopting these ten habits upfront will prevent most prompt drift, permission surprises, and wasted rework.

## 1. Use the Four-Part Formula—Don't Make AI Guess

State **Goal + Authorized Materials + Deliverable Format + Boundaries** clearly to eliminate ambiguity on turn one.

- **Avoid**: "Clean up our recent customer feedback."
- **Prefer**: "Read this week's feedback export in the project folder, cross-check our Onboarding Guide Knowledge Base, and output a Markdown table categorized by Bug / Gap / Docs with exact citations; draft only—do not update external tickets."

## 2. Break Big Goals into Checked Stages

Instead of asking for a massive refactor or 100-page report in a single turn, work in two or three checkpoints:

- **Turn 1**: Ask SkyBot to propose a structured outline or change plan first.
- **Turn 2**: Approve the plan and expand into full content or code changes.

## 3. Steer in the Same Thread Instead of Restarting

Treat the first reply as a working draft. When 80% is solid, **give targeted feedback inside the same thread** ("Keep sections 1 and 3; expand section 2 with figures from the expense policy") rather than opening fresh chats and re-explaining everything.

## 4. Unsure What to Provide? Ask SkyBot for an Input Checklist

When kicking off unfamiliar work, start with: "I want to accomplish X. Given our workspace setup, which files, repositories, or acceptance criteria do you need from me first?"

## 5. Query Published Knowledge Instead of Pasting Whole Manuals

Pasting massive raw documents into chat bloats input tokens, slows responses, and dilutes focus. Publish team standards into [Enterprise Knowledge](en/features/knowledge-suite/knowledge.md) so agents retrieve only relevant passages with exact source links.

## 6. Match the Work Surface to the Determinism Needed

- Quick exploration or Q&A → **SkyBot Quick Chats**
- Multi-day initiatives sharing files and memory → **SkyBot Projects**
- Code changes requiring diffs and deterministic tests → **Engineering Tasks**
- Recurring workflows or 7×24 stateful IM/OpenAPI sessions → **Autopilot (Managed Agents / Automations)**

## 7. Turn Proven Runs into AI Employees or Skills

Whenever a project thread nails a repeatable workflow or review checklist, immediately review the experience and train an employee in [AI Employees](en/features/employees.md) or package it as a shared `Skill`.

## 8. Always Run an Inline Trial Before Enabling Cron Schedules

Before turning on recurring Cron or event triggers under `Automations`, run an inline trial against sanitized or mocked upstream data (keeping in mind trials can still execute real bound tools).

## 9. State Human Decision Gates Explicitly

Alongside platform RBAC and sandbox controls, explicitly stating "Draft only; wait for my confirmation before merging, changing configs, or sending external messages" keeps boundaries crystal clear.

## 10. Inspect Citations & Diffs—Never Trust "Done" Alone

Make two verification habits automatic: for reports, click citations to verify context inside the **exact source document revision**; for engineering tasks, inspect the **Git diff** and live `Unit Gate` command logs directly.
