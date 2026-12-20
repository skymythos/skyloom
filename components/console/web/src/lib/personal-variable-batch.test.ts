import { describe, expect, it } from "vitest";
import { newEnvironmentVariable } from "./environment-variable-draft";
import { validateBatch } from "./personal-variable-batch";

function row(key: string, value: string) {
  return { ...newEnvironmentVariable(key), binding: { kind: "literal" as const, value } };
}

describe("validateBatch", () => {
  it("忽略空白行，规范化名称而保留值的空白", () => {
    const input = row(" token ", " a  b ");
    const result = validateBatch([row(" ", " "), input], []);
    expect(result.errors).toEqual({});
    expect(result.drafts).toEqual([{ ...input, key: "TOKEN" }]);
  });
  it("逐行检查不合法、已有、重复和半填输入", () => {
    const rows = [row("BAD-KEY", "x"), row("OLD", "x"), row("dup", "x"), row("DUP", "y"), row("", "x"), row("NAME", " ")];
    const { errors } = validateBatch(rows, ["old"]);
    expect(rows.map((item) => errors[item.rowId])).toEqual([
      { key: "keyInvalid" }, { key: "existing" }, { key: "duplicate" }, { key: "duplicate" }, { key: "keyRequired" }, { value: "valueRequired" },
    ]);
  });
});
