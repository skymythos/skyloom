import type { MessageKey, MessageValues, Translator } from "../i18n";
import { formatTranslatedError } from "../i18n-errors";

/** 反馈保存消息键和原始错误，语言切换不会改写草稿或重启请求。 */
export type WorkflowFeedback = string | {
  key: MessageKey;
  values?: MessageValues;
  failure?: { cause: unknown };
};

export function workflowMessage(key: MessageKey, values?: MessageValues): WorkflowFeedback {
  return { key, values };
}

export function workflowFailure(cause: unknown, key: MessageKey): WorkflowFeedback {
  return { key, failure: { cause } };
}

export function formatWorkflowFeedback(t: Translator, feedback: WorkflowFeedback | undefined): string {
  if (!feedback) return "";
  if (typeof feedback === "string") return feedback;
  return feedback.failure
    ? formatTranslatedError(t, feedback.failure.cause, feedback.key)
    : t(feedback.key, feedback.values);
}
