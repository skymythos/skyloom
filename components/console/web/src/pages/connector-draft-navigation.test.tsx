// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, Link, Outlet, RouterProvider } from "react-router-dom";
import { afterEach, expect, it } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { SettingsDraftNavigationProvider } from "../components/settings-draft-navigation";
import { ConnectorDraftProvider, useConnectorDrafts } from "./connector-drafts";

afterEach(cleanup);
function Editor() {
  const drafts = useConnectorDrafts();
  return <><input aria-label="Token" value={drafts.get("git").values.token ?? ""} onChange={event => drafts.update("git", current => ({ ...current, values: { token: event.target.value } }))} /><Link to="?connector=mcp:one&environment=staging&version=1.0.0">Switch environment</Link><Link to="/w/ws/chat">Leave</Link></>;
}

it("同页 connector/environment/version 变化保留草稿，离开工作面仍需确认", async () => {
  const user = userEvent.setup();
  const router = createMemoryRouter([{ element: <SettingsDraftNavigationProvider><Outlet /></SettingsDraftNavigationProvider>, children: [
    { path: "/w/ws/connectors", element: <ConnectorDraftProvider scope="u:ws"><Editor /></ConnectorDraftProvider> },
    { path: "/w/ws/chat", element: <p>Chat page</p> },
  ] }], { initialEntries: ["/w/ws/connectors"] });
  render(<QueryClientProvider client={new QueryClient()}><RouterProvider router={router} /></QueryClientProvider>);
  await user.type(screen.getByLabelText("Token"), "draft-only");
  await user.click(screen.getByRole("link", { name: "Switch environment" }));
  expect(router.state.location.search).toContain("environment=staging");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect((screen.getByLabelText("Token") as HTMLInputElement).value).toBe("draft-only");
  await user.click(screen.getByRole("link", { name: "Leave" }));
  expect(await screen.findByRole("dialog", { name: "离开连接与授权？" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "继续编辑" }));
  expect((screen.getByLabelText("Token") as HTMLInputElement).value).toBe("draft-only");
});
