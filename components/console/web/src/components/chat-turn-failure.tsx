import { CircleAlert } from "lucide-react";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";
import type { Translator } from "../lib/i18n";
import { readFrame } from "./agent-acp-frames";
import { ChatMessageActions, turnPresentation } from "./chat-message-presentation";
import { Disclosure } from "./ui/disclosure";
import { useI18n } from "./use-i18n";

function hasACPFailureNotice(events: ChatConversationEvent[] | undefined, turnId: string): boolean {
  return Boolean(events?.some((event) => event.turnId === turnId && event.type === "agent.acp" && readFrame(event.data)?.kind === "failed"));
}

export function ChatTurnFailure({ turn, events, showToolArguments = false }: {
  turn?: ChatConversationTurn; events?: ChatConversationEvent[]; showToolArguments?: boolean;
}) {
  const { t } = useI18n();
  if (turn?.status !== "failed") return null;
  if (turn.failureCode === "permission_denied") {
    if (hasACPFailureNotice(events, turn.id)) return null;
    return <p data-slot="chat-turn-permission-denied" role="status" className="mt-2 text-xs text-muted-foreground">{t("chat.agentAcpTimeline.permissionRequestWasNotApproved")}</p>;
  }
  if (turn.failureCode === "permission_interrupted") {
    if (hasACPFailureNotice(events, turn.id)) return null;
    return <p data-slot="chat-turn-permission-interrupted" role="status" className="mt-2 text-xs text-muted-foreground">{t("chat.agentAcpTimeline.permissionWaitingAfterSleep")}</p>;
  }
  const presentation = turnPresentation(events, turn.id);
  const failure = presentation.toolArgumentFailure;
  const specificReason = specificFailureReason(presentation.failureMessage, turn.failureMessage);
  return <div data-slot="chat-turn-failure" className="mt-3 min-w-0 rounded-xl bg-surface-subtle text-sm text-foreground">
    <p role="alert" className="flex items-start gap-2 rounded-t-xl bg-destructive-soft px-3 py-3 leading-relaxed">
      <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-destructive" />
      <span className="min-w-0 wrap-anywhere">{t("chat.workspaceChatPage.agentFailedToExecuteThisTurn", { value1: failureStageLabel(presentation.failureStage, t), value2: turn.failureCode || "runtime_failed" })}</span>
    </p>
    {specificReason && <p data-slot="chat-turn-failure-reason" className="px-3 pt-2 pb-1 text-xs leading-relaxed text-foreground/90 whitespace-pre-wrap wrap-anywhere">{specificReason}</p>}
    <Disclosure key={turn.id} title={t("chat.workspaceChatPage.failureDetails")} className="rounded-t-none border-0 bg-transparent">
      <div className="min-w-0 space-y-3">
        <div role="region" tabIndex={0} aria-label={t("chat.workspaceChatPage.reasonForFailure")} className="max-h-64 min-w-0 overflow-auto whitespace-pre-wrap text-sm leading-relaxed wrap-anywhere focus-visible:outline-2 focus-visible:outline-ring">
          {failureReasonMessage(presentation.failureMessage, turn.failureMessage, t)}
        </div>
        <dl className="grid min-w-0 gap-x-3 gap-y-2 border-t border-border pt-3 text-xs grid-cols-[auto_minmax(0,1fr)]">
          {presentation.failureReason && <><dt className="text-muted-foreground">{t("chat.workspaceChatPage.causeClassification")}</dt><dd className="min-w-0 wrap-anywhere font-mono">{presentation.failureReason}</dd></>}
          {presentation.failureStatusCode !== undefined && <><dt className="text-muted-foreground">{t("chat.workspaceChatPage.httpStatus")}</dt><dd className="font-mono">{presentation.failureStatusCode}</dd></>}
          {presentation.failureTransportCode && <><dt className="text-muted-foreground">{t("chat.workspaceChatPage.transtaskStatus")}</dt><dd className="min-w-0 wrap-anywhere font-mono">{presentation.failureTransportCode}</dd></>}
          {showToolArguments && failure && <>
            <dt className="text-muted-foreground">{t("chat.workspaceChatPage.tools")}</dt><dd className="min-w-0 wrap-anywhere font-mono">{failure.toolName}</dd>
            <dt className="text-muted-foreground">{t("chat.workspaceChatPage.parameterProblem")}</dt><dd>{toolArgumentIssueLabel(failure.issue, t)}</dd>
            <dt className="text-muted-foreground">{t("chat.workspaceChatPage.numberOfParameterBytes")}</dt><dd className="font-mono">{failure.argumentBytes}</dd>
            {failure.issue === "invalid_json" && failure.jsonOffset !== undefined && <><dt className="text-muted-foreground">{t("chat.workspaceChatPage.jsonErrorBytePosition")}</dt><dd className="font-mono">{failure.jsonOffset}</dd></>}
          </>}
          {turn.model && <><dt className="text-muted-foreground">{t("chat.workspaceChatPage.model")}</dt><dd className="min-w-0 wrap-anywhere font-mono">{failureModelLabel(turn.model)}</dd><dt className="text-muted-foreground">{t("chat.workspaceChatPage.modelGateway")}</dt><dd className="min-w-0 break-all font-mono">{turn.model.gatewayId}</dd></>}
          <dt className="text-muted-foreground">{t("chat.workspaceChatPage.turnID")}</dt><dd className="min-w-0 break-all font-mono">{turn.id}</dd>
          {!!presentation.traceIds?.length && <><dt className="text-muted-foreground">{t("chat.workspaceChatPage.traceID")}</dt><dd className="min-w-0 break-all font-mono">{presentation.traceIds.join(" · ")}</dd></>}
        </dl>
        <ChatMessageActions events={events} turnId={turn.id} />
      </div>
    </Disclosure>
  </div>;
}

function failureStageLabel(stage: string | undefined, t: Translator) {
  switch (stage) {
    case "model_request": return t("chat.workspaceChatPage.largeModelRequest");
    case "model_response": return t("chat.workspaceChatPage.largeModelResponse");
    case "runtime_setup": return t("chat.workspaceChatPage.agentOperationPreparationEino");
    case "tool_execution": return t("chat.workspaceChatPage.toolExecution");
    case "runtime_loop": return t("chat.workspaceChatPage.agentExecutionLoopEino");
    case "runtime_transport": return t("chat.workspaceChatPage.controlPlaneCommunicatesWithAssistant");
    default: return t("chat.workspaceChatPage.noErrorsRecorded");
  }
}

function specificFailureReason(presentationMessage: string | undefined, turnMessage: string | undefined): string {
  const message = (presentationMessage || turnMessage)?.trim() ?? "";
  return !message || message === "运行执行失败，请重试。" || message === "Workspace Agent turn failed" ? "" : message;
}

function failureReasonMessage(presentationMessage: string | undefined, turnMessage: string | undefined, t: Translator) {
  return specificFailureReason(presentationMessage, turnMessage) || t("chat.workspaceChatPage.theSpecificReasonWhyTheHistoryRecord");
}

function toolArgumentIssueLabel(issue: "empty" | "too_large" | "invalid_json" | "schema_mismatch", t: Translator) {
  switch (issue) {
    case "empty": return t("chat.workspaceChatPage.argumentsAreEmpty");
    case "too_large": return t("chat.workspaceChatPage.argumentsAreTooLarge");
    case "invalid_json": return t("chat.workspaceChatPage.invalidJSON");
    case "schema_mismatch": return t("chat.workspaceChatPage.argumentsDoNotMatchTheToolSchema");
  }
}

function failureModelLabel(model: NonNullable<ChatConversationTurn["model"]>) {
  return model.modelId && model.modelId !== model.logicalModel
    ? `${model.logicalModel} / ${model.modelId}`
    : model.logicalModel;
}
