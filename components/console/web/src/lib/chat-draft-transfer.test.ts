import { describe, expect, it } from "vitest";
import { chatDraftKey, transferChatDraft } from "./chat-draft-transfer";

describe("协作会话草稿迁移", () => {
  it("切换到已有会话时保留两端正文与无关会话", () => {
    const source = chatDraftKey("ws", "cloud", "", "", "agent_session");
    const target = chatDraftKey("ws", "cloud", "project", "existing", "agent_session");
    const before = { [source]: "本次协作目标", [target]: "原会话未发送草稿", unrelated: "保留" };
    expect(transferChatDraft(before, source, target)).toEqual({ [target]: "原会话未发送草稿\n\n本次协作目标", unrelated: "保留" });
    expect(before[source]).toBe("本次协作目标");
  });
  it("切回新会话使用相同的新会话键，不覆盖新会话草稿", () => {
    const source = chatDraftKey("ws", "cloud", "project", "existing", "agent_session");
    const target = chatDraftKey("ws", "cloud", "", "", "agent_session");
    expect(transferChatDraft({ [source]: "继续协作", [target]: "新的目标" }, source, target)[target]).toBe("新的目标\n\n继续协作");
    expect(target).toContain("new:agent_session");
  });
  it("原地选择、空来源和相同正文不会清空或重复目标输入", () => {
    const drafts = { target: "未发送内容" };
    expect(transferChatDraft(drafts, "target", "target")).toBe(drafts);
    expect(transferChatDraft(drafts, "empty", "target")).toBe(drafts);
    expect(transferChatDraft({ source: "相同内容", target: "相同内容" }, "source", "target")).toEqual({ target: "相同内容" });
  });
});
