import { describe, expect, it } from "vitest";
import { translate } from "./i18n";
import { formatIdentityWorkspaceName, formatWorkspaceName } from "./workspace-name";
import type { AuthIdentity } from "./types";

const tZh = (key: Parameters<typeof translate>[1], values?: Parameters<typeof translate>[2]) => translate("zh-CN", key, values);
const tEn = (key: Parameters<typeof translate>[1], values?: Parameters<typeof translate>[2]) => translate("en", key, values);

describe("formatWorkspaceName", () => {
  it("将未自定义改名的默认工作区按当前界面语言展示为默认/Default", () => {
    expect(formatWorkspaceName(tZh, "Default", true)).toBe("默认");
    expect(formatWorkspaceName(tZh, " Default ", true)).toBe("默认");
    expect(formatWorkspaceName(tEn, "Default", true)).toBe("Default");
  });

  it("自定义改名后的默认工作区与普通工作区均原样显示", () => {
    expect(formatWorkspaceName(tZh, "研发空间", true)).toBe("研发空间");
    expect(formatWorkspaceName(tEn, "研发空间", true)).toBe("研发空间");
    expect(formatWorkspaceName(tZh, "Public", true)).toBe("Public");
    expect(formatWorkspaceName(tZh, "Default", false)).toBe("Default");
    expect(formatWorkspaceName(tZh, "Default")).toBe("Default");
  });

  it("formatIdentityWorkspaceName 从当前成员关系解析默认工作区多语言名称", () => {
    const identity: AuthIdentity = {
      userId: "u1",
      displayName: "U1",
      isAdmin: false,
      workspaceMemberships: [
        { workspaceId: "ws-default", workspaceName: "Default", workspacePublic: true, role: "workspace_member" },
        { workspaceId: "ws-team", workspaceName: "Default", workspacePublic: false, role: "workspace_admin" },
      ],
    };
    expect(formatIdentityWorkspaceName(tZh, identity, "ws-default")).toBe("默认");
    expect(formatIdentityWorkspaceName(tEn, identity, "ws-default")).toBe("Default");
    expect(formatIdentityWorkspaceName(tZh, identity, "ws-team")).toBe("Default");
    expect(formatIdentityWorkspaceName(tZh, identity, "missing")).toBeUndefined();
  });
});
