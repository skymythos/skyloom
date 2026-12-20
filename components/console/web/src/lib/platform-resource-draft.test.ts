import { describe, expect, it } from "vitest";
import { translate, type Translator } from "./i18n";
import { readAssistantMessageContext, visibleAssistantMessage, withAssistantMessageContext } from "./assistant-message-context";
import { platformResourceContext } from "./platform-resource-context";
import { normalizeCreationCandidateSource } from "./marketplace-candidate-normalize";
import { editResourceDraft, receiveResourceCandidate, resourceCandidate, restoreResourceDrafts, resultResourceDraft, reviewResourceCandidate, type PlatformResourceCandidate } from "./platform-resource-draft";

const candidate: PlatformResourceCandidate = { resourceKind: "skill", draftId: "origin", baseRevision: 0, source: "initial", scope: "workspace" };
const initial = () => receiveResourceCandidate([], "origin", 1, candidate);

describe("资源草稿版本", () => {
  it("只接受有界工具 payload，UTF-8 字节而非字符数限制源码", () => {
    expect(resourceCandidate(candidate)).toEqual(candidate);
    for (const patch of [{ resourceKind: "mcp" }, { resourceKind: "other" }, { draftId: "../x" }, { baseRevision: -1 }, { baseRevision: 1.5 }, { scope: "self" }, { parentDraftId: "origin" }, { source: "中".repeat(11000) }]) expect(resourceCandidate({ ...candidate, ...patch })).toBeUndefined();
    const normalizedWorkNode = resourceCandidate({
      ...candidate,
      resourceKind: "worknode",
      source: "apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: demo\nspec:\n  title: Demo\n  readOnly: true\n  prompt: Check\n",
    }, normalizeCreationCandidateSource);
    expect(normalizedWorkNode?.source).toContain("model: task-default");
    expect(normalizedWorkNode?.source).not.toContain("readOnly");
    expect(receiveResourceCandidate([], "other", 1, candidate)).toEqual([]);
    expect(receiveResourceCandidate([], "origin", 1, { ...candidate, baseRevision: 2 })).toEqual([]);
  });
  it("收到同基点的新候选自动推进版本，重复轮询不重复应用", () => {
    const first = initial();
    expect(first[0]).toMatchObject({ revision: 1, originProposalId: "origin", userEdited: false });
    const updated = receiveResourceCandidate(first, "next", 1, { ...candidate, baseRevision: 1, source: "next", scope: "public" });
    expect(updated[0]).toMatchObject({ source: "next", scope: "public", revision: 2 });
    expect(receiveResourceCandidate(updated, "next", 1, { ...candidate, baseRevision: 1 })).toBe(updated);
  });
  it("手工内容和范围保留，待审核建议必须显式替换", () => {
    const edited = editResourceDraft(initial(), "origin", "manual", "public");
    const pending = receiveResourceCandidate(edited, "suggestion", 1, { ...candidate, baseRevision: 2, source: "suggested" });
    expect(pending[0]).toMatchObject({ source: "manual", scope: "public", revision: 2, pending: { reviewRevision: 2 } });
    expect(reviewResourceCandidate(pending, "origin", false)[0]).toMatchObject({ source: "manual", pending: undefined });
    expect(reviewResourceCandidate(pending, "origin", true)[0]).toMatchObject({ source: "suggested", scope: "workspace", revision: 3, userEdited: false });
  });
  it("迟到建议进入审核；审核期间再改后不能用旧建议覆盖", () => {
    const edited = editResourceDraft(initial(), "origin", "manual");
    const pending = receiveResourceCandidate(edited, "late", 1, { ...candidate, baseRevision: 1, source: "late" });
    const further = editResourceDraft(pending, "origin", "new manual");
    expect(reviewResourceCandidate(further, "origin", true)[0]).toMatchObject({ source: "new manual", revision: 3, pending: { reviewRevision: 2 } });
  });
  it("父草稿绑定固定，保存结果后不再接受来源变动或新候选", () => {
    const parent = receiveResourceCandidate([], "parent", 1, { ...candidate, draftId: "parent", resourceKind: "employee" });
    const child = receiveResourceCandidate(parent, "origin", 1, { ...candidate, parentDraftId: "parent" });
    expect(child[1].parentRevision).toBe(1);
    expect(receiveResourceCandidate(child, "move", 1, { ...candidate, baseRevision: 1, parentDraftId: "other" })).toBe(child);
    const saved = resultResourceDraft(child, "origin", { resourceKind: "skill", resourceId: "actual-capability" });
    expect(saved[1].status).toBe("receipt_pending");
    expect(editResourceDraft(saved, "origin", "late")[1].source).toBe("initial");
    expect(receiveResourceCandidate(saved, "late", 1, { ...candidate, baseRevision: 1, source: "late" })).toBe(saved);
    expect(resultResourceDraft(saved, "origin", { resourceKind: "skill", resourceId: "second" })[1].result?.resourceId).toBe("actual-capability");
  });
  it("存储损坏隔离，正文无效仍可恢复修复", () => {
    expect(restoreResourceDrafts(null)).toEqual([]);
    expect(restoreResourceDrafts([{ ...initial()[0], source: "yaml: [" }])[0].source).toBe("yaml: [");
    expect(restoreResourceDrafts([...initial(), ...initial()])).toHaveLength(1);
    expect(restoreResourceDrafts([{ ...initial()[0], status: "complete" }])).toEqual([]);
    expect(restoreResourceDrafts([{ ...initial()[0], pending: { candidate: {}, reviewRevision: 1 } }])).toEqual([]);
  });
  it("本轮上下文是不可变快照且可隐藏，后续手工编辑不改已发送正文", () => {
    const t: Translator = (key, values) => translate("zh-CN", key, values);
    const current = initial();
    const prompt = withAssistantMessageContext("继续完善", platformResourceContext(current[0], t));
    editResourceDraft(current, "origin", "new manual");
    const frozen = readAssistantMessageContext(prompt)?.context;
    expect(JSON.parse(frozen!.page!.view.resourceDraft)).toMatchObject({ source: "initial", revision: 1, draftId: "origin" });
    expect(visibleAssistantMessage(prompt)).toBe("继续完善");
    expect(platformResourceContext({ ...current[0], status: "complete" }, t)).toBeUndefined();
  });
});
