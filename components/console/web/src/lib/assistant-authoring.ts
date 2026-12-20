import type { AuthoringTask } from "../components/assistant-authoring-context";
import type { Translator } from "./i18n";
import type { ChatConversationDetail } from "./types";

/** 截断超长调试上下文，保留头尾与双花括号变量语义。 */
function truncateText(text: string, maxChars: number): string {
  return text.length <= maxChars ? text : `${text.slice(0, maxChars)}…`;
}

/** 字段值作为数据引用；不读取邻接 DOM、凭据或其他未保存字段。 */
export function authoringPrompt(task: AuthoringTask, t: Translator): string {
  const trial = task.trialContext;
  const inputsJson = trial ? truncateText(JSON.stringify(trial.inputs ?? {}), 2000) : "";
  const outputJson = trial ? JSON.stringify(truncateText(trial.output ?? "", 4000)) : "";
  return [
    t("authoring.request", { field: task.label }),
    t(`authoring.purpose.${task.purpose}`),
    t("authoring.rules"),
    task.maxLength === undefined ? "" : t("authoring.limit", { count: task.maxLength }),
    task.maxCharacters === undefined ? "" : t("authoring.characterLimit", { count: task.maxCharacters }),
    t("authoring.source", { value: JSON.stringify(task.value) }),
    trial ? t("authoring.trialContext", { status: trial.status, inputs: inputsJson, output: outputJson }) : "",
    trial?.feedback?.trim() ? t("authoring.trialFeedback", { feedback: JSON.stringify(trial.feedback.trim()) }) : "",
    t("authoring.responseFormat"),
  ].filter(Boolean).join("\n\n");
}

/** 只接受最新成功轮次的明确候选；提问、错误或仍在流式生成的文本不可回填。 */
export function authoringCandidate(detail?: ChatConversationDetail, options?: { allowPreamble?: boolean }): string | undefined {
  const turn = detail?.turns?.at(-1);
  if (!turn || turn.status !== "succeeded") return undefined;
  const message = detail?.messages.filter(item => item.role === "assistant" && item.turnId === turn.id).at(-1);
  return message ? authoringDraftText(message.text, options) : undefined;
}

/** 展示候选正文，协议围栏仅保留在持久消息中。 */
export function authoringDraftText(text: string, options?: { allowPreamble?: boolean }): string | undefined {
  const all = text.trim().split(/\r?\n/);
  const start = options?.allowPreamble ? all.findIndex(line => /^`{3,}fusion-field-draft$/.test(line)) : 0;
  if (start < 0 || all.slice(0, start).some(line => /^\s*`{3,}/.test(line))) return undefined;
  const lines = all.slice(start);
  const fence = lines?.[0].match(/^(`{3,})fusion-field-draft$/)?.[1];
  if (!lines || !fence || lines.at(-1) !== fence) return undefined;
  const body = lines.slice(1, -1);
  if (body.some(line => /^`+$/.test(line.trim()) && line.trim().length >= fence.length)) return undefined;
  return body.join("\n").trim() || undefined;
}
