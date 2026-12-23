import { describe, expect, it } from "vitest";
import type { FieldSpec } from "./contract";
import { inputRows, jsonInputs, rejectedRunRequest, tableInputs, validInputs } from "./run-inputs";

const fields: FieldSpec[] = ["text", "count"].map((name) => ({ name, type: "string", required: false }));
const values = { text: "问题描述", count: "0" };

describe("run inputs", () => {
  it("round trips all parameters as text between table and JSON", () => {
    const rows = inputRows(fields, values);
    expect(rows).toEqual(values);
    expect(tableInputs(fields, rows).values).toEqual(values);
    expect(validInputs(tableInputs(fields, rows))).toBe(true);
    expect(validInputs(jsonInputs(fields, JSON.stringify(values)))).toBe(true);
  });

  it("distinguishes an unsupplied parameter from an explicitly supplied empty string", () => {
    expect(inputRows(fields)).toEqual({});
    expect(validInputs(tableInputs(fields, {}))).toBe(true);
    expect(jsonInputs(fields, '{"text":""}').values).toEqual({ text: "" });
    expect(validInputs(jsonInputs(fields, '{"text":"","count":""}'))).toBe(true);
    const rows = inputRows(fields, { ...values, obsolete: "drop" });
    expect(rows).toEqual(values);
  });

  it("uses own keys for prototype-like parameter names", () => {
    const prototypeFields: FieldSpec[] = [{ name: "__proto__", type: "string", required: false }];
    const parsed = jsonInputs(prototypeFields, '{"__proto__":"safe"}');
    expect(validInputs(parsed)).toBe(true);
    const rows = inputRows(prototypeFields, parsed.values);
    expect(Object.hasOwn(rows, "__proto__")).toBe(true);
    expect(tableInputs(prototypeFields, rows).values).toEqual(parsed.values);
    expect(Object.hasOwn(tableInputs(prototypeFields, {}).values, "__proto__")).toBe(false);
    expect(Object.getPrototypeOf(parsed.values)).toBe(Object.prototype);
  });

  it.each(["{", '{"text":', '{"text":"x","count":1e999}'])("rejects malformed or non-finite JSON %s", (raw) => {
    expect(jsonInputs(fields, raw).issue?.key).toBe("automation.run.jsonInvalid");
  });

  it.each(["null", "[]", '"hello"', "false", "2"])("requires a top-level object for %s", (raw) => {
    expect(jsonInputs(fields, raw).issue?.key).toBe("automation.run.objectRequired");
  });

  it.each(["0", "false", "null", "[]", "{}"])("rejects a non-text parameter %s without coercion", (raw) => {
    expect(jsonInputs(fields, `{"text":"x","count":${raw}}`).errors.get("count")?.key).toBe("automation.run.type");
  });

  it("uses typed JSON values from table fields without string coercion", () => {
    const typed = [{ name: "enabled", type: "boolean" }, { name: "count", type: "number" }, { name: "report", type: "object" }] as const;
    expect(tableInputs([...typed], { enabled: "false", count: "4", report: '{"ok":true}' }).values).toEqual({ enabled: false, count: 4, report: { ok: true } });
    expect(tableInputs([...typed], { enabled: "invalid" }).errors.get("enabled")).toMatchObject({ key: "automation.run.type" });
  });

  it("allows missing optional parameters and rejects missing required or undeclared names", () => {
    expect(validInputs(jsonInputs(fields, "{}"))).toBe(true);
    expect(validInputs(jsonInputs([{ name: "text", type: "string", required: true }], "{}"))).toBe(false);
    expect(jsonInputs(fields, '{"text":"x","previous_state":{}}').issue).toEqual({ key: "automation.run.unknown", values: { names: "previous_state" } });
  });

  it("limits UTF-8 payload size and accepts a Prompt with no parameters", () => {
    expect(jsonInputs(fields, JSON.stringify({ ...values, text: "中".repeat(23000) })).issue?.key).toBe("automation.run.tooLarge");
    expect(validInputs(jsonInputs([], "{}"))).toBe(true);
    expect(validInputs(tableInputs([], {}))).toBe(true);
  });

  it("distinguishes known refusals from uncertain write outcomes", () => {
    for (const status of [400, 401, 403, 404, 409, 422]) expect(rejectedRunRequest({ status })).toBe(true);
    expect(rejectedRunRequest(new Error("wrapped", { cause: { status: 403 } }))).toBe(true);
    for (const error of [undefined, new TypeError("network"), { status: 500 }, { status: 408 }, { status: 503 }, "failure"]) expect(rejectedRunRequest(error)).toBe(false);
  });
});
