import { createRoot } from "react-dom/client";
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { AgentACPTimeline } from "../../src/components/agent-acp-timeline";
import { SessionTimeline } from "../../src/components/session-timeline";
import { SidecarChat } from "../../src/components/sidecar-chat";
import { GroupChatPage } from "../../src/pages/groupchat/groupchat-page";
import type { GroupChatApi } from "../../src/store/groupchat-store";
declare const __MODEL_UI__: Record<string, unknown>;
const candidate = __MODEL_UI__;
const artifacts = [{ toolCallId: "real-model-call", candidate }];
const stamp = "2026-10-29T00:00:00Z";
const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
const group = { groupChatId: "group", topicId: "topic", name: "生成UI回放fixture", ownerId: "user", topics: [{ topicId: "topic", committedSeq: 1 }], members: [], audienceRevision: 1, generation: "gen", committedSeq: 1, projectionScope: "member:user", membership: { userId: "user", workspaceId: "ws", read: true, write: false, historyFrom: 0 }, actors: [] };
const page = { groupChatId: "group", topicId: "topic", audienceRevision: 1, generation: "gen", committedSeq: 1, coveredThrough: 1, afterSeq: 0, projectionScope: "member:user", events: [{ messageId: "message", seq: 1, revision: 1, senderId: "user", actorId: "agent", source: "web", deleted: false, text: "模型工具结果", digest: "fixture", uiArtifacts: artifacts }] };
const api = { get: async () => group, messages: async () => page } as unknown as GroupChatApi;
function Probe() {
  const [scope, setScope] = useState("a");
  const [allowed, setAllowed] = useState(true);
  const kind = new URLSearchParams(location.search).get("entry") || "workspace-acp";
  const event = { cursor: 1, sequence: 1, turnId: "turn", type: "agent.acp" as const, occurredAt: stamp, data: { kind: "tool", toolId: "real-model-call", title: "完整模型工具结果", status: "completed", data: { content: JSON.stringify(candidate).slice(0, 4096), truncated: true, uiArtifact: scope === "a" ? candidate : { schemaVersion: "invalid" } } } };
  return <main className="min-w-0 p-4"><header className="mb-4 flex gap-3"><strong>{kind} API fixture</strong><button onClick={() => setScope("b")}>切换作用域</button><button onClick={() => setAllowed(false)}>撤销访问</button></header>
    {kind === "session" ? <SessionTimeline workspaceId={allowed ? "ws" : undefined} stage={{ id: "node", title: "回放", status: "succeeded", attempt: 1 }} activeStages={[]} events={[{ seq: 1, taskId: "task", workNodeId: "node", attempt: 1, sessionId: scope, toolCallId: "call", summary: "完整模型工具结果", type: "session.tool.completed", at: stamp, message: "预览".repeat(2500), data: { uiArtifact: scope === "a" ? candidate : { schemaVersion: "invalid" } } }]} connected={false} followsActiveStage={false} sending={false} onSelectStage={() => {}} onFollowActive={() => {}} onLoadEventContent={async () => { throw new Error("fixture no content request"); }} onSend={() => {}} />
    : kind === "group" ? allowed && <GroupChatPage ownerId="user" workspaceId="ws" groupChatId="group" topicId="topic" api={api} />
    : kind === "sidecar" ? <SidecarChat disabled={!allowed} key={scope} source={{ workspaceId: "ws", conversationId: "chat", messageId: "source", text: "模型结果", conversationType: "agent_session", runtimeId: "codex", nonce: scope }} onClose={() => {}} />
    : <AgentACPTimeline events={allowed ? [event, event] : []} turns={[]} onPermission={() => {}} artifactScope={{ workspaceId: "ws", conversationId: "chat", scopeKey: scope }} />}
  </main>;
}
createRoot(document.getElementById("root")!).render(<QueryClientProvider client={client}><MemoryRouter><Probe /></MemoryRouter></QueryClientProvider>);
