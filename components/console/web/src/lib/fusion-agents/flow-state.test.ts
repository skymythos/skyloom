import { describe, expect, it } from "vitest";
import { translate, type Translator } from "../i18n";
import { allowedCommands, canRun, listLabel, nextState, statusLabel, type FlowFacts } from "./flow-state";

const zh: Translator = (key, values) => translate("zh-CN", key, values);
const en: Translator = (key, values) => translate("en", key, values);
const facts = (patch: Partial<FlowFacts>): FlowFacts => ({ state: "active", changed: false, publishedRevision: 3, ...patch });

describe("flow state machine", () => {
  it("allows only the commands of each state", () => {
    expect(allowedCommands(facts({ state: "draft", publishedRevision: null }))).toEqual([]);
    expect(allowedCommands(facts({}))).toEqual(["pause"]);
    expect(allowedCommands(facts({ changed: true }))).toEqual(["pause"]);
    expect(allowedCommands(facts({ state: "paused" }))).toEqual(["resume"]);
    expect(allowedCommands(facts({ state: "paused", changed: true }))).toEqual(["resume"]);
  });
  it("moves between states", () => {
    expect(nextState("draft", "publish")).toBe("active");
    expect(nextState("active", "pause")).toBe("paused");
    expect(nextState("paused", "resume")).toBe("active");
    expect(nextState("paused", "publish")).toBe("paused");
    expect(nextState("draft", "pause")).toBe("draft");
  });
  it("runs only published flows", () => {
    expect(canRun(facts({ state: "draft" }))).toBe(false);
    expect(canRun(facts({ state: "paused" }))).toBe(true);
  });
  it("labels each state", () => {
    expect(statusLabel(facts({ state: "draft" }), zh)).toBe("待完善");
    expect(statusLabel(facts({}), zh)).toBe("运行已启用");
    expect(statusLabel(facts({ changed: true }), zh)).toBe("运行已启用");
    expect(statusLabel(facts({ state: "paused" }), zh)).toBe("已暂停");
    expect(statusLabel(facts({ state: "paused", changed: true }), zh)).toBe("已暂停");
    expect(statusLabel(facts({ changed: true }), en)).toBe("Run enabled");
    expect([facts({}), facts({ changed: true }), facts({ state: "paused" }), facts({ state: "draft" })].map((f) => listLabel(f))).toEqual([null, null, "agents.term.paused", "template.lifecycle.incomplete"]);
  });
});
