import { expect, it } from "vitest";
import { translate, type Translator } from "../../lib/i18n";
import type { EmployeeRecallEvent, RecallExperienceSelection } from "../../lib/employee-recalls";
import { recallGraphEvent, recallQuestion, recallSelectionKey, recallSourceHref, recallSourceVersions } from "./recall-presentation";

const t: Translator = (key, values) => translate("zh-CN", key, values);
const experience = (): RecallExperienceSelection => ({ kind: "experience", id: "exp", revision: 3, title: "旧结论", content: "旧正文", sourceState: "available", verification: { state: "validated", validationWorkIds: ["w2"] }, sources: [
  { id: "e1", workId: "w1", role: "source", source: { workspaceId: "ws", taskId: "task/1", turnId: "turn1", workNodeId: "node1", attempt: 2, generation: 3, taskSnapshotGeneration: 4 }, outcome: "failure", testsExecuted: false },
  { id: "e2", workId: "w2", role: "validation", source: { workspaceId: "ws", conversationId: "chat/2" }, outcome: "success", testsExecuted: true, capturedAt: "2026-10-18T08:00:00Z" },
] });

it("历史来源只使用精确快照，保留原结果、不同验证角色及工作链接", () => {
  const [version] = recallSourceVersions(experience(), t);
  expect(version).toMatchObject({ revision: 3, title: "旧结论", content: "旧正文", evidenceRefs: ["e1", "e2"] });
  expect(version.workRecords?.[0]).toMatchObject({ id: "e1", status: "failure", href: "/w/ws/tasks/task%2F1", details: ["来源工作", "记录未执行测试", "轮次：turn1", "工作节点：node1", "执行尝试：2", "执行版本：3", "任务快照版本：4", "e1"] });
  expect(version.workRecords?.[1]).toMatchObject({ id: "e2", status: "success", href: "/w/ws/chat?conversation=chat%2F2", details: ["验证工作", "记录已执行测试", "e2"] });
  expect(recallSourceHref({ workspaceId: "ws" })).toBeUndefined();
  expect(recallSourceVersions({ ...experience(), sources: [] }, t)[0].workRecords).toEqual([]);
});

it("记忆与经验键独立，缺失评分不补值，受限标题不会进入画布", () => {
  const memory = { kind: "memory" as const, id: "exp", revision: 3, title: "用中文" };
  const exp = { ...experience(), state: "counterexample" };
  const event: EmployeeRecallEvent = { id: "turn", employeeId: "root", workspaceId: "ws", conversationId: "c", turnId: "t", query: "问题", createdAt: "2026-10-18T08:00:00Z", memoryStatus: "recorded", experienceStatus: "unavailable", selected: [memory, exp, { ...experience(), sourceState: "unavailable", title: "不可展示" }] };
  const graph = recallGraphEvent(event, t);
  expect(recallSelectionKey(memory, 0)).not.toBe(recallSelectionKey(exp, 0));
  expect(graph.selected[0]).toMatchObject({ kind: "memory", title: "用中文" });
  expect(graph.selected[1]).toMatchObject({ kind: "experience", verification: "counterexample" });
  expect(graph.selected[2].title).not.toContain("不可展示");
  expect(graph.selected[2].unavailable).toBe(true);
  expect(graph.selected[2]).not.toHaveProperty("revision");
  expect(graph.selected[2]).not.toHaveProperty("score");
  expect(graph.selected[2]).not.toHaveProperty("verification");
  expect(recallQuestion("  ", t)).toBe("该轮未记录文字问题");
});
