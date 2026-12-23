// @vitest-environment jsdom
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { createPlatformSkillDraft, getCurrentIdentity, getSkillDraft, saveSkillDraft, saveSkillDraftFile } from "../lib/http-api";
import { PlatformResourceSkill } from "./platform-resource-skill";

vi.mock("../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), createPlatformSkillDraft: vi.fn(), getSkillDraft: vi.fn(), saveSkillDraftFile: vi.fn(), saveSkillDraft: vi.fn() }));
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
const source = "---\nname: incident-review\ndescription: Review incidents\n---\n\nDo the work.\n";
const draft = { capabilityId: "cap-1", name: "incident-review", scope: "workspace_private", revision: 1, files: [] };
afterEach(() => { cleanup(); vi.clearAllMocks(); sessionStorage.clear(); });
it("受控字段回写源码，并返回真实 Skill 草稿标识", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner" } as never);
  vi.mocked(createPlatformSkillDraft).mockResolvedValue(draft as never);
  vi.mocked(saveSkillDraftFile).mockResolvedValue({ ...draft, revision: 2, files: [{ path: "SKILL.md", content: source }] } as never);
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...draft, revision: 3 } as never);
  const created = vi.fn();
  function Host() {
    const [text, setText] = useState(source);
    return <PlatformResourceSkill workspaceId="ws" draftId="draft-1" kind="skill" source={text} scope="workspace" revision={0} onChange={setText} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} />;
  }
  render(<QueryClientProvider client={new QueryClient()}><Host /></QueryClientProvider>);
  const input = screen.getByLabelText("SKILL.md") as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: source + "Extra details.\n" } });
  expect(input.value).toContain("Extra details.");
  await waitFor(() => expect(screen.getByRole("button", { name: /保存/ })).not.toHaveProperty("disabled", true));
  fireEvent.click(screen.getByRole("button", { name: /保存/ }));
  await waitFor(() => expect(created).toHaveBeenCalledWith(expect.objectContaining({ resourceKind: "skill", resourceId: "cap-1", receipt: expect.objectContaining({ status: "draft" }) })));
  expect(createPlatformSkillDraft).toHaveBeenCalledWith(expect.objectContaining({ idempotencyKey: "draft-1" }));
});
it("无效源码保留，允许原位修复", () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner" } as never);
  const change = vi.fn();
  render(<QueryClientProvider client={new QueryClient()}><PlatformResourceSkill workspaceId="ws" draftId="draft" kind="skill" source="invalid" scope="workspace" revision={0} onChange={change} onCreated={() => {}} onBusyChange={() => {}} onCancel={() => {}} /></QueryClientProvider>);
  fireEvent.change(screen.getByLabelText("SKILL.md"), { target: { value: "fixed" } });
  expect(change).toHaveBeenCalledWith("fixed");
});

it("部分成功后重开恢复同一 capability，避免重复创建", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner" } as never);
  vi.mocked(createPlatformSkillDraft).mockResolvedValue(draft as never);
  vi.mocked(getSkillDraft).mockResolvedValue(draft as never);
  vi.mocked(saveSkillDraftFile).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ ...draft, revision: 2, files: [{ path: "SKILL.md", content: source }] } as never);
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...draft, revision: 3 } as never);
  const created = vi.fn();
  const mount = () => render(<QueryClientProvider client={new QueryClient()}><PlatformResourceSkill workspaceId="ws" draftId="restore-skill" kind="skill" source={source} scope="workspace" revision={0} onChange={() => {}} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} /></QueryClientProvider>);
  const first = mount();
  await waitFor(() => expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await screen.findByRole("alert");
  first.unmount();
  mount();
  await waitFor(() => expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(created).toHaveBeenCalledWith(expect.objectContaining({ resourceId: "cap-1" })));
  expect(createPlatformSkillDraft).toHaveBeenCalledTimes(1);
});
