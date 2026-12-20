import assert from "node:assert/strict";
import test from "node:test";
import { projectThinking } from "../src/thinking.js";
import { configOptions } from "../src/contracts.js";

test("preserves the CLI menu and selected effort without aliases", () => {
  for (const levels of [
    ["default", "off", "low", "medium", "high", "xhigh", "max"],
    ["default", "off", "minimal", "low", "medium", "high", "xhigh", "max"],
    ["off", "provider-specific", "high"],
  ]) {
    for (const current of levels) {
      const result = projectThinking(current, levels);
      assert.deepEqual(result, { current, levels });
      assert.notEqual(result.levels, levels);
      const option = configOptions(["model"], "model", "default", result).find(value => value.category === "thought_level");
      assert.ok(option?.type === "select");
      assert.equal(option.currentValue, current);
      assert.deepEqual(option.options, levels.map(value => ({ value, name: value })));
      assert.equal(option._meta, undefined);
    }
  }
});

test("rejects malformed CLI menus and values absent from the menu", () => {
  for (const levels of [undefined, {}, [""], [1], ["low", "low"], ["a".repeat(129)], Array(33).fill("low")])
    assert.throws(() => projectThinking("low", levels));
  assert.throws(() => projectThinking("medium", ["low", "high"]));
  assert.throws(() => projectThinking("off", []));
});
