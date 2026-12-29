import { activeEdition } from "../../edition";import { MemoryEntryActions } from "../memory-entry-actions";
import { CursorPagination, useCursorPagination } from "../cursor-pagination";
import { MemoryEntryCard } from "../memory-entry-card";import { localizeColleague } from "../../lib/i18n/chat-colleague-projection";
import { useI18n } from "../use-i18n";
import { fallbackTranslator, type Translator } from "../../lib/i18n";
import { LocalizedError } from "../../lib/i18n-errors";
import { createRequestId } from "../../lib/request-id";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { ApiClientError } from "../../api/errors";
import { EmployeeAvatarPicker } from "./employee-avatar-picker";
import { EmployeeImAvatarDialog } from "./avatar/studio";
import { employeeAvatarPreset } from "./employee-avatar";
import { EmployeeLifecycleActions } from "./employee-lifecycle-actions";
import { EmployeeIdentityForm } from "./employee-identity-form";
import { EmployeeShareDialog } from "./employee-share-dialog";
import { EmployeeCopyDialog } from "./employee-copy-dialog";
import { EmployeeWorkFeedbackDialog } from "./employee-work-feedback-dialog";
import { ExperienceWorkSources } from "./experience-work-sources";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearchParams } from "react-router-dom";
import { ExternalLink } from "lucide-react";
import { EmployeeAvatar, EmployeeStatusBadge, employeeReadinessReasons } from "./employee-presentation";
import { DropdownMenuItem } from "../ui/dropdown-menu";
import { Badge } from "../ui/badge";
import { PageHeader } from "../product/page";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { Textarea } from "../ui/textarea";
import { Disclosure } from "../ui/disclosure";
import {
  Drawer,
  DrawerContent,
  DrawerTitle,
  DrawerDescription,
  DrawerClose,
} from "../ui/drawer";
import {
  ResourceActionLink,
} from "../resource-actions";
import {
  colleagueFailure,
  colleagueQueryKey,
  type Employee,
  type Experience,
  type ColleagueApi,
  type ColleagueScope,
} from "../../store/colleague-store";

const experienceStatus = (t: Translator = fallbackTranslator): Record<Experience["status"], string> => ({
  effective: t("employee.employeeComponents.active"),
  accumulating: t("employee.employeeComponents.accumulating"),
  counterexample: t("employee.employeeComponents.counterexamplesFound"),
  excluded: t("employee.employeeComponents.excluded"),
});

export function EmployeeHeader({
  employee,
  onStart,
  workspaceId,
  scope,
  api,
}: {
  employee: Employee;
  onStart: () => void;
  workspaceId: string;
  scope: ColleagueScope;
  api: ColleagueApi;
}) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const client = useQueryClient();
  const [identityOpen, setIdentityOpen] = useState(false);
  const [copyOpen, setCopyOpen] = useState(false);
  const [shareOpen, setShareOpen] = useState(false);
  const [params, setParams] = useSearchParams();
  const [workOpen, setWorkOpen] = useState(params.get("panel") === "work");
  useEffect(() => {
    setWorkOpen(params.get("panel") === "work");
  }, [params]);
  employee = localizeColleague(employee, t);
  const editable = employee.kind !== "root" && employee.canTrain === true;
  const canCopy = employee.kind !== "root" && employee.canTrain !== true && Boolean(api.copy);
  const shareBase = useRef<{ employeeId: string; scope: "workspace" | "public"; expectedRevision: number; key: string } | null>(null);
  const share = useSettingsMutation({
    meta: { feedback: { success: "employee.platform.share.success", error: "inline" } },
    mutationFn: async (nextScope: "workspace" | "public") => {
      if (!api.share) throw new Error("share unavailable");
      const previous = shareBase.current;
      if (!previous || previous.employeeId !== employee.id || previous.scope !== nextScope) shareBase.current = { employeeId: employee.id, scope: nextScope, expectedRevision: employee.revision, key: createRequestId() };
      const base = shareBase.current!;
      return api.share({ ...scope, employeeId: employee.id, expectedRevision: base.expectedRevision, scope: nextScope, idempotencyKey: base.key });
    },
    onSuccess: result => {
      shareBase.current = null;
      client.setQueryData(colleagueQueryKey(scope, "employee", employee.id), result.employee);
      void client.invalidateQueries({ queryKey: colleagueQueryKey(scope) });
      void client.invalidateQueries({ queryKey: ["marketplace-assets"] });
      void client.invalidateQueries({ queryKey: ["marketplace-asset", result.assetId] });
      void client.invalidateQueries({ queryKey: ["chat-mention-agents", workspaceId] });
      setShareOpen(false);
    },
    onError: error => {
      if (error instanceof ApiClientError && error.status === 409) {
        shareBase.current = null;
        void client.invalidateQueries({ queryKey: colleagueQueryKey(scope, "employee", employee.id) });
      }
    },
  });
  function openTraining() {
    setWorkOpen(false);
    const next = new URLSearchParams(params);
    next.set("tab", "training");
    next.delete("panel");
    next.delete("view");
    setParams(next);
  }
  return (
    <>
    <PageHeader
      layout="description-below"
      description={employee.responsibility}
      title={<>
        <span className="inline-flex min-w-0 items-center gap-2">
          <EmployeeAvatar employee={employee} />
          <span className="min-w-0 truncate" title={employee.name}>{employee.name}</span>
        </span>
        <Badge tone={employee.kind === "root" ? "inverse" : "muted"}>{employee.kind === "root" ? t("employee.employeeComponents.supervisor") : t("employee.platform.collaborator")}</Badge>
        <EmployeeStatusBadge employee={employee} />
      </>}
      actions={<>
        {employee.kind !== "root" && <Button variant="ghost" onClick={() => setWorkOpen(true)}>{t("employee.platform.work.title")}</Button>}
        {editable && api.share && <Button variant="ghost" onClick={() => { share.reset(); setShareOpen(true); }}>{t("employee.platform.share.title")}</Button>}
        {editable && <Button variant="outline" onClick={() => setIdentityOpen(true)}>{t("employee.platform.header.basicInfo")}</Button>}
        {employee.kind !== "root" && employee.lifecycle === "active" && <Button variant="outline" onClick={() => navigate(`/w/${encodeURIComponent(workspaceId)}/agents/managed/new?employeeId=${encodeURIComponent(employee.id)}`)}>{t("employee.platform.header.deployManaged")}</Button>}
        {canCopy && <Button variant="outline" onClick={() => setCopyOpen(true)}>{t("employee.platform.copy.action")}</Button>}
        <EmployeeManagementActions key={employee.id} employee={employee} scope={scope} api={api} />
        <Button onClick={onStart} disabled={employee.lifecycle !== "active" || employee.status !== "ready"}
          title={employee.lifecycle === "retired" ? t("employee.employeeComponents.deactivatedCanBeRestoredInMoreExisting") : employee.status !== "ready" ? (employee.reasons.length > 0 ? employeeReadinessReasons(employee.reasons, t).join("；") : t("employee.platform.header.startCollabNotReady")) : t("employee.platform.header.startCollabHint")}
        >{t("employee.employeeComponents.startCollaborating")}</Button>
      </>}
      meta={employee.sourceEmployeeId || employee.lifecycle === "retired" || employee.reasons.length > 0 ? <>
        {employee.sourceEmployeeId && <span>{t("employee.platform.copy.source")}</span>}
        {employee.lifecycle === "retired" ? <span>{t("employee.employeeComponents.deactivatedCanBeRestoredInMoreExisting")}</span> : employee.reasons.length > 0 && <span>{employeeReadinessReasons(employee.reasons, t).join("；")}</span>}
      </> : undefined}
    />
    {identityOpen && <Dialog open title={t("employee.platform.header.manageEmployee")} className="w-[min(36rem,calc(100vw-2rem))]" onClose={() => setIdentityOpen(false)}>
      <EmployeeIdentityForm employee={employee} scope={scope} api={api} onSaved={() => setIdentityOpen(false)} />
    </Dialog>}
    {workOpen && <EmployeeWorkFeedbackDialog employee={employee} scope={scope} api={api} onClose={() => { setWorkOpen(false); if (params.get("panel") === "work") { const next = new URLSearchParams(params); next.delete("panel"); setParams(next, { replace: true }); } }} onTraining={activeEdition().capabilities.employeeAutonomousTraining ? openTraining : undefined} onShare={editable ? () => { setWorkOpen(false); setShareOpen(true); } : undefined} />}
    {shareOpen && api.share && <EmployeeShareDialog assetId={employee.shareAssetId} onClose={() => setShareOpen(false)} onShare={async next => { await share.mutateAsync(next); }} busy={share.isPending} error={share.error ? colleagueFailure(share.error, t) : undefined} />}
    {copyOpen && <EmployeeCopyDialog employee={employee} scope={scope} api={api} onClose={() => setCopyOpen(false)} onCopied={copied => { setCopyOpen(false); navigate(`/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(copied.id)}`); }} />}
    </>
  );
}

function EmployeeManagementActions({ employee, scope, api }: { employee: Employee; scope: ColleagueScope; api: ColleagueApi }) {
  const { t } = useI18n();
  const menuTrigger = useRef<HTMLButtonElement>(null);
  const [avatarOpen, setAvatarOpen] = useState(false);
  const [imExportOpen, setImExportOpen] = useState(false);
  if (employee.kind === "root") return null;
  const canEditAvatar = Boolean(employee.canTrain && api.setAvatar);
  return <>
    <EmployeeLifecycleActions employee={employee} scope={scope} api={api} triggerRef={menuTrigger}>
      {canEditAvatar
        ? <DropdownMenuItem onSelect={() => setAvatarOpen(true)}>{t("employee.platform.avatar")}</DropdownMenuItem>
        : <DropdownMenuItem onSelect={() => setImExportOpen(true)}>{t("employee.platform.imAvatar.menu")}</DropdownMenuItem>}
    </EmployeeLifecycleActions>
    {canEditAvatar
      ? <EmployeeAvatarPicker employee={employee} scope={scope} api={api} open={avatarOpen} onOpenChange={setAvatarOpen} fallbackFocusRef={menuTrigger} />
      : <EmployeeImAvatarDialog open={imExportOpen} onClose={() => setImExportOpen(false)} preset={employeeAvatarPreset(employee)} employeeName={employee.name} fallbackFocusRef={menuTrigger} />}
  </>;
}

export function EmployeeExperienceList({
  items,
  scope,
  api,
  onChanged,
  hideEmptyGroups = false,
}: {
  items: Experience[];
  scope: ColleagueScope;
  api: ColleagueApi;
  onChanged: () => void;
  hideEmptyGroups?: boolean;
}) {
  const { t } = useI18n();
  const [edit, setEdit] = useState<{
    entry: Experience;
    action: "correct" | "exclude";
  } | null>(null);
  const [evidence, setEvidence] = useState<Experience | null>(null);
  return (
    <div className="min-w-0">
      {(["instruction", "accumulated"] as const).filter(kind => !hideEmptyGroups || items.some(item => item.kind === kind)).map((kind) => (
          <section key={kind} className="mb-5">
            <h3 className="mb-2 text-sm font-semibold">
            {kind === "instruction" ? t("employee.employeeComponents.yourInstructions") : t("employee.employeeComponents.learnedFromCollaboration")}
          </h3>
            {items
            .map(item => localizeColleague(item, t)).filter((item) => item.kind === kind)
            .map((entry) => (
                <MemoryEntryCard
                  key={entry.id}
                  id={entry.id}
                  title={entry.title}
                  scope={entry.scope}
                  status={
                    entry.status === "accumulating"
                      ? t("memory.integration.pendingVerification")
                      : experienceStatus(t)[entry.status]
                  }
                  actions={<MemoryEntryActions title={entry.title}
                    onEdit={entry.content !== undefined && entry.status !== "excluded" ? () => setEdit({ entry, action: "correct" }) : undefined}
                    onForget={entry.status !== "excluded" ? () => setEdit({ entry, action: "exclude" }) : undefined}
                    onDetails={() => setEvidence(entry)}
                  />}
                >
                  <p className="mt-2 whitespace-pre-wrap break-words text-sm">{entry.content ?? t("employee.employeeComponents.contentAccessRestricted")}</p>
                </MemoryEntryCard>
              ))}
            {items.every((item) => item.kind !== kind) && (
            <p className="py-3 text-xs text-muted-foreground">
              {kind === "instruction"
                ? t("employee.employeeComponents.longTermCommitmentsYouGiveDuringCollaboration")
                : t("employee.employeeComponents.experienceWillBeAccumulatedHereAfterCollaboration")}
            </p>
          )}
          </section>
        ))}
      {edit && (
        <ExperienceCorrectionDialog
          key={`${edit.entry.id}:${edit.action}`}
          {...edit}
          scope={scope}
          api={api}
          onClose={() => setEdit(null)}
          onChanged={onChanged}
        />
      )}
      {evidence && (
        <ExperienceEvidenceDrawer
          entry={evidence}
          scope={scope}
          api={api}
          onClose={() => setEvidence(null)}
        />
      )}
    </div>
  );
}

function ExperienceCorrectionDialog({
  entry,
  action,
  scope,
  api,
  onClose,
  onChanged,
}: {
  entry: Experience;
  action: "correct" | "exclude";
  scope: ColleagueScope;
  api: ColleagueApi;
  onClose: () => void;
  onChanged: () => void;
}) {
  const { t } = useI18n();
  entry = localizeColleague(entry, t);
  const [content, setContent] = useState(entry.content ?? "");
  const [revision, setRevision] = useState(entry.revision);
  const [current, setCurrent] = useState<Experience | null>(null);
  const [key, setKey] = useState(() => createRequestId());
  const mutation = useMutation({
    mutationFn: () =>
      action === "correct"
        ? api.correct({
            ...scope,
            employeeId: entry.employeeId,
            entryId: entry.id,
            content,
            title: entry.title,
            executionScope: entry.executionScope,
            scope: entry.scope,
            expectedRevision: revision,
            idempotencyKey: key,
          })
        : api.exclude({
            ...scope,
            employeeId: entry.employeeId,
            entryId: entry.id,
            executionScope: entry.executionScope,
            expectedRevision: revision,
            idempotencyKey: key,
          }),
    onSuccess: () => {
      onChanged();
      onClose();
    },
  });
  const reread = useMutation({
    mutationFn: async () => {
      const result = await api.experience({...scope, employeeId:entry.employeeId,entryId:entry.id,size:1,scope:entry.scope,status:"all"},new AbortController().signal);
      if (result.items.length) return result.items[0];
      throw new LocalizedError("employee.employeeComponents.theCurrentEntryIsNotInThe");
    },
    onSuccess: (value) => {
      setCurrent(value);
      setRevision(value.revision);
      setKey(createRequestId());
    },
  });
  return (
    <Dialog
      open
      title={action === "correct" ? t("memory.actions.editTitle") : t("memory.actions.confirmTitle")}
      initialFocusSelector={action === "exclude" ? "[data-memory-cancel]" : undefined}
      onClose={onClose}
      closeDisabled={mutation.isPending}
      footer={
        <>
          <Button
            data-memory-cancel
            variant="ghost"
            disabled={mutation.isPending}
            onClick={onClose}
          >
            {t("employee.employeeComponents.cancel")}</Button>
          <Button
            variant={action === "exclude" ? "destructive" : "default"}
            disabled={
              mutation.isPending || (action === "correct" && !content.trim())
            }
            onClick={() => mutation.mutate()}
          >
            {mutation.isPending
              ? t("employee.employeeComponents.saving")
              : action === "correct"
                ? t("memory.memoryEntryDialogs.saveMemory")
                : t("memory.actions.confirmForget")}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <p className="break-words text-sm">
          {entry.title} · {entry.scope}
        </p>
        {action === "correct" ? (
          <Textarea
            aria-label={t("memory.memoryEntryDialogs.memoryContent")}
            rows={6}
            value={content}
            onChange={(event) => {
              setContent(event.target.value);
              setKey(createRequestId());
            }}
          />
        ) : (
          <p className="text-sm text-muted-foreground">
            {t("memory.actions.excludeNotice")}</p>
        )}
        {mutation.isError && (
          <>
            <p role="alert" className="text-sm text-destructive">
              {colleagueFailure(mutation.error, t)}
            </p>
            <Button
              variant="outline"
              size="sm"
              disabled={reread.isPending}
              onClick={() => reread.mutate()}
            >
              {t("memory.memoryEntryDialogs.reloadTheCurrentVersion")}</Button>
          </>
        )}
        {reread.isError && <p role="alert">{colleagueFailure(reread.error, t)}</p>}
        {current && (
          <Disclosure title={t("memory.actions.latestContent")} defaultOpen>
            <p className="whitespace-pre-wrap break-words text-sm">
              {current.content ?? t("employee.employeeComponents.contentAccessRestricted")}
            </p>
            <p className="text-xs text-muted-foreground">
              {t("employee.employeeComponents.confirmTheDifferencesWithTheCurrentVersion")}</p>
          </Disclosure>
        )}
      </div>
    </Dialog>
  );
}

export function ExperienceEvidenceDrawer({
  entry,
  scope,
  api,
  onClose,
  summary,
}: {
  entry: Experience;
  scope: ColleagueScope;
  api: ColleagueApi;
  onClose: () => void;
  summary?: ReactNode;
}) {
  const { t } = useI18n();
  entry = localizeColleague(entry, t);
  const paging = useCursorPagination(`${entry.id}:${entry.revision}`);
  const query = useQuery({
    queryKey: colleagueQueryKey(
      scope,
      "history",
      entry.employeeId,
      entry.id,
      entry.revision,
      paging.cursor,
    ),
    queryFn: ({ signal }) =>
      api.history(
        { ...scope, employeeId: entry.employeeId, entryId: entry.id, cursor: paging.cursor, evidenceRefs: entry.evidenceRefs },
        signal,
      ),
    retry: false,
    gcTime: 0,
  });
  return (
    <Drawer
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent className="flex flex-col">
        <header className="shrink-0 border-b border-border p-5">
          <DrawerTitle className="text-base font-semibold">
            {t("employee.employeeComponents.experienceSourcesAndRevisionHistory")}</DrawerTitle>
          <DrawerDescription className="mt-1 text-xs text-muted-foreground">
            {entry.title} · {entry.scope}
          </DrawerDescription>
          <DrawerClose asChild>
            <Button variant="ghost" size="sm" className="mt-2">
              {t("employee.employeeComponents.close")}</Button>
          </DrawerClose>
        </header>
        <div className="min-h-0 flex-1 space-y-4 overflow-y-auto p-5">
          {summary}
          {query.isPending && <p role="status">{t("employee.employeeComponents.loadingAuthorizedEvidence")}</p>}
          {query.isError && (
            <p role="alert" className="text-sm text-destructive">
              {colleagueFailure(query.error, t)}
            </p>
          )}
          {!query.isError &&
            query.data && <>
            <ExperienceWorkSources versions={[{revision:entry.revision,title:entry.title,evidenceRefs:entry.evidenceRefs,workRecords:query.data.currentSources}]} workspaceId={scope.workspaceId} />
            <h3 className="text-sm font-semibold">{t("skybot.settings.experienceVersions")}</h3>
            {entry.gaps.map(gap => <p key={gap} className="text-xs text-muted-foreground">{t("employee.employeeComponents.verificationGap", { value1: gap })}</p>)}
            {entry.skillRelease && <ResourceActionLink to={`/w/${scope.workspaceId}/marketplace/skills/${encodeURIComponent(entry.skillRelease.assetId)}?version=${encodeURIComponent(entry.skillRelease.version)}`}>{t("employee.employeeComponents.viewSkills")}</ResourceActionLink>}
            {query.data.items.map((version, index) => (
              <Disclosure
                key={version.revision}
                title={t("memory.actions.historyItem", { number: index + 1 })}
              >
                <p className="whitespace-pre-wrap break-words text-sm">
                  {version.content ?? t("employee.employeeComponents.textIsNotAccessible")}
                </p>
                {version.reason && (
                  <p className="text-xs text-muted-foreground">
                    {localizeColleague(version, t).reason}
                  </p>
                )}
                <ul className="mt-3 space-y-1 font-mono text-xs">
                  {version.evidenceRefs.map((ref) => (
                    <li key={ref} className="break-all">
                      {ref}
                    </li>
                  ))}
                </ul>
                {!version.workRecords?.length && version.evidenceLinks?.map((source) => (
                  <ResourceActionLink key={source.label} to={source.href} className="h-auto min-h-8 max-w-full justify-start text-left">
                    <ExternalLink size={14} />
                    <span className="min-w-0 break-all">{source.label}</span>
                  </ResourceActionLink>
                ))}
              </Disclosure>
            ))}
            <CursorPagination page={paging.page} nextCursor={query.data.nextCursor} busy={query.isFetching} onPrevious={paging.previous} onNext={() => paging.next(query.data?.nextCursor ?? "")} />
            </>}
        </div>
      </DrawerContent>
    </Drawer>
  );
}
