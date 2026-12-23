import { describe, expect, it } from "vitest";
import { mcpPlaintextCredentialWarning, parseCapabilityRef } from "./capability-ref";

const id = "11111111-1111-4111-8111-111111111111";

describe("capability ref", () => {
  it("round-trips kind, asset id and version", () => {
    const ref = `cli/${id}@1.2.3`;
    expect(parseCapabilityRef(ref)).toEqual({ kind: "cli", assetId: id, version: "1.2.3" });
  });

  it("rejects legacy and unknown refs", () => {
    expect(parseCapabilityRef("code-review@1.0.0")).toBeUndefined();
    expect(parseCapabilityRef(`image/${id}@1.0.0`)).toBeUndefined();
  });

  it("warns only for http endpoints with credential headers", () => {
    const content = (url: string, headers?: Record<string, string>) => ({ mcpServers: { s: { url, headers } } });
    expect(mcpPlaintextCredentialWarning(content("http://mcp:8080", { Authorization: "Bearer {{artifact.T}}" }))).toBe(true);
    expect(mcpPlaintextCredentialWarning(content("http://mcp:8080", { Cookie: "a=b" }))).toBe(true);
    expect(mcpPlaintextCredentialWarning(content("http://mcp:8080", { "X-Api-Key": "k" }))).toBe(true);
    expect(mcpPlaintextCredentialWarning(content("http://mcp:8080", { "X-Request-Id": "1" }))).toBe(false);
    expect(mcpPlaintextCredentialWarning(content("http://mcp:8080", {}))).toBe(false);
    expect(mcpPlaintextCredentialWarning(content("https://mcp", { Authorization: "x" }))).toBe(false);
    expect(mcpPlaintextCredentialWarning(null)).toBe(false);
    expect(mcpPlaintextCredentialWarning({ mcpServers: { s: {} } })).toBe(false);
  });
});
