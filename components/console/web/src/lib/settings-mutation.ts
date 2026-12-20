import { type DefaultError, type UseMutationOptions } from "@tanstack/react-query";
import { useConsoleStateMutation } from "../components/console-state-provider";
import type { MutationFeedback } from "./query-feedback";

/** 配置保存默认提供成功与失败通知；已有原位错误的表单显式选择 inline。 */
export function useSettingsMutation<TData = unknown, TError = DefaultError, TVariables = void, TOnMutateResult = unknown>(
  options: UseMutationOptions<TData, TError, TVariables, TOnMutateResult>,
) {
  const feedback: MutationFeedback = { success: "feedback.settingsSaved", error: "toast", ...options.meta?.feedback };
  return useConsoleStateMutation({ ...options, meta: { ...options.meta, feedback } });
}
