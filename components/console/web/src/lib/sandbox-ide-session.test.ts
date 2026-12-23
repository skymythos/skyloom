// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { connectIDESession } from "./sandbox-ide-session";

const scope = { workspaceId: "w1", taskId: "t1", runtimeGeneration: 3, workNodeId: "code", attempt: 7 };
const target = "g/3/worknodes/code/attempts/7/";
const path = `/sandboxes/w1/t1/agent/${target}`;
const launch = `https://gateway.example/_auth#token=secret&app=agent&target=${encodeURIComponent(target)}`;
const fetchMock = vi.fn<typeof fetch>();
const success = () => Response.json({ path, expiresAt: new Date(Date.now() + 300_000).toISOString() });
beforeEach(() => { vi.stubGlobal("fetch", fetchMock); fetchMock.mockReset(); });
afterEach(() => vi.unstubAllGlobals());

describe("connectIDESession", () => {
  it("renews with a fresh grant and returns a token-free URL and actual deadline", async () => {
    fetchMock.mockResolvedValueOnce(success());
    const session = await connectIDESession(launch, scope);
    expect(session.url).toBe(`https://gateway.example${path}`);
    expect(session.expiresAt).toBeGreaterThan(Date.now());
    expect(fetchMock).toHaveBeenCalledWith(new URL(`https://gateway.example${path}__fusion/session`), expect.objectContaining({ method: "POST", credentials: "include", body: JSON.stringify({ token: "secret", app: "agent", target }) }));
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
  it("exchanges the unconsumed token when the browser session expired", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 401 })).mockResolvedValueOnce(success());
    await connectIDESession(launch, scope);
    expect(fetchMock).toHaveBeenLastCalledWith(new URL("https://gateway.example/_session"), expect.any(Object));
  });
  it("does not bypass revoked authorization with another exchange", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 403 }));
    await expect(connectIDESession(launch, scope)).rejects.toThrow("IDE session unavailable");
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
  it.each(["javascript:alert(1)", launch.replace(encodeURIComponent(target), encodeURIComponent(target.replace("/7/", "/8/"))), launch.replace("app=agent", "app=terminal"), launch.replace("https://", "https://user@"), launch.replace("/_auth", "/other")])("rejects malformed or changed launch scope %s", async (url) => {
    await expect(connectIDESession(url, scope)).rejects.toThrow();
    expect(fetchMock).not.toHaveBeenCalled();
  });
  it.each([{ path: "/other", expiresAt: new Date(Date.now() + 300_000).toISOString() }, { path }, { path, expiresAt: "2000-01-01T00:00:00Z" }])("rejects an invalid response %j", async (data) => {
    fetchMock.mockResolvedValueOnce(Response.json(data));
    await expect(connectIDESession(launch, scope)).rejects.toThrow("Invalid IDE session deadline");
  });
});
