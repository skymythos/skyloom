import type { AssistantPageContext } from "./assistant-page-context";
import type { AssistantFeature, ChatConversationDetail, ChatDesignSession } from "./types";

export type AssistantMessageContext = {
  title: string;
  feature: AssistantFeature;
  page?: AssistantPageContext;
  designSession?: Omit<ChatDesignSession, "id">;
  /** 字段协作请求随消息冻结；仅提供创作上下文，不授予资源写权限。 */
  authoring?: { requestId: string; instruction: string };
  /** 仅供本次提问定位来源；服务端工具仍需重新授权读取，不授予执行动作。 */
  interaction?: { itemId: string; requestVersion: string; sourceKind: string; resourceId: string };
};

const start = '\n\n<fusion-assistant-page-context version="1">\n';
const end = "\n</fusion-assistant-page-context>";
const features: AssistantFeature[] = ["agentbot", "workflow", "cowork", "knowledge", "marketplace", "workspace", "settings"];

/**
 * 将发送时的页面语境冻结在既有用户消息中，随历史、幂等和排队一起持久化。
 * 页面信息只是客户端语境，不能授予资源权限；设计能力仍由独立 designSession 参数授权。
 * 输入“检查这个任务”及任务 A 的目录 → 问题 + A 的 JSON 快照；取消关联 → 明确无当前页面。
 */
export function withAssistantMessageContext(text: string, context?: AssistantMessageContext): string {
  if (!context) return text + start + JSON.stringify({ association: "none" }) + end;
  // 兼容旧嵌入入口；新全局入口始终带完整页面目录。
  if (!context.page) return `我正在「${context.title}」页面。${text}`;
  return text + start + JSON.stringify({ title: context.title, feature: context.feature, page: context.page, ...(context.interaction ? { interaction: context.interaction } : {}), ...(context.authoring ? { authoring: context.authoring } : {}) }) + end;
}

/** 只解析我们定义的尾部快照；普通用户文本、截断或格式错误均原样保留。 */
export function readAssistantMessageContext(text: string): { body: string; context?: AssistantMessageContext } | undefined {
  const offset = text.lastIndexOf(start);
  if (offset < 0 || !text.endsWith(end)) return undefined;
  try {
    const value = JSON.parse(text.slice(offset + start.length, -end.length));
    if (value?.association === "none" && Object.keys(value).length === 1) return { body: text.slice(0, offset) };
    if (!value || typeof value.title !== "string" || !features.includes(value.feature) || !validPage(value.page)) return undefined;
    const interaction = value.interaction;
    if (interaction && (typeof interaction.itemId !== "string" || typeof interaction.requestVersion !== "string" || typeof interaction.sourceKind !== "string" || typeof interaction.resourceId !== "string")) return undefined;
    const authoring = value.authoring;
    if (authoring && (typeof authoring.requestId !== "string" || typeof authoring.instruction !== "string")) return undefined;
    return { body: text.slice(0, offset), context: { title: value.title, feature: value.feature, page: value.page, ...(interaction ? { interaction } : {}), ...(authoring ? { authoring } : {}) } };
  } catch {
    return undefined;
  }
}

/** 重试沿用原用户消息；通过轮次的 messageId 读取发送时冻结的上下文。 */
export function assistantTurnContext(detail: ChatConversationDetail | undefined, turnId: string): AssistantMessageContext | undefined {
  const turn = detail?.turns?.find(item => item.id === turnId);
  const message = turn && detail?.messages.find(item => item.id === turn.messageId && item.role === "user");
  return message ? readAssistantMessageContext(message.text)?.context : undefined;
}

function validPage(value: unknown): value is AssistantPageContext {
  if (!value || typeof value !== "object") return false;
  const page = value as Record<string, unknown>;
  return typeof page.pageId === "string" && typeof page.title === "string" && typeof page.description === "string"
    && features.includes(page.feature as AssistantFeature)
    && Array.isArray(page.help) && page.help.every(item => typeof item === "string")
    && Array.isArray(page.suggestions) && page.suggestions.every(item => typeof item === "string")
    && Array.isArray(page.resources) && page.resources.every(item => item && typeof item.kind === "string" && typeof item.id === "string")
    && Array.isArray(page.links) && page.links.every(item => item && typeof item.label === "string" && typeof item.path === "string")
    && !!page.view && typeof page.view === "object" && !Array.isArray(page.view) && Object.values(page.view).every(item => typeof item === "string");
}

export function visibleAssistantMessage(text: string): string {
  return readAssistantMessageContext(text)?.body ?? text;
}

/** 编辑已排队的问题时只换正文，不把此刻页面 B 的语境覆盖到已接收的页面 A 请求上。 */
export function replaceAssistantMessageBody(original: string, body: string): string {
  const saved = readAssistantMessageContext(original);
  return saved ? withAssistantMessageContext(body, saved.context) : body;
}
