import { describe, expect, it } from "vitest";
import { parseCreationDefinition, creationInstruction, updateCreationMetadata, readCreationMetadata } from "./marketplace-creation-source";
import { normalizeCreationCandidateSource } from "./marketplace-candidate-normalize";
import { translate, type Translator } from "./i18n";
const t: Translator = (key, values) => translate("zh-CN", key, values);
const skill = '---\nname: code-review\ndescription: 检查变更\n---\n\n# 检查\n按证据输出问题。';
describe("Marketplace assistant definition", () => {
  it("解析完整 Skill，保留正文与中文，不增加显示名称字段", () => {
    expect(parseCreationDefinition("skill", skill)).toEqual({ name: "code-review", displayName: "code-review", description: "检查变更", content: skill });
  });
  it.each(["解释这份定义", '---\nname: Invalid\ndescription: 用途\n---\n正文', '---\nname: valid\ndescription: 用途\n---\n  '])("拒绝非法 Skill，不将普通回复当定义：%s", source => {
    expect(() => parseCreationDefinition("skill", source)).toThrow();
  });
  it("只接受对应的模板类型，并移除过时版本，不丢失节点与输入", () => {
    const source = JSON.stringify({ apiVersion: "fusion.io/v1alpha1", kind: "Flow", metadata: { name: "review-flow", version: "1.0.0" }, spec: { title: "审查", worknodes: [{ id: "review", template: { name: "review", version: "1.0.0", workspaceId: "ws" }, inputs: { task: "input.task" } }] } });
    const parsed = parseCreationDefinition("flow", source);
    expect(parsed.content).toEqual({ apiVersion: "fusion.io/v1alpha1", kind: "Flow", metadata: { name: "review-flow" }, spec: { title: "审查", worknodes: [{ id: "review", template: { name: "review", version: "1.0.0", workspaceId: "ws" }, inputs: { task: "input.task" } }] } });
    expect(() => parseCreationDefinition("worknode", source)).toThrow();
  });
  it("WorkNode 必须包含执行指令，YAML 别名和超大定义失败关闭", () => {
    expect(() => parseCreationDefinition("worknode", 'apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata: {name: node}\nspec: {}')).toThrow();
    expect(() => parseCreationDefinition("flow", 'a: &a [test]\nb: *a')).toThrow();
    expect(() => parseCreationDefinition("skill", "x".repeat(2*1024*1024+1))).toThrow("marketCreate.skillTooLarge");
  });
  it("WorkNode 拒绝非法 outputs、空标题、空门禁或混用员工与模型", () => {
    const base = { apiVersion: "fusion.io/v1alpha1", kind: "WorkNode", metadata: { name: "node" }, spec: { title: "Node", unitGate: "manual", prompt: "Run check" } };
    expect(parseCreationDefinition("worknode", JSON.stringify(base)).name).toBe("node");
    for (const spec of [
      { ...base.spec, outputs: ["result"] },
      { ...base.spec, title: "   " },
      { ...base.spec, unitGate: "   " },
      { title: "Node", employee: { id: "employee-a" }, model: "task-default", unitGate: "manual" },
    ]) {
      expect(() => parseCreationDefinition("worknode", JSON.stringify({ ...base, spec }))).toThrow("marketCreate.invalidTemplate");
    }
  });
  it("员工引用 WorkNode 保留来源和策略，拒绝空或畸形引用", () => {
    const definition = { apiVersion: "fusion.io/v1alpha1", kind: "WorkNode", metadata: { name: "review" }, spec: { employee: { id: "employee-a" }, prompt: "", unitGate: "test" } };
    expect(parseCreationDefinition("worknode", JSON.stringify(definition)).content).toEqual(definition);
    for (const employee of [null, "employee-a", {}, { id: " " }, { id: 1 }]) {
      expect(() => parseCreationDefinition("worknode", JSON.stringify({ ...definition, spec: { ...definition.spec, employee, prompt: "不能用内嵌指令掩盖无效员工来源" } }))).toThrow("marketCreate.invalidTemplate");
    }
  });
  it.each(["invalid", "[1, 2]", "metadata: todo\nspec: {}", "metadata: {}\nspec: todo"])("编辑中间状态 %s 不抛异常或丢失源码", source => {
    expect(readCreationMetadata("flow", source).editable).toBe(false);
    expect(updateCreationMetadata("flow", source, { name: "fixed", description: "修复" })).toBe(source);
  });
  it("字段编辑保留完整 Skill 正文和模板未知配置", () => {
    expect(updateCreationMetadata("skill", skill, { name: "renamed" })).toContain("按证据输出问题。");
    expect(parseCreationDefinition("skill", updateCreationMetadata("skill", skill, { name: "renamed" })).name).toBe("renamed");
  });
  it("助手上下文包含完整草稿与目标类型，并明确只起草、不执行写工具", () => {
    const prompt = creationInstruction({ kind: "flow", scope: "workspace", workspaceId: "ws", source: "人工修改" }, t);
    expect(prompt).toContain("Task Flow");expect(prompt).toContain("Flow");expect(prompt).toContain('"人工修改"');
    expect(prompt).toContain("task-default");expect(prompt).toContain("unitGate");expect(prompt).toContain("禁止写 outputs");
    expect(prompt).toContain("不调用修改资源");expect(prompt).toContain("fusion-field-draft");expect(prompt).toContain("不要预先创建占位资源");
  });
  it("归一化助手产出的 WorkNode 与 Flow 候选，剥离过期字段并补齐默认契约", () => {
    const rawWorkNode = "apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: UXWalkNode\nspec:\n  title: 体验检查\n  readOnly: true\n  outputs: [result]\n  skills: [code-review]\n  prompt: 核对页面\n";
    const normalizedNode = parseCreationDefinition("worknode", normalizeCreationCandidateSource("worknode", rawWorkNode));
    expect(normalizedNode.name).toBe("uxwalk-node");
    expect((normalizedNode.content as { spec: Record<string, unknown> }).spec).toEqual({
      title: "体验检查",
      unitGate: "manual",
      model: "task-default",
      skills: ["code-review@latest"],
      prompt: "核对页面",
    });
    const rawFlow = "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: release-check\nspec:\n  title: 发布检查\n  inputs:\n    targetUrl:\n      type: string\n      required: true\n      description: 待检页面\n  worknodes:\n    - id: stepOne\n      title: 检查\n      readOnly: true\n      requireApproval: true\n      timeout: 5m\n      completionApproval:\n        artifact: other\n        timeout: 24h\n        onTimeout: reject\n      prompt: 访问 {{{input.targetUrl}}}\n";
    const normalizedFlow = parseCreationDefinition("flow", normalizeCreationCandidateSource("flow", rawFlow));
    expect((normalizedFlow.content as { spec: Record<string, unknown> }).spec).toEqual({
      title: "发布检查",
      inputs: { target_url: { type: "string", required: true } },
      worknodes: [{
        id: "step-one",
        title: "检查",
        kind: "generated",
        model: "task-default",
        attemptBudget: { timeout: "PT5M" },
        completionApproval: { artifact: "result", timeout: "PT24H", onTimeout: "fail-task" },
        outputs: ["result"],
        prompt: "访问 {{{input.target_url}}}",
      }],
    });
  });
});
