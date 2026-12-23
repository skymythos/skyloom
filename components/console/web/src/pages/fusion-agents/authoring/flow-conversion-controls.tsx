import { useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "../../../components/ui/alert";
import { Button } from "../../../components/ui/button";
import { Dialog } from "../../../components/ui/dialog";
import { Input } from "../../../components/ui/input";
import { useI18n } from "../../../components/use-i18n";
import { useFusionAgentsApi } from "../../../lib/fusion-agents/api-context";
import type { FlowDefinition } from "../../../lib/fusion-agents/contract";
import { describeError } from "../../../lib/query-feedback";
import { createRequestId } from "../../../lib/request-id";

function FlowVersionList({ flow, reviewNodes = [] }: { flow: FlowDefinition; reviewNodes?: readonly string[] }) {
  const { t } = useI18n();
  return (
    <ul className="grid gap-2 text-sm">
      {flow.steps.map((step) => (
        <li key={step.id} className="flex flex-wrap gap-2">
          <span>{step.name}</span>
          <span className="text-muted-foreground">
            {step.managedAgentRef ? t("automation.managedAgent.versionLabel", {
              name: step.agentName ?? step.managedAgentRef.agentId, version: step.managedAgentRef.version,
            }) : step.agentName ?? step.agentRef?.employeeId ?? step.agentRef?.assetId ?? step.model}
          </span>
          {reviewNodes.includes(step.id) && <span className="text-xs text-warning">{t("automation.managedAgent.conversionReview")}</span>}
        </li>
      ))}
    </ul>
  );
}

export function FlowConversionControls({ flow, busy, dirty, onConvert, onRestored }: {
  flow: FlowDefinition;
  busy: boolean;
  dirty: boolean;
  onConvert: (candidate: FlowDefinition) => Promise<FlowDefinition>;
  onRestored: () => void;
}) {
  const { t } = useI18n();
  const api = useFusionAgentsApi();
  const [mode, setMode] = useState<"conversion" | "restore" | "restoreDraft">();
  const [desiredRevision, setDesiredRevision] = useState("");
  const [target, setTarget] = useState<{ revision: number; idempotencyKey: string }>();
  const legacy = flow.authoringVersion !== 2;
  const current = flow.publishedRevision ?? 0;
  const restoringDraft = mode === "restoreDraft";
  const maxRevision = restoringDraft ? flow.draftRevision - 1 : current - 1;
  const conversion = useQuery({
    queryKey: ["automation-conversion-preview", flow.workspaceId, flow.id, flow.draftRevision],
    queryFn: () => api.getConversionPreview(flow.id),
    enabled: mode === "conversion",
    retry: false,
  });
  const history = useQuery({
    queryKey: ["automation-restore-preview", flow.workspaceId, flow.id, mode, target?.revision],
    queryFn: async () => restoringDraft ? (await api.getConversionPreview(flow.id, target?.revision)).candidate : api.getFlow(flow.id, target?.revision),
    enabled: (mode === "restore" || restoringDraft) && !!target,
    retry: false,
  });
  const applyConversion = useMutation({
    mutationFn: onConvert,
    meta: { feedback: { error: "inline", success: "automation.managedAgent.converted" } },
    onSuccess: () => setMode(undefined),
  });
  const restore = useMutation({
    mutationFn: ({ revision, idempotencyKey }: NonNullable<typeof target>) =>
      restoringDraft ? api.restoreFlowDraft(flow, revision, idempotencyKey)
        : api.restoreFlowRevision(flow.id, revision, flow.draftRevision, idempotencyKey),
    meta: { feedback: { error: "inline", success: restoringDraft ? "automation.managedAgent.draftRestored" : "automation.managedAgent.restored" } },
    onSuccess: () => { setMode(undefined); onRestored(); },
  });
  const close = () => {
    setMode(undefined);
    setDesiredRevision("");
    setTarget(undefined);
    restore.reset();
    applyConversion.reset();
  };
  const revision = Number(desiredRevision);
  const blockedReason = conversion.data?.activationBlockedReason;
  const error = mode === "conversion" ? applyConversion.error ?? conversion.error : restore.error ?? history.error;

  return <>
    {legacy && <Alert variant="warning">
      <AlertTitle>{t("automation.managedAgent.legacy")}</AlertTitle>
      <AlertDescription>{t("automation.managedAgent.legacyHint")}</AlertDescription>
      <AlertAction><Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => setMode("conversion")}>{t("automation.managedAgent.convert")}</Button></AlertAction>
    </Alert>}
    {!legacy && flow.draftRevision > 1 && <div className="flex w-fit flex-wrap gap-2">
      {current > 1 && <Button type="button" variant="outline" size="sm" disabled={busy || dirty} onClick={() => setMode("restore")}>
        {t("automation.managedAgent.restoreRevision")}
      </Button>}
      <Button type="button" variant="outline" size="sm" disabled={busy || dirty} onClick={() => setMode("restoreDraft")}>
        {t("automation.managedAgent.restoreDraft")}
      </Button>
    </div>}
    {mode && (
      <Dialog open title={t(mode === "conversion" ? "automation.managedAgent.convertTitle" : restoringDraft ? "automation.managedAgent.restoreDraft" : "automation.managedAgent.restoreRevision")}
        description={t(mode === "conversion" ? "automation.managedAgent.convertDescription" : restoringDraft ? "automation.managedAgent.restoreDraftDescription" : "automation.managedAgent.restoreDescription")}
        closeDisabled={restore.isPending || applyConversion.isPending} busy={restore.isPending || applyConversion.isPending} onClose={close}
        footer={<>
          <Button type="button" variant="outline" disabled={restore.isPending || applyConversion.isPending} onClick={close}>{t("agents.action.cancel")}</Button>
          {mode === "conversion" ? (
            <Button type="button" disabled={conversion.isFetching || !conversion.data || !!blockedReason || applyConversion.isPending}
              onClick={() => { if (conversion.data) applyConversion.mutate(conversion.data.candidate); }}>{t("automation.managedAgent.convertApply")}</Button>
          ) : (
            <Button type="button" disabled={restore.isPending || !history.isSuccess || !target || desiredRevision !== String(target.revision)}
              onClick={() => { if (target) restore.mutate(target); }}>{t(restoringDraft ? "automation.managedAgent.restoreDraftConfirm" : "automation.managedAgent.restoreConfirm")}</Button>
          )}
        </>}>
        <div className="grid gap-3">
          {mode === "conversion" && conversion.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
          {mode === "conversion" && conversion.data && <FlowVersionList flow={conversion.data.source} reviewNodes={conversion.data.reviewNodes} />}
          {blockedReason && <p role="alert" className="text-xs text-warning">{t(blockedReason.includes("executor") ? "automation.managedAgent.executorRequired" : "automation.managedAgent.legacyTrigger")}</p>}
          {(mode === "restore" || restoringDraft) && <>
            <div className="flex items-center gap-2">
              <Input type="number" min={1} max={maxRevision} aria-label={t("automation.managedAgent.revisionNumber")} value={desiredRevision}
                onChange={(event) => setDesiredRevision(event.target.value)} />
              <Button type="button" variant="outline" disabled={!Number.isSafeInteger(revision) || revision < 1 || revision > maxRevision || restore.isPending}
                onClick={() => setTarget({ revision, idempotencyKey: createRequestId() })}>{t("automation.managedAgent.previewRevision")}</Button>
            </div>
            {history.isFetching && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
            {history.data && target && desiredRevision === String(target.revision) && <FlowVersionList flow={history.data} />}
          </>}
          {error && <div role="alert" className="flex items-center gap-2 text-xs text-destructive">
            {describeError(error, { t }).message}
            {!restore.isError && !applyConversion.isError && <Button type="button" variant="outline" size="sm" onClick={() => void (mode === "conversion" ? conversion.refetch() : history.refetch())}>{t("common.retry")}</Button>}
          </div>}
        </div>
      </Dialog>
    )}
  </>;
}
