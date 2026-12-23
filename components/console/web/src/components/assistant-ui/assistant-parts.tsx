import { useAuiState } from "@assistant-ui/react";
import { Fragment, type ReactNode } from "react";
import { GenerativeUiArtifact } from "./generative-ui";
import { resolveToolCard, toolCallStatus } from "./tool-cards";
import {
  ASSISTANT_PART_KINDS,
  type AssistantArtifactContext,
  type AssistantDataPartView,
  type AssistantPartsConfig,
  type AssistantTextPartView,
} from "./assistant-parts-types";

/**
 * 原生 Part 渲染入口。只读取 assistant-ui 投影出的消息 Part，不解析业务事件。
 * 同一工具结果按 toolCallId 去重；同一 artifact 按宿主 artifactId 去重。
 */
export function AssistantParts({ hostCovers = ASSISTANT_PART_KINDS, text, tools, toolDetail, data, generativeUI }: AssistantPartsConfig) {
  const messageId = useAuiState((state) => state.message.id);
  const messageStatusType = useAuiState((state) => state.message.status?.type);
  const content = useAuiState((state) => state.message.content);
  const covered = new Set(hostCovers);
  const nodes: ReactNode[] = [];
  const seenToolCalls = new Set<string>();
  const seenArtifacts = new Set<string>();

  const renderArtifact = (context: AssistantArtifactContext, candidate: unknown, partId: string | undefined, mode: "native" | "envelope") => {
    if (!generativeUI) return;
    const artifactId = partId && partId.trim().length > 0
      ? partId
      : `${messageId}:${mode === "envelope" ? "ui" : "genui"}:${context.partIndex}`;
    if (seenArtifacts.has(artifactId)) return;
    seenArtifacts.add(artifactId);
    const contentRevision = generativeUI.contentRevision?.({ ...context, partId });
    nodes.push(
      <GenerativeUiArtifact
        key={artifactId}
        candidate={candidate}
        mode={mode}
        binding={{
          artifactId,
          source: { ...generativeUI.source, messageId },
          ...(contentRevision !== undefined ? { contentRevision } : {}),
        }}
        onDiagnostic={generativeUI.onDiagnostic}
      />,
    );
  };

  content.forEach((part, partIndex) => {
    if (part.type === "text") {
      if (covered.has("text")) return;
      const view: AssistantTextPartView = { text: part.text, messageId, partIndex };
      nodes.push(
        <Fragment key={`text:${partIndex}`}>
          {text ? text(view) : <div className="whitespace-pre-wrap break-words text-sm leading-6 [overflow-wrap:anywhere]">{part.text}</div>}
        </Fragment>,
      );
      return;
    }
    if (part.type === "tool-call") {
      if (covered.has("tool-call")) return;
      // 同一 toolCallId 重复到达（重放/重复事件）只挂载一次卡片。
      if (seenToolCalls.has(part.toolCallId)) return;
      seenToolCalls.add(part.toolCallId);
      const Card = resolveToolCard(tools, part.toolName);
      nodes.push(
        <Card
          key={`tool:${part.toolCallId}`}
          toolCallId={part.toolCallId}
          toolName={part.toolName}
          args={part.args}
          result={part.result}
          status={toolCallStatus(part, messageStatusType)}
          messageId={messageId}
          detail={toolDetail?.({ toolCallId: part.toolCallId, toolName: part.toolName, messageId, partIndex, args: part.args, result: part.result })}
        />,
      );
      return;
    }
    if (part.type === "data") {
      if (covered.has("data")) return;
      const view: AssistantDataPartView = { name: part.name, data: part.data, messageId, partIndex };
      const envelopeName = generativeUI?.envelopePartName ?? "fusion.ui";
      if (generativeUI && part.name === envelopeName) {
        renderArtifact({ messageId, partIndex, partId: part.id, kind: "data" }, part.data, part.id, "envelope");
        return;
      }
      const renderer = data?.byName?.[part.name] ?? data?.fallback;
      if (renderer) {
        nodes.push(<Fragment key={`data:${partIndex}`}>{renderer(view)}</Fragment>);
      }
      return;
    }
    if (part.type === "generative-ui") {
      if (covered.has("generative-ui")) return;
      renderArtifact({ messageId, partIndex, partId: part.id, kind: "generative-ui" }, { spec: part.spec }, part.id, "native");
    }
  });

  return nodes.length > 0 ? <>{nodes}</> : null;
}
