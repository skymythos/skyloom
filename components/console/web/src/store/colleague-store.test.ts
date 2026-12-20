import { describe, expect, it } from "vitest";
import {
  colleagueQueryKey,
  colleagueFailure,
} from "./colleague-store";

describe("员工授权目录", () => {
  it("查询缓存跨本人和 Workspace 隔离，细节版本成为查询键", () => {
    const key = colleagueQueryKey(
      { ownerId: "alice", workspaceId: "ws1" },
      "experience",
      "employee",
      1,
      "project",
      "effective",
      1,
    );
    expect(key).not.toEqual(
      colleagueQueryKey(
        { ownerId: "bob", workspaceId: "ws1" },
        "experience",
        "employee",
        1,
        "project",
        "effective",
        1,
      ),
    );
    expect(key).not.toEqual(
      colleagueQueryKey(
        { ownerId: "alice", workspaceId: "ws2" },
        "experience",
        "employee",
        1,
        "project",
        "effective",
        1,
      ),
    );
    expect(colleagueFailure({ status: 409 })).toContain("输入已保留");
    expect(colleagueFailure(Object.assign(new Error("证据尚未验证"), { status: 409, code: "learning.needs_validation" }))).toBe("操作与当前状态冲突，请刷新后核对。");
  });
});
