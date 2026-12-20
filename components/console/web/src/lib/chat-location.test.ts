import { describe, expect, it } from "vitest";
import { chatLocationHref, readChatLocation } from "./chat-location";
import { readTaskRequest, taskRequestState } from "./task-request-navigation";

function restore(query: string) {
  return new URL(chatLocationHref("workspace", readChatLocation(new URLSearchParams(query))), "http://console.test").searchParams;
}

describe("chat navigation locations", () => {
  it("restores the active Thread and its message without copying draft or view instructions", () => {
    const params = restore("mode=agent&conversation=main&project=project&thread=child&message=receipt&employeeId=worker&seed=private&files=workspace&agentName=private");
    expect(Object.fromEntries(params)).toEqual({ mode: "agent", conversation: "main", project: "project", thread: "child", message: "receipt" });
  });

  it("keeps the project discussion destination and required machine query boundary", () => {
    expect(Object.fromEntries(restore("mode=agent&project=project&new=1&projectRole=discussion&environment=machine:host"))).toEqual({ mode: "agent", new: "1", environment: "machine:host", project: "project", projectRole: "discussion" });
    expect(restore("mode=assistant&environment=machine:host").has("environment")).toBe(false);
  });

  it("does not keep orphaned anchors or replay new on an existing conversation", () => {
    expect(Object.fromEntries(restore("mode=agent&thread=child&message=message&turn=turn"))).toEqual({ mode: "agent" });
    expect(Object.fromEntries(restore("conversation=chat&new=1&projectRole=discussion"))).toEqual({ conversation: "chat" });
  });

  it("只为新 Quick Chat 保留草稿身份，正文和候选仍留在内存", () => {
    expect(Object.fromEntries(restore("mode=agent&new=1&draft=quick-id&seed=private&agentName=private"))).toEqual({ mode: "agent", new: "1", draft: "quick-id" });
    for (const query of ["mode=agent&conversation=chat", "mode=agent&new=1&project=project", "mode=assistant&new=1", "mode=agent", "groupChat=group"]) {
      expect(restore(`${query}&draft=quick-id`).has("draft")).toBe(false);
    }
  });

  it("restores the group topic without inheriting personal conversation state", () => {
    expect(Object.fromEntries(restore("groupChat=group&topic=topic&conversation=private&project=private&employeeId=worker"))).toEqual({ groupChat: "group", topic: "topic" });
  });

  it("仅在 agent 模式下保留已归档视图而不携带会话锚点", () => {
    expect(Object.fromEntries(restore("mode=agent&view=archived&conversation=qc-1&project=p-1&new=1"))).toEqual({ mode: "agent", view: "archived" });
    expect(restore("mode=assistant&view=archived").has("view")).toBe(false);
    expect(restore("view=archived").has("view")).toBe(false);
  });
});

describe("task request navigation", () => {
  it("keeps multiline task text outside the address and binds it to its workspace", () => {
    const text = "任务 & request=secret\n第二行";
    const state = taskRequestState("workspace", text);
    expect(readTaskRequest(state, "workspace")).toBe(text);
    expect(readTaskRequest(state, "other-workspace")).toBe("");
  });

  it.each([null, "text", {}, { taskRequest: "text" }, { taskRequest: { workspaceId: "workspace", text: 123 } }])("ignores malformed navigation state: %j", state => {
    expect(readTaskRequest(state, "workspace")).toBe("");
  });
});
