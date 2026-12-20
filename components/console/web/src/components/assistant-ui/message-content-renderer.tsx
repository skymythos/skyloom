import { Fragment, memo, type ReactNode } from "react";
import { chatContentParts, type ChatContentPart } from "../../lib/chat-message-content";
import type { UiArtifactSource } from "./generative-ui/contract";
import { DeferredGenerativeUiArtifact, DeferredGenerativeUiFallback } from "./generative-ui/part-loader";

type MessageContentRendererProps = {
  content?: readonly ChatContentPart[];
  text: string;
  source: UiArtifactSource;
  contentRevision?: number;
  renderText: (text: string) => ReactNode;
};

function areSourcesEqual(previous: UiArtifactSource, next: UiArtifactSource) {
  return previous === next || (
    previous.workspaceId === next.workspaceId
    && previous.conversationId === next.conversationId
    && previous.scopeKey === next.scopeKey
    && previous.messageId === next.messageId
    && previous.turnId === next.turnId
    && previous.toolCallId === next.toolCallId
  );
}

/** 在消息正文内按服务端顺序展示内容，身份与版本由消息宿主绑定。 */
export const MessageContentRenderer = memo(function MessageContentRenderer({ content, text, source, contentRevision, renderText }: MessageContentRendererProps) {
  return <>{chatContentParts(content, text).map((part, index) => {
    if (part.type === "text") return <Fragment key={`text:${part.id ?? index}`}>{renderText(part.text)}</Fragment>;
    if (part.type === "unsupported") return <DeferredGenerativeUiFallback key={`unsupported:${index}`} code="invalid_candidate" />;
    if (part.format !== "fusion.ui/1") return <DeferredGenerativeUiFallback key={`ui:${part.id}`} code="unsupported_schema" artifactId={part.id} />;
    return <DeferredGenerativeUiArtifact key={`ui:${part.id}`} candidate={part.candidate} mode="persisted" binding={{
      artifactId: part.id,
      source: { ...source, ...(part.toolCallId ? { toolCallId: part.toolCallId } : {}) },
      contentRevision: part.revision ?? contentRevision,
    }} />;
  })}</>;
}, (previous, next) => (
  previous.text === next.text
  && previous.contentRevision === next.contentRevision
  && previous.content === next.content
  && previous.renderText === next.renderText
  && areSourcesEqual(previous.source, next.source)
));
