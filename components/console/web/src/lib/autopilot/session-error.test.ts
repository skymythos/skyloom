import { describe, expect, it } from "vitest";
import { classifySessionError, diagnoseSessionSelfHealing } from "./session-error";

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

  it("classifies timeout, employee allowlist, missing shared keys, script exit, mcp auth, model, and generic errors", () => {
    expect(classifySessionError("context deadline exceeded")?.headlineKey).toBe("autopilot.sessionDetail.errorTimeout");
    expect(classifySessionError("workspace variable unauthorized (employee_unauthorized:emp-audit): ERP_API_KEY")?.headlineKey).toBe("autopilot.sessionDetail.errorEmployeeUnauthorized");
    expect(classifySessionError("missing_parameters: ERP_SHARED_API_KEY")?.headlineKey).toBe("autopilot.sessionDetail.errorSharedKeyMissing");
    expect(classifySessionError("scripts/reconcile_pages.py failed: exit status 2")?.headlineKey).toBe("autopilot.sessionDetail.errorSkillScriptFailed");
    expect(classifySessionError("MCP oauth unauthorized")?.headlineKey).toBe("autopilot.sessionDetail.errorMcpAuth");
    expect(classifySessionError("model gateway 429 rate limit")?.headlineKey).toBe("autopilot.sessionDetail.errorModel");
    expect(classifySessionError("unexpected panic")?.headlineKey).toBe("autopilot.sessionDetail.errorGeneric");
  });

  it("extracts structured self-healing diagnosis for unauthorized employee, missing shared keys, personal OAuth, and Skill script errors", () => {
    expect(diagnoseSessionSelfHealing("workspace secret denied (employee_unauthorized:emp-audit): ERP_API_KEY, ERP_SIGN_SECRET")).toEqual({
      kind: "employee_unauthorized",
      employeeId: "emp-audit",
      keys: ["ERP_API_KEY", "ERP_SIGN_SECRET"],
      technical: "workspace secret denied (employee_unauthorized:emp-audit): ERP_API_KEY, ERP_SIGN_SECRET",
    });
    expect(diagnoseSessionSelfHealing("mcp binding failed: missing_parameters ERP_SHARED_KEY")).toEqual({
      kind: "shared_key_missing",
      keys: ["ERP_SHARED_KEY"],
      technical: "mcp binding failed: missing_parameters ERP_SHARED_KEY",
    });
    expect(diagnoseSessionSelfHealing("MCP personal_auth_required: caller OAuth token missing")).toEqual({
      kind: "personal_oauth_required",
      keys: [],
      technical: "MCP personal_auth_required: caller OAuth token missing",
    });
    expect(diagnoseSessionSelfHealing("run scripts/reconcile_pages.py failed with exit status 1")).toEqual({
      kind: "skill_script_failed",
      keys: [],
      scriptName: "scripts/reconcile_pages.py",
      exitCode: "1",
      technical: "run scripts/reconcile_pages.py failed with exit status 1",
    });
  });
});
