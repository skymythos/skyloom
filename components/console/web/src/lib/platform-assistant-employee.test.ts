import { describe, expect, it } from "vitest";
import { translate, type Translator } from "./i18n";
import type { ChatConversationTurn } from "./types";
import { isPlatformAssistantMention, platformAssistantEmployeeId, platformAssistantMemberUsage, platformAssistantMention, platformAssistantTurnMember } from "./platform-assistant-employee";

const t: Translator = (key, values) => translate("zh-CN", key, values);
const source = { kind: "employee_assignment", id: platformAssistantEmployeeId, name: "平台助手", version: "1", enabled: true, content: "平台资源任务" };
const turn = (sources = [source], status: ChatConversationTurn["status"] = "succeeded") => ({ id: "platform-turn", status, instructions: { sources } }) as ChatConversationTurn;

describe("平台助手的会话身份", () => {
  it("按保留身份选择，名称相同的普通员工不获得内置身份", () => {
    const mention = platformAssistantMention(t);
    expect(mention).toMatchObject({ employeeId: platformAssistantEmployeeId, agentAssetId: "", releaseVersion: "", displayName: "平台助手" });
    for (const kind of ["Task Flow", "Task Node", "Employee", "Automations", "Knowledge", "能力市场"]) expect(mention.description).toContain(kind);
    expect(isPlatformAssistantMention(mention)).toBe(true);
    expect(isPlatformAssistantMention({ ...mention, employeeId: "ordinary-employee" })).toBe(false);
  });

  it("只有本轮服务端冻结的有效内置身份产生具名成员", () => {
    expect(platformAssistantTurnMember(turn(), t)?.displayName).toBe("平台助手");
    expect(platformAssistantTurnMember(undefined, t)).toBeUndefined();
    for (const sources of [[{ ...source, enabled: false }], [{ ...source, version: "2" }], [{ ...source, kind: "personal" }], [{ ...source, id: "ordinary-employee" }], [source, { ...source, id: "other" }]]) {
      expect(platformAssistantTurnMember(turn(sources), t)).toBeUndefined();
    }
  });

  it("成员状态使用最近的真实轮次，后续未点名轮次保留参与历史", () => {
    const ordinary = turn([], "running");
    expect(platformAssistantMemberUsage([ordinary], t)).toBeUndefined();
    expect(platformAssistantMemberUsage([turn(), ordinary], t)).toMatchObject({ id: platformAssistantEmployeeId, state: "idle", avatarIdentity: "assistant" });
    expect(platformAssistantMemberUsage([turn(), { ...turn([source], "running"), id: "latest", createdAt: "2026-11-16T00:00:00Z" }], t)).toMatchObject({ state: "working", status: "运行中" });
    expect(platformAssistantMemberUsage([turn([source], "failed")], t)).toMatchObject({ state: "error" });
  });

  it("加载旧页的乱序轮次不会让最新成员状态回退", () => {
    const older = { ...turn([source], "failed"), id: "older", createdAt: "2026-11-01T00:00:00Z" };
    const latest = { ...turn(), id: "latest", createdAt: "2026-11-16T00:00:00Z" };
    expect(platformAssistantMemberUsage([latest, older], t)).toMatchObject({ state: "idle", status: "已就绪" });
    expect(platformAssistantMemberUsage([{ ...latest, status: "running" }, { ...older, status: "succeeded" }], t)).toMatchObject({ state: "working" });
  });

  it("最新页没有助手轮次时从服务端参与摘要恢复，并优先最新执行", () => {
    const summary = { employeeId: platformAssistantEmployeeId, turnId: "summary-turn", status: "succeeded" as const, createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:01Z" };
    expect(platformAssistantMemberUsage([], t, [summary])).toMatchObject({ name: "平台助手", state: "idle" });
    expect(platformAssistantMemberUsage([], t, [{ ...summary, employeeId: "ordinary" }])).toBeUndefined();
    const older = { ...turn([source], "failed"), createdAt: "2026-11-01T00:00:00Z" };
    expect(platformAssistantMemberUsage([older], t, [summary])).toMatchObject({ state: "idle" });
    expect(platformAssistantMemberUsage([{ ...turn([source], "running"), createdAt: "2026-11-16T00:01:00Z" }], t, [summary])).toMatchObject({ state: "working" });
  });
});
