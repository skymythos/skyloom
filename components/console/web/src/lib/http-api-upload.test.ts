// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from "vitest";
import { uploadSkillZip } from "./http-api";
import { formatConsoleError, LocalizedError } from "./i18n-errors";

afterEach(() => vi.unstubAllGlobals());

describe("Skill ZIP upload errors", () => {
  it.each([
    [400, "ZIP 内容不符合 Skill Bundle 规范", "Skill Bundle specification"],
    [403, "当前账号无权向所选范围导入 Skill", "selected scope"],
    [409, "Skill 草稿已更新", "draft has changed"],
    [413, "Skill ZIP 超过上传大小限制", "upload size limit"],
    [500, "Skill ZIP 上传失败", "upload failed"],
  ])("maps HTTP %d to feedback in either locale and preserves the cause", async (status, chinese, english) => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status }));
    const file = new File(["zip"], "review.zip", { type: "application/zip" });

    const error = await uploadSkillZip({ workspaceId: "platform-engineering", scope: "public", file }).catch(error => error);
    expect(error).toBeInstanceOf(LocalizedError);
    expect(error.cause).toMatchObject({ status, code: `http.${status}` });
    expect(formatConsoleError("zh-CN", error)).toContain(chinese);
    expect(formatConsoleError("en", error)).toContain(english);
  });

  it("surfaces server bundle validation issues and truncates extra issues with localized summary", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce({
      ok: false,
      status: 400,
      headers: new Headers(),
      json: async () => ({
        code: "capability.skill_draft.invalid_bundle",
        info: "invalid bundle",
        data: { issues: [{ path: "SKILL.md", message: "missing description" }] },
      }),
    }));
    const file = new File(["zip"], "codex skill!.zip", { type: "application/zip" });
    const single = await uploadSkillZip({ workspaceId: "platform-engineering", scope: "public", file }).catch(err => err);
    expect(single).toBeInstanceOf(Error);
    expect(single).toBeInstanceOf(LocalizedError);
  expect(formatConsoleError("zh-CN", single)).toBe("SKILL.md: missing description");
  expect(formatConsoleError("en", single)).toBe("SKILL.md: missing description");

    vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce({
      ok: false,
      status: 400,
      headers: new Headers(),
      json: async () => ({
        code: "capability.skill_draft.invalid_bundle",
        info: "invalid bundle",
        data: {
          issues: [
            { path: "a.md", message: "err 1" },
            { path: "b.md", message: "err 2" },
            { path: "c.md", message: "err 3" },
            { path: "d.md", message: "err 4" },
          ],
        },
      }),
    }));
    const many = await uploadSkillZip({ workspaceId: "platform-engineering", scope: "public", file }).catch(err => err);
    expect(many).toBeInstanceOf(LocalizedError);
    expect(formatConsoleError("zh-CN", many)).toContain("a.md: err 1; b.md: err 2; c.md: err 3");
    expect(formatConsoleError("zh-CN", many)).toContain("1");
    expect(formatConsoleError("en", many)).toContain("(1 more)");
  });
});
