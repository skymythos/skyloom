// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, describe, expect, it } from "vitest";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import type { FusionAgentsApi } from "../../lib/fusion-agents/contract";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { SampleDataNotice } from "./primitives";

function renderNotice(api: FusionAgentsApi) {
  render(<QueryClientProvider client={new QueryClient()}><FusionAgentsApiProvider api={api}><SampleDataNotice /></FusionAgentsApiProvider></QueryClientProvider>);
}

describe("SampleDataNotice", () => {
  afterEach(cleanup);

  it("marks sample data only", () => {
    renderNotice(new MockFusionAgentsApi());
    expect(screen.getByText("示例数据")).toBeTruthy();
    cleanup();
    renderNotice({ ...new MockFusionAgentsApi(), subscribe: () => () => {}, sample: false } as unknown as FusionAgentsApi);
    expect(screen.queryByText("示例数据")).toBeNull();
  });
});
