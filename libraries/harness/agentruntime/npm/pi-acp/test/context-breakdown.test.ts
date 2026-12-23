import assert from "node:assert/strict";
import test from "node:test";
import {
  estimateContext,
  scaleContextEstimate,
} from "../src/context-breakdown.js";

test("system prompt is split into base, project rules and skills", () => {
  const rules =
    '\n\n<project_context>\n\n<project_instructions path="AGENTS.md">\n' +
    "r".repeat(400) +
    "\n</project_instructions>\n\n</project_context>\n";
  const skills =
    "\n\nThe following skills provide specialized instructions for specific tasks.\n<available_skills>\n" +
    "s".repeat(800) +
    "\n</available_skills>";
  const base = "b".repeat(1200);
  const estimate = estimateContext({
    systemPrompt: base + rules + skills + "\nCurrent working directory: /w",
    tools: [
      { name: "read", description: "d".repeat(100), parameters: {} },
      { name: "obs_recall", description: "m".repeat(200), parameters: {} },
    ],
    mcpToolNames: new Set(["obs_recall"]),
    messages: [
      { role: "user", content: "u".repeat(40) },
      {
        role: "assistant",
        content: [
          { type: "text", text: "a".repeat(20) },
          { type: "toolCall", name: "read", arguments: { path: "x" } },
        ],
      },
      { role: "toolResult", content: [{ type: "text", text: "t".repeat(80) }] },
      { role: "compactionSummary", summary: "c".repeat(12) },
      { role: "custom", content: "e".repeat(8) },
    ],
  });
  assert.equal(estimate.rules, Math.ceil(rules.length / 4));
  assert.equal(estimate.skills, Math.ceil(skills.length / 4));
  assert.equal(
    estimate.system_prompt,
    Math.ceil((base + "\nCurrent working directory: /w").length / 4),
  );
  assert.ok(estimate.tools! > 0 && estimate.mcp_tools! > estimate.tools!);
  assert.equal(estimate.user_messages, 10);
  assert.equal(estimate.tool_results, 20);
  assert.equal(estimate.summaries, 3);
  assert.equal(estimate.extension_messages, 2);
  assert.ok(estimate.assistant_messages! > 5);
});

test("prompt without markers stays in system prompt", () => {
  const estimate = estimateContext({
    systemPrompt: "x".repeat(8),
    tools: [],
    mcpToolNames: new Set(),
    messages: [{ role: "unknown", content: "ignored" }],
  });
  assert.deepEqual(estimate, { system_prompt: 2 });
});

test("invoked and read skill bodies count as Skills without double counting messages or tool results", () => {
  const block = '<skill name="context-probe" location="/w/SKILL.md">\nSkill body\n</skill>';
  const estimate = estimateContext({ systemPrompt: "base", tools: [], mcpToolNames: new Set(), messages: [
    { role: "user", content: [{ type: "text", text: block + "rest" }] },
    { role: "assistant", content: [{ type: "toolCall", id: "read-skill", name: "read", arguments: { path: "/w/SKILL.md" } }] },
    { role: "toolResult", toolCallId: "read-skill", content: "read skill body" },
    { role: "toolResult", toolCallId: "other", content: "tool result" },
  ] });
  assert.equal(estimate.skills, Math.ceil((block.length + "read skill body".length) / 4));
  assert.equal(estimate.user_messages, 1);
  assert.equal(estimate.tool_results, Math.ceil("tool result".length / 4));
});

test("scaled segments sum exactly to the reported usage", () => {
  const segments = scaleContextEstimate(
    { system_prompt: 3, tools: 3, user_messages: 3 },
    100,
  )!;
  assert.equal(
    segments.reduce((sum, segment) => sum + segment.tokens, 0),
    100,
  );
  assert.deepEqual(
    segments.map((segment) => segment.category),
    ["system_prompt", "tools", "user_messages"],
  );
  assert.equal(scaleContextEstimate({}, 100), undefined);
  assert.equal(scaleContextEstimate({ tools: 5 }, 0), undefined);
  assert.deepEqual(scaleContextEstimate({ tools: 5, rules: 0 }, 7), [
    { category: "tools", tokens: 7 },
  ]);
});
