// @vitest-environment jsdom

import { render, screen, waitFor } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { LegacyOverviewRedirect } from "./app";

describe("旧 Overview 链接", () => {
  it("保留查询参数和锚点，覆盖 section 并替换历史记录", async () => {
    const router = createMemoryRouter([
      { path: "/before", element: <div>之前</div> },
      { path: "/w/:workspaceId/overview", element: <LegacyOverviewRedirect /> },
      { path: "/w/:workspaceId/settings", element: <div>设置</div> },
    ], { initialEntries: ["/before", "/w/example/overview?view=weekly&section=old#detail"], initialIndex: 1 });
    render(<RouterProvider router={router} />);
    await screen.findByText("设置");
    expect(router.state.location.pathname).toBe("/w/example/settings");
    expect(new URLSearchParams(router.state.location.search).get("view")).toBe("weekly");
    expect(new URLSearchParams(router.state.location.search).getAll("section")).toEqual(["team-overview"]);
    expect(router.state.location.hash).toBe("#detail");
    await router.navigate(-1);
    await waitFor(() => expect(router.state.location.pathname).toBe("/before"));
  });
});
