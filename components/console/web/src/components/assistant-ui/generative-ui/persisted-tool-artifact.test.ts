import { expect, it } from "vitest";
import { persistedToolArtifact } from "./persisted-tool-artifact";
import { validateArtifactCandidate } from "./validate";
const envelope = { schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "summary", props: { title: "摘要", text: "持久结果" } }] } };
const binding = { artifactId: "call", source: { scopeKey: "workspace:run:attempt", workspaceId: "workspace", messageId: "call" } };
it("从 ACP 原始output提取完整显式协议，宿主无revision仍可校验", () => {
 const candidate = persistedToolArtifact(JSON.stringify({ content: [], output: envelope }), false);
 expect(candidate).toEqual(envelope);
 expect(validateArtifactCandidate(candidate, binding, "persisted").ok).toBe(true);
});
it("截断、Markdown、普通JSON均不猜测为生成UI", () => {
 expect(persistedToolArtifact(JSON.stringify(envelope), true)).toBeUndefined();
 expect(persistedToolArtifact('```json\n'+JSON.stringify(envelope)+'\n```', false)).toBeUndefined();
 expect(persistedToolArtifact('{"spec":{}}', false)).toBeUndefined();
});
it("持久协议仍拒绝未知目录与非法树", () => {
 expect(validateArtifactCandidate({ ...envelope, catalogVersion: "old" }, binding, "persisted")).toMatchObject({ ok: false, code: "unsupported_catalog" });
 expect(validateArtifactCandidate({ ...envelope, spec: { root: [{ component: "Button", key: "button" }] } }, binding, "persisted")).toMatchObject({ ok: false, code: "unknown_component" });
});
