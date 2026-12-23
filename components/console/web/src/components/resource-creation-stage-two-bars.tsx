import { AlertTriangle, ExternalLink } from "lucide-react";
import { Link } from "react-router-dom";
import type { PlatformResourceDraft, PlatformResourceKind } from "../lib/platform-resource-draft";
import { resourceKindNames } from "./platform-resource-workspace";
import type { PlatformResourceController } from "./use-platform-resource-drafts";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";

function statusLabelKey(status: PlatformResourceDraft["status"]) {
  if (status === "complete") return "resourceCreation.statusConfirmed" as const;
  if (status === "receipt_pending") return "resourceCreation.statusReceiptPending" as const;
  return "resourceCreation.statusPending" as const;
}

export function LinkedResourceDraftsBar({
  primaryKind,
  primaryTitle,
  primaryDraft,
  childDrafts,
  selectedDraftId,
  onSelectDraft,
}: {
  primaryKind: PlatformResourceKind;
  primaryTitle?: string;
  primaryDraft?: PlatformResourceDraft;
  childDrafts: PlatformResourceDraft[];
  selectedDraftId: string;
  onSelectDraft: (draftId: string) => void;
}) {
  const { t } = useI18n();
  if (!childDrafts.length) return null;

  return (
    <nav aria-label={t("resourceCreation.linkedDraftsLabel")} className="mb-4 min-w-0">
      <Tabs value={selectedDraftId} onValueChange={onSelectDraft}>
        <TabsList variant="segmented" className="w-fit max-w-full flex-wrap">
          <TabsTrigger value="primary" className="gap-1.5 text-xs">
            <span className="truncate">{primaryTitle || t("resourceCreation.primaryDraftTab", { kind: resourceKindNames[primaryKind] })}</span>
            {primaryDraft && <Badge tone="muted">{t(statusLabelKey(primaryDraft.status))}</Badge>}
          </TabsTrigger>
          {childDrafts.map((draft) => (
            <TabsTrigger key={draft.draftId} value={draft.draftId} className="gap-1.5 text-xs">
              <span className="truncate">{draft.summary || t("resourceCreation.childDraftTab", { kind: resourceKindNames[draft.resourceKind] })}</span>
              <Badge tone="muted">{t(statusLabelKey(draft.status))}</Badge>
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>
    </nav>
  );
}

export function ResourceCandidateReviewBanner({
  currentContent,
  candidateContent,
  disabled,
  onAdopt,
  onKeep,
}: {
  currentContent: string;
  candidateContent: string;
  disabled?: boolean;
  onAdopt: () => void;
  onKeep: () => void;
}) {
  const { t } = useI18n();
  return (
    <section
      role="status"
      aria-label={t("resourceCreation.conflictTitle")}
      className="mb-4 grid min-w-0 gap-3 rounded-xl border border-border bg-surface-subtle p-4"
    >
      <div className="flex items-start gap-2.5">
        <AlertTriangle className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <div className="min-w-0 flex-1 space-y-1">
          <p className="text-sm font-medium text-foreground">{t("resourceCreation.conflictTitle")}</p>
          <p className="text-xs leading-5 text-muted-foreground">{t("resourceCreation.conflictDescription")}</p>
        </div>
      </div>
      <details className="min-w-0">
        <summary className="cursor-pointer text-xs font-medium text-foreground">{t("resourceCreation.compareDiff")}</summary>
        <div className="mt-3 grid gap-3 @min-[640px]/page:grid-cols-2">
          <div className="grid min-w-0 gap-1">
            <span className="text-xs font-medium text-muted-foreground">{t("resourceCreation.currentManualDraft")}</span>
            <pre className="max-h-56 overflow-auto rounded-lg border border-border bg-surface-raised p-3 font-mono text-xs leading-5 whitespace-pre-wrap break-words">{currentContent}</pre>
          </div>
          <div className="grid min-w-0 gap-1">
            <span className="text-xs font-medium text-muted-foreground">{t("resourceCreation.newAssistantCandidate")}</span>
            <pre className="max-h-56 overflow-auto rounded-lg border border-border bg-surface-raised p-3 font-mono text-xs leading-5 whitespace-pre-wrap break-words">{candidateContent}</pre>
          </div>
        </div>
      </details>
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="sm" variant="outline" disabled={disabled} onClick={onKeep}>
          {t("resourceCreation.keepManual")}
        </Button>
        <Button type="button" size="sm" disabled={disabled} onClick={onAdopt}>
          {t("resourceCreation.adoptCandidate")}
        </Button>
      </div>
    </section>
  );
}

const safeResourceLink = (link: string | undefined, workspaceId: string) =>
  link?.startsWith(`/w/${encodeURIComponent(workspaceId)}/`) && !/[\\\r\n]/.test(link) ? link : undefined;

export function ResourceProposalSummaryCards({
  controller,
  workspaceId,
  onSelectDraft,
}: {
  controller: PlatformResourceController;
  workspaceId: string;
  onSelectDraft: (draft: PlatformResourceDraft) => void;
}) {
  const { t } = useI18n();
  if (!controller.drafts.length) return null;

  return (
    <section
      aria-label={t("resourceCreation.summaryRegionLabel")}
      className="grid max-h-48 min-w-0 shrink-0 grid-cols-1 gap-2 overflow-x-hidden overflow-y-auto overscroll-contain border-b border-border bg-surface-subtle px-4 py-3"
    >
      {controller.drafts.map((draft) => {
        const href = draft.status === "complete" ? safeResourceLink(draft.result?.link, workspaceId) : undefined;
        return (
          <article
            key={draft.draftId}
            data-resource-proposal={draft.draftId}
            className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-raised px-3 py-2"
          >
            <div className="min-w-0 flex-1">
              <div className="flex min-w-0 items-center gap-2">
                <strong className="truncate text-xs font-medium text-foreground">{draft.summary || resourceKindNames[draft.resourceKind]}</strong>
                <span className="shrink-0 text-xs text-muted-foreground">{resourceKindNames[draft.resourceKind]}</span>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-2">
              <Badge tone="muted">{t(statusLabelKey(draft.status))}</Badge>
              {href ? (
                <Button type="button" size="xs" variant="outline" asChild>
                  <Link to={href}>
                    {t("resourceCreation.openConfirmed")}
                    <ExternalLink className="size-3" aria-hidden="true" />
                  </Link>
                </Button>
              ) : draft.status === "receipt_pending" ? (
                <Button type="button" size="xs" disabled={controller.busy.includes(draft.draftId)} onClick={() => controller.retryReceipt(draft)}>
                  {t("chat.resource.retryReceipt")}
                </Button>
              ) : (
                <Button type="button" size="xs" variant="outline" onClick={() => onSelectDraft(draft)}>
                  {t("resourceCreation.viewDraft")}
                </Button>
              )}
            </div>
          </article>
        );
      })}
    </section>
  );
}
