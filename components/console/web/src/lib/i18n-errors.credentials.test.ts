import { describe, expect, it } from "vitest";
import { formatConsoleError } from "./i18n-errors";

describe("task credential preflight guidance", () => {
  it("explains missing notification OAuth authorization without showing diagnostics", () => {
    const error = { code: "cowork.notification_authorization_required", status: 422, message: "sensitive diagnostic" };
    expect(formatConsoleError("zh-CN", error)).toContain("运行执行者");
    expect(formatConsoleError("zh-CN", error)).toContain("连接与授权");
    expect(formatConsoleError("en", error)).toContain("run executor");
    expect(formatConsoleError("zh-CN", error)).not.toContain("sensitive diagnostic");
  });
  it("directs users to their workspace connectors in both languages", () => {
    const error = { code: "task.credentials_required", status: 422, message: "sensitive diagnostic" };
    const chinese = formatConsoleError("zh-CN", error);
    const english = formatConsoleError("en", error);
    expect(chinese).toContain("个人模型凭据");
    expect(chinese).toContain("Git 连接授权");
    expect(chinese).toContain("连接器");
    expect(english).toContain("personal model credential or Git authorization");
    expect(english).toContain("Connectors in the current workspace");
    expect(chinese + english).not.toContain("sensitive diagnostic");
  });
  it("distinguishes personal credentials from the Automation platform Key", () => {
    const personal = formatConsoleError("zh-CN", { code: "chat.personal_credential_required", message: "hidden" });
    const planning = formatConsoleError("zh-CN", { code: "personal_credential_required", message: "hidden" });
    expect(planning).toContain("自己的 API Key");
    const workspace = formatConsoleError("zh-CN", { code: "cowork.workspace_credential_required", message: "hidden" });
    expect(personal).toContain("自己的 API Key");
    expect(personal).toContain("连接器");
    expect(workspace).toContain("平台 Key");
    expect(workspace).toContain("平台 LLM 网关设置");
    expect(workspace).not.toContain("Workspace Key");
    expect(formatConsoleError("en", { code: "cowork.workspace_credential_required" })).toContain("platform Key");
    expect(personal + workspace).not.toContain("hidden");
  });

});
