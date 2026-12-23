import { describe, expect, it } from "vitest";
import { parseStoredTaskDraft } from "./create-task-draft-storage";

describe("创建任务草稿合同", () => {
  it.each(["null", "[]", "42", '"old"'])("历史顶层 %s 不进入表单状态", raw => {
    expect(parseStoredTaskDraft(raw)).toEqual({ compatible: false });
  });

  it("保留有效输入，过滤非字符串字段及不合法的嵌套项", () => {
    const draft = parseStoredTaskDraft(JSON.stringify({
      taskName: "保留草稿", requirementText: "保留需求", selectedFlow: 3, repository: {}, branch: [],
      requirementSources: [null, { type: "missing" }, { type: "markdown", document: { kind: "prd", title: 1 } }, { type: "markdown", clientKey: "source-1", document: { kind: "prd", title: "方案", source: "Markdown", version: "1", content: "需求正文" } }],
      documents: [null], workItems: [null, { provider: 1 }], knowledgeBaseIds: [null, "kb-1"],
      flowInputs: { request: "保留输入", invalid: {} },
      connectorSelections: [null, { capabilityId: "cap", slot: "source", connectorId: "connector" }],
      executionTarget: { kind: "local_machine", machineId: {} },
    }));
    expect(draft).toMatchObject({ taskName: "保留草稿", requirementText: "保留需求", requirementSources: [{ clientKey: "source-1" }], documents: [], workItems: [], knowledgeBaseIds: ["kb-1"], flowInputs: { request: "保留输入" }, connectorSelections: [{ connectorId: "connector" }] });
    expect(draft.compatible).toBe(false);
    expect(draft).not.toHaveProperty("repository");
    expect(draft).not.toHaveProperty("selectedFlow");
    expect(draft).not.toHaveProperty("branch");
    expect(draft).not.toHaveProperty("executionTarget");
  });

  it.each([
    { taskName: 3 }, { requirementText: null }, { selectedFlow: [] }, { repository: {} },
    { requirementSources: [null] }, { documents: [null] }, { workItems: [null] },
    { knowledgeBaseIds: ["kb-1", null] }, { connectorSelections: {} },
    { flowInputs: [] }, { flowInputs: { request: {} } }, { requirementSource: "unknown" },
    { executionTarget: { kind: "local_machine", machineId: {} } },
  ])("不兼容字段 %j 要求保留原始记录", value => {
    expect(parseStoredTaskDraft(JSON.stringify(value)).compatible).toBe(false);
  });

  it("完整兼容的草稿允许继续持久化", () => {
    const value = { taskName: "新任务", requirementText: "任务需求", selectedFlow: "intelligent", requirementSources: [], documents: [], workItems: [], knowledgeBaseIds: ["kb-1"], connectorSelections: [{ capabilityId: "cap", slot: "source", connectorId: "connector" }], flowInputs: { request: "目标" }, executionTarget: { kind: "sandbox_pool" } };
    expect(parseStoredTaskDraft(JSON.stringify(value))).toMatchObject({ ...value, compatible: true });
    expect(parseStoredTaskDraft("{}").compatible).toBe(true);
  });

  it("恢复旧版来源及执行目标，不把畸形可选字段传入表单", () => {
    expect(parseStoredTaskDraft(JSON.stringify({ requirementSource: "linear", flowInputs: [], connectorSelections: {}, executionTarget: { kind: "sandbox_pool" } }))).toMatchObject({ requirementSource: "linear", executionTarget: { kind: "sandbox_pool" } });
    expect(parseStoredTaskDraft(JSON.stringify({ executionTarget: { kind: "local_machine", machineId: "machine-1" } })).executionTarget).toEqual({ kind: "local_machine", machineId: "machine-1" });
  });
});
