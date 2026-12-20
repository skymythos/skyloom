import assert from "node:assert/strict";
import test from "node:test";
import {
  awaitSettledPrompt,
  configOptions,
  isMutation,
  promptText,
  toolKind,
} from "../src/contracts.js";

test("native tools distinguish edits from executable mutations", () => {
  for (const name of ["edit", "write"]) {
    assert.equal(isMutation(name, { path: "a.ts" }), true);
    assert.equal(toolKind(name, { path: "a.ts" }), "edit");
  }
  for (const name of ["bash", "custom"]) {
    assert.equal(isMutation(name, { command: "npm test" }), true);
    assert.equal(toolKind(name, { command: "npm test" }), "execute");
  }
  for (const name of ["read", "obs_recall"]) {
    assert.equal(isMutation(name, { path: "a.ts" }), false);
    assert.equal(toolKind(name, { path: "a.ts" }), "read");
  }
  for (const name of ["grep", "find", "ls"]) {
    assert.equal(isMutation(name, { path: "a.ts" }), false);
    assert.equal(toolKind(name, { path: "a.ts" }), "search");
  }
  assert.equal(isMutation("unknown_tool", { path: "a.ts" }), false);
  assert.equal(toolKind("unknown_tool", { path: "a.ts" }), "other");
});

test("ACP prompt waits for Pi settlement and maps cancellation and failure", async () => {
  let release!: () => void;
  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });
  const state = {
    cancelled: false,
    lastStopReason: "stop" as string | undefined,
  };
  let completed = false;
  const result = awaitSettledPrompt(() => pending, state).then((value) => {
    completed = true;
    return value;
  });
  setTimeout(release, 1);
  assert.equal(completed, false);
  release();
  assert.deepEqual(await result, { stopReason: "end_turn" });
  assert.deepEqual(
    await awaitSettledPrompt(async () => {}, { cancelled: true }),
    { stopReason: "cancelled" },
  );
  await assert.rejects(
    awaitSettledPrompt(async () => {}, {
      cancelled: false,
      lastStopReason: "error",
      lastError: "gateway failed",
    }),
    /gateway failed/,
  );
  for (const lastStopReason of [undefined, "toolUse", "deferred"])
    await assert.rejects(
      awaitSettledPrompt(async () => {}, { cancelled: false, lastStopReason }),
    );
  assert.deepEqual(
    await awaitSettledPrompt(async () => {}, {
      cancelled: false,
      lastStopReason: "length",
    }),
    { stopReason: "max_tokens" },
  );
});

test("only implemented modes are exposed and model identifiers are not synthesized", () => {
  const options = configOptions(["model-a"], "model-a", "default");
  assert.deepEqual(
    options.map((option) => option.id),
    ["model", "mode"],
  );
  assert.deepEqual((options[0] as { options: unknown[] }).options, [
    { value: "model-a", name: "model-a" },
  ]);
  assert.deepEqual((options[1] as { options: unknown[] }).options, [
    { value: "plan", name: "Plan" },
    { value: "default", name: "Default" },
  ]);
});

test("prompt accepts ACP baseline content and rejects unsupported media", () => {
  assert.equal(
    promptText([
      { type: "text", text: "one" },
      { type: "text", text: "two" },
    ]),
    "one\ntwo",
  );
  assert.equal(
    promptText([
      { type: "resource_link", name: "spec", uri: "file:///tmp/spec.md" },
    ]),
    "[Resource: spec](file:///tmp/spec.md)",
  );
  assert.throws(
    () => promptText([{ type: "image", mimeType: "image/png", data: "AA==" }]),
    /仅支持 text 和 resource_link/,
  );
});
