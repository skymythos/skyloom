import { describe, expect, it } from "vitest";
import {
  FUSION_UI_CATALOG_VERSION,
  FUSION_UI_SCHEMA_VERSION,
  UI_ARTIFACT_LIMITS,
  createArtifactView,
  reduceArtifactRevision,
  validateArtifactCandidate,
} from "./index";
import type { ArtifactRevisionState, UiArtifactBinding } from "./index";
import { artifactDigest } from "./validate";

const binding: UiArtifactBinding = {
  artifactId: "artifact-1",
  source: { scopeKey: "workspace:ws:chat", workspaceId: "ws", conversationId: "c1", messageId: "m1", turnId: "t1", toolCallId: "call-1" },
  contentRevision: 3,
};

function summaryNode(key = "summary", text = "三段执行摘要") {
  return { component: "Summary", key, props: { title: "执行摘要", text } };
}

function envelope(overrides: Record<string, unknown> = {}) {
  return {
    schemaVersion: FUSION_UI_SCHEMA_VERSION,
    catalogVersion: FUSION_UI_CATALOG_VERSION,
    summary: "执行摘要",
    spec: { root: [summaryNode()] },
    ...overrides,
  };
}

describe("版本化 Envelope", () => {
  it("完整合法快照通过，source/artifactId/revision 采用宿主绑定值", () => {
    const result = validateArtifactCandidate(envelope(), binding, "envelope");
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.view.artifactId).toBe("artifact-1");
    expect(result.view.contentRevision).toBe(3);
    expect(result.view.source).toEqual(binding.source);
    expect(result.view.catalogVersion).toBe(FUSION_UI_CATALOG_VERSION);
    expect(result.view.spec.root).toEqual([{ component: "Summary", key: "summary", props: { title: "执行摘要", text: "三段执行摘要" } }]);
  });

  it("模型自报的 source/revision/artifactId 不生效，只记录协议诊断", () => {
    const result = validateArtifactCandidate(
      envelope({
        artifactId: "evil-artifact",
        contentRevision: 99,
        source: { scopeKey: "other-scope", workspaceId: "other-workspace", messageId: "other-message" },
      }),
      binding,
      "envelope",
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.view.artifactId).toBe("artifact-1");
    expect(result.view.contentRevision).toBe(3);
    expect(result.view.source.workspaceId).toBe("ws");
    expect(result.diagnostics.map((diagnostic) => diagnostic.code)).toContain("invalid_candidate");
  });

  it("schema 版本或目录版本不匹配时降级并保留摘要", () => {
    const schema = validateArtifactCandidate(envelope({ schemaVersion: "fusion.ui/2" }), binding, "envelope");
    expect(schema.ok).toBe(false);
    if (schema.ok) return;
    expect(schema.code).toBe("unsupported_schema");

    const catalog = validateArtifactCandidate(envelope({ catalogVersion: "fusion.console/0" }), binding, "envelope");
    expect(catalog.ok).toBe(false);
    if (catalog.ok) return;
    expect(catalog.code).toBe("unsupported_catalog");
    expect(catalog.summary).toBe("执行摘要");
  });

  it("宿主绑定身份缺失时拒绝挂载，诊断保留 scope/message/turn/tool 关联", () => {
    const emptyId = validateArtifactCandidate(envelope(), { ...binding, artifactId: "" }, "envelope");
    expect(emptyId.ok).toBe(false);
    if (emptyId.ok) return;
    expect(emptyId.code).toBe("invalid_candidate");

    const missingMessage = validateArtifactCandidate(envelope(), { ...binding, source: { ...binding.source, messageId: "" } }, "envelope");
    expect(missingMessage.ok).toBe(false);
    if (missingMessage.ok) return;
    const diagnostic = missingMessage.diagnostics[0]!;
    expect(diagnostic.code).toBe("invalid_candidate");
    expect(diagnostic.scopeKey).toBe("workspace:ws:chat");
    expect(diagnostic.messageId).toBe("");
    expect(diagnostic.turnId).toBe("t1");
    expect(diagnostic.toolCallId).toBe("call-1");
    expect(diagnostic.catalogVersion).toBe(FUSION_UI_CATALOG_VERSION);
  });

  it("Envelope 通道必须由宿主绑定 contentRevision", () => {
    const result = validateArtifactCandidate(envelope(), { ...binding, contentRevision: undefined }, "envelope");
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.code).toBe("unbound_content_revision");
  });

  it("半截 JSON 不挂载组件树", () => {
    const truncated = '{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":[{"component":"Summary","key":"s","props":{"title":"t","text":"x';
    const result = validateArtifactCandidate(truncated, binding, "envelope");
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.code).toBe("invalid_json");
    expect(result.summary).toBeUndefined();
  });

  it("原生 Part 通道接受只有 spec 的投影，不伪造 revision", () => {
    const result = validateArtifactCandidate({ spec: { root: [summaryNode()] } }, { ...binding, contentRevision: undefined }, "native");
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.view.contentRevision).toBeUndefined();
    expect(result.view.artifactId).toBe("artifact-1");
  });
});

describe("工程限制", () => {
  it("载荷超过 128KiB 直接拒绝", () => {
    const huge = { ...envelope(), spec: { root: [summaryNode("a"), summaryNode("b", "x"), summaryNode("c", "y")] } };
    // 用三个 60KiB 文本制造超限载荷，同时每个文本仍低于单文本上限。
    huge.spec.root[0]!.props.text = "a".repeat(60 * 1024);
    huge.spec.root[1]!.props.text = "b".repeat(60 * 1024);
    huge.spec.root[2]!.props.text = "c".repeat(60 * 1024);
    const result = validateArtifactCandidate(huge, binding, "envelope");
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.code).toBe("payload_too_large");
  });

  it("单个文本超过 32KiB 拒绝，不悄悄截断", () => {
    const oversized = { ...envelope(), spec: { root: [{ component: "Summary", key: "s", props: { title: "t", text: "x".repeat(UI_ARTIFACT_LIMITS.maxTextBytes + 1) } }] } };
    const result = validateArtifactCandidate(oversized, binding, "envelope");
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.code).toBe("text_too_large");
  });

  it("节点数超过 256 拒绝", () => {
    const root = Array.from({ length: 256 }, (_, index) => summaryNode(`n${index}`));
    const result = validateArtifactCandidate(envelope({ spec: { root } }), binding, "envelope");
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.code).toBe("too_many_nodes");
  });

  it("树深超过 12 拒绝", () => {
    let node: Record<string, unknown> = { component: "Stack", key: "leaf", props: {} };
    for (let depth = 0; depth < 14; depth += 1) node = { component: "Stack", key: `s${depth}`, props: {}, children: [node] };
    const result = validateArtifactCandidate(envelope({ spec: { root: [node] } }), binding, "envelope");
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.code).toBe("too_deep");
  });
});

describe("节点身份与安全校验", () => {
  it("缺少 key、重复兄弟 key、位置索引 key 都拒绝", () => {
    const missing = validateArtifactCandidate(envelope({ spec: { root: [{ component: "Summary", props: { title: "t", text: "x" } }] } }), binding, "envelope");
    expect(missing.ok).toBe(false);
    if (!missing.ok) expect(missing.code).toBe("missing_key");

    const duplicate = validateArtifactCandidate(envelope({ spec: { root: [summaryNode("same"), summaryNode("same")] } }), binding, "envelope");
    expect(duplicate.ok).toBe(false);
    if (!duplicate.ok) expect(duplicate.code).toBe("duplicate_key");

    const indexKey = validateArtifactCandidate(envelope({ spec: { root: [{ component: "Summary", key: "0", props: { title: "t", text: "x" } }] } }), binding, "envelope");
    expect(indexKey.ok).toBe(false);
    if (!indexKey.ok) expect(indexKey.code).toBe("invalid_key");

    const hashedKey = validateArtifactCandidate(envelope({ spec: { root: [{ component: "Summary", key: "a1b2c3d4e5f60718", props: { title: "t", text: "x" } }] } }), binding, "envelope");
    expect(hashedKey.ok).toBe(false);
    if (!hashedKey.ok) expect(hashedKey.code).toBe("invalid_key");
  });

  it("未知组件、未知 props、非法枚举都拒绝，且不透传任意 props", () => {
    const unknown = validateArtifactCandidate(envelope({ spec: { root: [{ component: "Table", key: "t", props: {} }] } }), binding, "envelope");
    expect(unknown.ok).toBe(false);
    if (!unknown.ok) expect(unknown.code).toBe("unknown_component");

    const eventProp = validateArtifactCandidate(envelope({ spec: { root: [{ component: "Status", key: "s", props: { label: "x", onClick: "alert(1)" } }] } }), binding, "envelope");
    expect(eventProp.ok).toBe(false);
    if (!eventProp.ok) expect(eventProp.code).toBe("invalid_props");

    const htmlProp = validateArtifactCandidate(envelope({ spec: { root: [{ component: "Summary", key: "s", props: { title: "t", text: "x", dangerouslySetInnerHTML: { __html: "<b>x</b>" } } }] } }), binding, "envelope");
    expect(htmlProp.ok).toBe(false);
    if (!htmlProp.ok) expect(htmlProp.code).toBe("invalid_props");

    const badTone = validateArtifactCandidate(envelope({ spec: { root: [{ component: "Status", key: "s", props: { label: "x", tone: "rainbow" } }] } }), binding, "envelope");
    expect(badTone.ok).toBe(false);
    if (!badTone.ok) expect(badTone.code).toBe("invalid_props");
  });

  it("资源引用只接受稳定 ID，拒绝任意 URL", () => {
    const url = validateArtifactCandidate(
      envelope({ spec: { root: [{ component: "ResourceList", key: "r", props: { items: [{ id: "https://evil.example/a", type: "task", label: "x" }] } }] } }),
      binding,
      "envelope",
    );
    expect(url.ok).toBe(false);
    if (!url.ok) expect(url.code).toBe("invalid_props");

    const javascript = validateArtifactCandidate(
      envelope({ spec: { root: [{ component: "Evidence", key: "e", props: { items: [{ id: "javascript:alert(1)", label: "x" }] } }] } }),
      binding,
      "envelope",
    );
    expect(javascript.ok).toBe(false);
    if (!javascript.ok) expect(javascript.code).toBe("invalid_props");
  });

  it("createArtifactView 输出可直接渲染的宿主绑定视图", () => {
    const created = createArtifactView(envelope(), binding);
    expect(created.ok).toBe(true);
    if (!created.ok) return;
    expect(created.artifact.source.messageId).toBe("m1");
    expect(created.artifact.source.toolCallId).toBe("call-1");
    expect(created.artifact.contentRevision).toBe(3);
    expect(created.artifact.spec.root).toHaveLength(1);
  });
});

describe("revision 归约", () => {
  const baseView = (revision: number, text: string) => {
    const result = validateArtifactCandidate(envelope({ spec: { root: [summaryNode("s", text)] } }), { ...binding, contentRevision: revision }, "envelope");
    if (!result.ok) throw new Error("fixture must be valid");
    return result.view;
  };

  const stateOf = (view: ReturnType<typeof baseView>): ArtifactRevisionState => ({ view, revision: view.contentRevision ?? 0, digest: artifactDigest(view) });

  it("更高 revision 挂载新快照", () => {
    const previous = stateOf(baseView(1, "旧内容"));
    const next = baseView(2, "新内容");
    const decision = reduceArtifactRevision(previous, { view: next, revision: 2, digest: artifactDigest(next) }, binding);
    expect(decision.action).toBe("mount");
    expect(decision.view.summary).toBeDefined();
  });

  it("相同 revision 且内容一致时复用，不重挂载", () => {
    const previous = stateOf(baseView(2, "同一内容"));
    const next = baseView(2, "同一内容");
    const decision = reduceArtifactRevision(previous, { view: next, revision: 2, digest: artifactDigest(next) }, binding);
    expect(decision.action).toBe("reuse");
  });

  it("相同 revision 但内容不同时保留最后合法版本并记录协议错误", () => {
    const previous = stateOf(baseView(2, "最后合法"));
    const next = baseView(2, "冲突内容");
    const decision = reduceArtifactRevision(previous, { view: next, revision: 2, digest: artifactDigest(next) }, binding);
    expect(decision.action).toBe("conflict");
    if (decision.action !== "conflict") return;
    expect(decision.view).toBe(previous.view);
    expect(decision.diagnostic.code).toBe("revision_conflict");
  });

  it("更低 revision 被忽略", () => {
    const previous = stateOf(baseView(3, "较新"));
    const next = baseView(1, "旧版本");
    const decision = reduceArtifactRevision(previous, { view: next, revision: 1, digest: artifactDigest(next) }, binding);
    expect(decision.action).toBe("ignore");
    expect(decision.view).toBe(previous.view);
  });
});
