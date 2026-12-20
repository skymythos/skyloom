// @vitest-environment jsdom
import { webcrypto } from "node:crypto";
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { addTaskWorkspaceReference, useTaskWorkspaceReferences, validateTaskWorkspaceReferences } from "./task-workspace-references";
import type { TaskWorkspaceTarget } from "./task-workspace-api";

const request = vi.hoisted(() => vi.fn());
vi.mock("./task-workspace-api", () => ({
 taskWorkspaceRequest: request,
 taskTargetKey: (target: TaskWorkspaceTarget) => JSON.stringify([target.workspaceId, target.taskId, target.workNodeId, target.attempt, target.executionGeneration, target.runtimeGeneration, target.sessionId]),
}));
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.clearAllMocks(); });
const target: TaskWorkspaceTarget = { workspaceId: "ws", taskId: "reference-test", workNodeId: "stage", attempt: 2, executionGeneration: 5, runtimeGeneration: 8, sessionId: "s2" };
const selection = { workspaceId: "ws", conversationId: "native-workspace", scope: "project" as const, path: "src/a.ts", content: "my selected draft", revision: "v1", unsaved: true, startLine: 2, endLine: 3 };
function Probe({ scope }: { scope: TaskWorkspaceTarget }) {
 const { references } = useTaskWorkspaceReferences(scope);
 return <output data-testid="references">{JSON.stringify(references)}</output>;
}

it("选区只加入当前stage草稿，不获取编辑权、不发送消息；切stage后引用仍归原目标", async () => {
 vi.stubGlobal("crypto", webcrypto);
 const view = render(<Probe scope={target} />);
 await act(async () => { await addTaskWorkspaceReference(target, "code", selection); });
 const references = JSON.parse(screen.getByTestId("references").textContent!);
 expect(references).toEqual([expect.objectContaining({ target, area: "code", path: selection.path, revision: "v1", content: selection.content, unsaved: true, startLine: 2, endLine: 3, sha256: expect.stringMatching(/^[a-f0-9]{64}$/) })]);
 expect(request).not.toHaveBeenCalled();
 view.rerender(<Probe scope={{ ...target, workNodeId: "other-stage" }} />);
 expect(screen.getByTestId("references").textContent).toBe("[]");
 view.rerender(<Probe scope={{ ...target, attempt: 3, sessionId: "s3" }} />);
 expect(screen.getByTestId("references").textContent).toBe("[]");
 view.rerender(<Probe scope={target} />);
 expect(JSON.parse(screen.getByTestId("references").textContent!)).toEqual(references);
});

it("发送前校验引用使用原stage版本；显式选择快照后保留选区而不重读替换", async () => {
 const reference = { target: { ...target, taskId: "validate-test" }, area: "code" as const, path: "src/a.ts", revision: "v1", content: selection.content, sha256: "a".repeat(64) };
 request.mockResolvedValue({ payload: { revision: "v2" } });
 await expect(validateTaskWorkspaceReferences([reference])).rejects.toMatchObject({ messageKey: "taskWorkspace.referenceChanged" });
 expect(request).toHaveBeenCalledWith(reference.target, "code", "read", { path: "src/a.ts", offset: 0, limit: 1 });
 request.mockClear();
 await expect(validateTaskWorkspaceReferences([{ ...reference, useSnapshot: true }])).resolves.toBeUndefined();
 expect(request).not.toHaveBeenCalled();
 expect(reference.content).toBe(selection.content);
});
