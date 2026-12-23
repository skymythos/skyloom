import { beforeEach, expect, it, vi } from "vitest";
import { chatConversationPreparationGet } from "./generated/chat/chat";
import { getChatConversationPreparation } from "./chat-conversation-preparation";

vi.mock("./generated/chat/chat", () => ({ chatConversationPreparationGet: vi.fn() }));
const resources = [
  { id: "environment", kind: "environment", name: "environment", state: "ready" },
  { id: "workspace", kind: "workspace", name: "workspace", state: "ready" },
];
beforeEach(() => vi.resetAllMocks());

const progress = { id: "clone", path: "repositories/app", stage: "verify_remote" };
it.each([undefined, 0, 30, 100])("允许未来的非空阶段与合法进度 %s", async percent => {
  const repository = { id: "repo", kind: "repository", name: "app", state: "running", progress: { ...progress, percent } };
  vi.mocked(chatConversationPreparationGet).mockResolvedValue({ data: { state: "preparing", resources: [...resources, repository] } } as never);
  await expect(getChatConversationPreparation("ws", "conv", "cloud")).resolves.toMatchObject({ resources: [...resources, repository] });
});

it.each([
  null, [], {}, { ...progress, stage: "" }, { ...progress, stage: 42 }, { ...progress, id: "" }, { ...progress, path: "" },
  ...[NaN, Infinity, -1, 101, "30", null].map(percent => ({ ...progress, percent })),
])("拒绝畸形克隆进度，ready 响应也不能放行 %#", async invalid => {
  for (const state of ["preparing", "ready"]) {
    const repository = { id: "repo", kind: "repository", name: "app", state: state === "ready" ? "ready" : "running", progress: invalid };
    vi.mocked(chatConversationPreparationGet).mockResolvedValue({ data: { state, resources: [...resources, repository] } } as never);
    await expect(getChatConversationPreparation("ws", "conv", "cloud")).rejects.toThrow("Invalid conversation preparation progress");
  }
});

it("固定 scope 读取权威就绪状态", async () => {
  vi.mocked(chatConversationPreparationGet).mockResolvedValue({ data: { state: "ready", resources } } as never);
  await expect(getChatConversationPreparation("ws", "conv", "machine:machine-a")).resolves.toEqual({ state: "ready", resources });
  expect(chatConversationPreparationGet).toHaveBeenCalledWith({ workspaceId: "ws", conversationId: "conv" }, { signal: undefined, headers: { "X-Fusion-Machine-ID": "machine-a" } });
});

it.each([
  { state: "ready", resources: [] },
  { state: "ready", resources: [...resources, { id: "repo", kind: "repository", name: "repo", state: "running" }] },
  { state: "preparing", resources },
  { state: "mystery", resources },
  { state: "ready", resources: [resources[0], resources[0], resources[1]] },
  { state: "ready", resources: [{ ...resources[0], kind: "unknown" }, resources[1]] },
])("拒绝不完整或冲突的准备状态 %#", async data => {
  vi.mocked(chatConversationPreparationGet).mockResolvedValue({ data } as never);
  await expect(getChatConversationPreparation("ws", "conv", "cloud")).rejects.toThrow();
});

const validLine = { stage: "receiving", text: "Receiving objects:  73% (1482/2031), 28.40 MiB | 12.10 MiB/s", percent: 73, done: false, updatedAt: "2026-11-15T14:22:03Z" };
it("保留合法的 progress.lines 终端阶段行", async () => {
  const repository = { id: "repo", kind: "repository", name: "app", state: "running", progress: { ...progress, stage: "receiving", percent: 73, lines: [validLine] } };
  vi.mocked(chatConversationPreparationGet).mockResolvedValue({ data: { state: "preparing", resources: [...resources, repository] } } as never);
  await expect(getChatConversationPreparation("ws", "conv", "cloud")).resolves.toMatchObject({ resources: [...resources, repository] });
});

it.each([
  "bad",
  [null],
  [{ ...validLine, stage: "" }],
  [{ ...validLine, text: "" }],
  [{ ...validLine, text: "a".repeat(257) }],
  [{ ...validLine, text: "bad\u001b[31mline" }],
  [{ ...validLine, updatedAt: "not-a-timestamp" }],
  [{ ...validLine, percent: 101 }],
  [{ ...validLine, done: "yes" }],
  Array.from({ length: 17 }, () => validLine),
])("拒绝畸形或超限的 progress.lines %#", async invalidLines => {
  const repository = { id: "repo", kind: "repository", name: "app", state: "running", progress: { ...progress, lines: invalidLines } };
  vi.mocked(chatConversationPreparationGet).mockResolvedValue({ data: { state: "preparing", resources: [...resources, repository] } } as never);
  await expect(getChatConversationPreparation("ws", "conv", "cloud")).rejects.toThrow("Invalid conversation preparation progress");
});
