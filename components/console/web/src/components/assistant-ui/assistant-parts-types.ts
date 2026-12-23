import type { ReactNode } from "react";
import type { GenerativeUiDiagnostic } from "./generative-ui/contract";
import type { ToolCardRegistry } from "./tool-cards";

export type AssistantPartKind = "text" | "tool-call" | "data" | "generative-ui";

export const ASSISTANT_PART_KINDS: readonly AssistantPartKind[] = ["text", "tool-call", "data", "generative-ui"];

export type AssistantTextPartView = { text: string; messageId: string; partIndex: number };

export type AssistantDataPartView = { name: string; data: unknown; messageId: string; partIndex: number };

type AssistantToolDetailContext = {
  toolCallId: string;
  toolName: string;
  messageId: string;
  partIndex: number;
  args: unknown;
  result: unknown;
};

export type AssistantArtifactContext = {
  messageId: string;
  partIndex: number;
  partId?: string;
  kind: "data" | "generative-ui";
};

/**
 * 集中式消息 Part 渲染入口配置。
 *
 * 既有五入口只把宿主 item 交给调用方 renderer，assistant-ui 不会自动渲染原生
 * Part；是否把某类 Part 交给本组件由 `hostCovers` 显式声明，默认全部由宿主
 * renderer 负责。
 */
export type AssistantPartsConfig = {
  /** 宿主 renderer 已负责的 Part 类型；未列出的类型才由原生 Part 渲染。 */
  hostCovers?: readonly AssistantPartKind[];
  text?: (part: AssistantTextPartView) => ReactNode;
  tools?: ToolCardRegistry;
  /** 宿主为工具卡补充的只读详情（例如「加载完整输出」）；不注册任何执行动作。 */
  toolDetail?: (context: AssistantToolDetailContext) => ReactNode;
  data?: {
    byName?: Record<string, (part: AssistantDataPartView) => ReactNode>;
    fallback?: (part: AssistantDataPartView) => ReactNode;
  };
  generativeUI?: {
    /** 宿主绑定的 scope 身份；不从 spec 或消息正文读取。 */
    source: { scopeKey: string; workspaceId: string; conversationId?: string; turnId?: string };
    /** 由宿主给出的内容版本；Envelope 通道必须提供，否则拒绝挂载。 */
    contentRevision?: (context: AssistantArtifactContext) => number | undefined;
    /** 承载版本化 Envelope 的 data Part 名称。 */
    envelopePartName?: string;
    onDiagnostic?: (diagnostic: GenerativeUiDiagnostic) => void;
  };
};
