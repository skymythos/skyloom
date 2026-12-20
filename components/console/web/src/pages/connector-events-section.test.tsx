// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { connectorEventsConnectors } from "../api/generated/connector-events/connector-events";
import { ConnectorCredentialDialog } from "./connector-credential-dialog";
import { ConnectorDraftProvider } from "./connector-drafts";
import { ConnectorOAuthProvider } from "./connector-oauth";
import type { OrdinaryConnector } from "./connector-types";

vi.mock("../api/generated/connector-events/connector-events", () => ({ connectorEventsConnectors: vi.fn() }));
afterEach(() => { cleanup(); vi.clearAllMocks(); });

it("shows only global readiness in the real personal credential dialog", async () => {
  vi.mocked(connectorEventsConnectors).mockResolvedValue({ code: "ok", info: "", data: { connectors: [{ id: "github", name: "GitHub", provider: "github", ready: false, reason: "webhook_disabled" }] } });
  const entry: Extract<OrdinaryConnector, { kind: "git" }> = { kind: "git", id: "git:github", name: "GitHub", description: "", status: "connected", site: { id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }, credential: { connectorId: "github", configured: true, revision: 1 } };
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><ConnectorDraftProvider scope="u:ws"><ConnectorOAuthProvider><ConnectorCredentialDialog entry={entry} userId="u" events={{ workspaceId: "ws", identity: { userId: "u", displayName: "User", isAdmin: true } }} onClose={() => undefined} /></ConnectorOAuthProvider></ConnectorDraftProvider></QueryClientProvider>);
  expect(await screen.findByText(/平台事件来源: Webhook 已停用/)).toBeTruthy();
  expect(screen.queryByLabelText("签名密钥")).toBeNull();
  expect(screen.queryByLabelText("Webhook 地址")).toBeNull();
  expect(connectorEventsConnectors).toHaveBeenCalledWith({ workspaceId: "ws" });
});
