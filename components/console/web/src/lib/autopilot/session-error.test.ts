import { describe, expect, it } from "vitest";
import { classifySessionError } from "./session-error";

describe("classifySessionError", () => {
  it("returns null for empty or whitespace errors", () => {
    expect(classifySessionError(undefined)).toBeNull();
    expect(classifySessionError("   ")).toBeNull();
  });

  it("classifies E2B sandbox control plane errors as sandbox infra failure", () => {
    const result = classifySessionError("exClient List (status=405 code=): Method Not Allowed");
    expect(result).toEqual({
      headlineKey: "autopilot.sessionDetail.errorSandboxInfra",
      technical: "exClient List (status=405 code=): Method Not Allowed",
    });
  });

  it("classifies timeout, mcp auth, model, and generic errors", () => {
    expect(classifySessionError("context deadline exceeded")?.headlineKey).toBe("autopilot.sessionDetail.errorTimeout");
    expect(classifySessionError("MCP oauth unauthorized")?.headlineKey).toBe("autopilot.sessionDetail.errorMcpAuth");
    expect(classifySessionError("model gateway 429 rate limit")?.headlineKey).toBe("autopilot.sessionDetail.errorModel");
    expect(classifySessionError("unexpected panic")?.headlineKey).toBe("autopilot.sessionDetail.errorGeneric");
  });
});
