// Fusion Agents 的写操作。页面只调用这些 hook：提示由 meta.feedback 统一处理，按钮的忙碌状态用 isPending。
// 错误方式：列表菜单和没有内联区域的操作用 toast；表单里的操作用 inline，由页面在原位置显示。
import { useMutation } from "@tanstack/react-query";
import type { MessageKey } from "../i18n";
import { currentTranslator } from "../query-feedback";
import { useFusionAgentsApi, useLoadRun, useTransitionFlow } from "./api-context";
import type { EnvironmentInput, FlowDefinition, TrialScope, WaitDecision } from "./contract";

export function useDuplicateFlow() {
  const api = useFusionAgentsApi();
  return useMutation({ mutationFn: (id: string) => api.duplicateFlow(id), meta: { feedback: { success: "agents.feedback.flowCopied", error: "toast", errorTitle: "agents.feedback.copyFailed" } } });
}

export function useDeleteFlow() {
  const api = useFusionAgentsApi();
  return useMutation({ mutationFn: (id: string) => api.deleteFlow(id), meta: { feedback: { success: "agents.feedback.flowDeleted", error: "toast", errorTitle: "agents.feedback.deleteFailed" } } });
}

export type FlowDeleteTarget = Pick<FlowDefinition, "id" | "name">;

/** 逐项删除并保留失败目标，重试不会重复删除已经成功的流程。 */
export function useDeleteFlows() {
  const api = useFusionAgentsApi();
  return useMutation({
    mutationFn: async (flows: FlowDeleteTarget[]) => {
      const deleted: string[] = [];
      const failed: { flow: FlowDeleteTarget; error: unknown }[] = [];
      for (const flow of flows) {
        try {
          await api.deleteFlow(flow.id);
          deleted.push(flow.id);
        } catch (error) {
          failed.push({ flow, error });
        }
      }
      return { deleted, failed };
    },
    meta: { feedback: { error: "inline" } },
  });
}

const COMMAND_FEEDBACK: Record<"pause" | "resume", { success: MessageKey; errorTitle: MessageKey }> = {
  pause: { success: "agents.feedback.paused", errorTitle: "agents.feedback.pauseFailed" },
  resume: { success: "agents.feedback.resumed", errorTitle: "agents.feedback.resumeFailed" },
};

/** 暂停或恢复运行。current 是调用方已有的编排；不带时使用未过期的缓存。 */
export function useFlowCommand(command: "pause" | "resume") {
  const transition = useTransitionFlow();
  return useMutation({
    mutationFn: ({ id, current }: { id: string; current?: FlowDefinition }) => transition(id, command, current),
    meta: { feedback: { ...COMMAND_FEEDBACK[command], error: "toast" } },
  });
}

/** 显式保存与自动保存共用写入合同，仅显式保存显示成功反馈。 */
export function useSaveDefinition(save: (flow: FlowDefinition) => Promise<FlowDefinition>) {
  return useMutation({ mutationFn: save, meta: { feedback: { success: "template.lifecycle.saved", error: "inline" } } });
}

type RunInput = { flowId: string; inputs: Record<string, unknown>; idempotencyKey: string; revision?: number; scope?: TrialScope };

const runFeedback = (trial: boolean) => ({ feedback: { success: trial ? "agents.feedback.trialStarted" : "agents.feedback.runStarted", error: "toast", errorTitle: "agents.feedback.runFailed" } } as const);

/** 运行工作面在原位置保留输入和错误，不通过 toast 替代结果。 */
export function useRequestRun(trial: boolean) {
  const api = useFusionAgentsApi();
  return useMutation({ mutationFn: (input: RunInput) => api.requestRun({ ...input, trial }), meta: { feedback: { error: "inline" } } });
}

/** 用一次运行原来的输入重新运行。运行列表的项没有输入，所以先读取这次运行的详情。 */
export function useRerun(trial: boolean) {
  const api = useFusionAgentsApi();
  const loadRun = useLoadRun();
  return useMutation({
    mutationFn: async ({ runId, flowId, idempotencyKey }: { runId: string; flowId: string; idempotencyKey: string }) => {
      const { inputs } = await loadRun(runId);
      return api.requestRun({ flowId, inputs, idempotencyKey, trial });
    },
    meta: runFeedback(trial),
  });
}

export function useCancelRun(error: "toast" | "inline" = "toast") {
  const api = useFusionAgentsApi();
  return useMutation({ mutationFn: (id: string) => api.cancelRun(id), meta: { feedback: { ...(error === "toast" && { success: "agents.feedback.runCanceled", errorTitle: "agents.feedback.cancelFailed" }), error } } });
}

const DECISION_SUCCESS: Record<WaitDecision["kind"], MessageKey> = { approve: "agents.feedback.approved", reject: "agents.feedback.rejected", answer: "agents.feedback.answered" };

/** 处理待办。返回决定的类型，成功提示按类型显示。 */
export function useResolveWait() {
  const api = useFusionAgentsApi();
  return useMutation({
    mutationFn: async ({ id, decision }: { id: string; decision: WaitDecision }) => { await api.resolveWait(id, decision); return decision.kind; },
    meta: { feedback: { success: (kind: WaitDecision["kind"]) => currentTranslator()(DECISION_SUCCESS[kind]), error: "toast", errorTitle: "agents.feedback.resolveFailed" } },
  });
}

/** 换取产物的临时下载链接。失败原因在产物行内说明，不弹 toast。 */
export function useArtifactLink() {
  const api = useFusionAgentsApi();
  return useMutation({ mutationFn: ({ runId, uri }: { runId: string; uri: string }) => api.artifactDownloadUrl(runId, uri), meta: { feedback: { error: "inline" } } });
}

/** 新建或保存环境。id 为 null 表示新建。失败原因显示在弹窗的问题列表中。 */
export function useSaveEnvironment(existing: boolean) {
  const api = useFusionAgentsApi();
  return useMutation({
    mutationFn: ({ id, input }: { id: string | null; input: EnvironmentInput }) => (id ? api.saveEnvironment(id, input) : api.createEnvironment(input)),
    meta: { feedback: { success: existing ? "agents.feedback.environmentSaved" : "agents.feedback.environmentCreated", error: "inline" } },
  });
}

/** 删除环境。失败原因（包括在用的使用方）显示在确认弹窗中。 */
export function useDeleteEnvironment() {
  const api = useFusionAgentsApi();
  return useMutation({ mutationFn: (id: string) => api.deleteEnvironment(id), meta: { feedback: { success: "agents.feedback.environmentDeleted", error: "inline" } } });
}
