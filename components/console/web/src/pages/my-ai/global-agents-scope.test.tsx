// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { personalInstructionsGet, personalInstructionsSave } from "../../api/generated/identity/identity";
import { ClientDraftScope, ClientDraftScopeContext } from "../../lib/client-draft-scope";
import { GlobalAgentsPage } from "./global-agents-page";

vi.mock("../../api/generated/identity/identity", () => ({ personalInstructionsGet: vi.fn(), personalInstructionsSave: vi.fn() }));
vi.mock("@monaco-editor/react", () => ({ default: ({ value, onChange }: { value: string; onChange: (value: string) => void }) => <textarea aria-label="AGENTS.md" value={value} onChange={event => onChange(event.target.value)} />, loader: { config: vi.fn() } }));
const response = (userId: string, text: string) => ({ code: "ok" as const, info: "", data: { userId, text, revision: 1, enabled: true, updatedAt: "now" } });
afterEach(() => { cleanup(); vi.resetAllMocks(); });
function surface(scope: ClientDraftScope, ownerId: string, client: QueryClient) {
  return <QueryClientProvider client={client}><ClientDraftScopeContext.Provider value={scope}><GlobalAgentsPage ownerId={ownerId} workspaceId="ws" onBack={() => {}} /></ClientDraftScopeContext.Provider></QueryClientProvider>;
}
it("换用户后迟到读取不能显示旧用户正文", async () => {
  let finish!: (value: ReturnType<typeof response>) => void;
  vi.mocked(personalInstructionsGet).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; })).mockResolvedValueOnce(response("bob", "Bob 的正文"));
  const alice = new ClientDraftScope("alice", "ws"), bob = new ClientDraftScope("bob", "ws");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(surface(alice, "alice", client));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => alice.clear());
  view.rerender(surface(bob, "bob", client));
  expect(await screen.findByRole("textbox", { name: "AGENTS.md" }, { timeout: 5000 })).toHaveProperty("value", "Bob 的正文");
  await act(async () => finish(response("alice", "Alice 私密正文")));
  expect(screen.getByRole("textbox", { name: "AGENTS.md" })).toHaveProperty("value", "Bob 的正文");
  expect(screen.queryByText("Alice 私密正文")).toBeNull();
  bob.clear();
});
it("撤权后迟到保存不能恢复草稿或显示成功", async () => {
  let finish!: (value: ReturnType<typeof response>) => void;
  vi.mocked(personalInstructionsGet).mockResolvedValue(response("alice", "原文"));
  vi.mocked(personalInstructionsSave).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const scope = new ClientDraftScope("alice", "ws");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(surface(scope, "alice", client));
  const editor = await screen.findByRole("textbox", { name: "AGENTS.md" }, { timeout: 5000 });
  fireEvent.change(editor, { target: { value: "私密草稿" } });
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => scope.clear());
  await act(async () => finish(response("alice", "私密草稿")));
  expect(screen.queryByRole("textbox", { name: "AGENTS.md" })).toBeNull();
});
