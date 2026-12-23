import { MemoryEntryCard } from "./memory-entry-card";
import { MemoryEntryActions, MemoryForgetDialog } from "./memory-entry-actions";
import { CursorPagination, useCursorPagination } from "./cursor-pagination";
import { renderChatFeedback, type ChatFeedback } from "../lib/i18n/chat-feedback";
import { useI18n } from "./use-i18n";
import { adaptivePollInterval } from "../lib/query-feedback";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { useEffect, useRef, useState } from "react";
import { CancelledError, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Plus } from "lucide-react";
import { ApiClientError } from "../api/errors";
import { createRequestId } from "../lib/request-id";
import {
  deleteRoleMemory,
  getRoleContribution,
  getRoleMemories,
  getRoleMemorySettings,
  putRoleMemory,
  saveRoleMemorySettings,
  type RoleMemoryEntry,
  type RoleMemoryEntriesParams,
} from "../api/role-memory";
import { Button } from "./ui/button";
import { Disclosure } from "./ui/disclosure";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { Switch } from "./ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { Textarea } from "./ui/textarea";

type Props = {
  continuousLearning?: boolean;
  onBusyChange?: (busy: boolean) => void;
  viewerId: string;
  agentId: string;
  workspaceId?: string;
  conversation?: { workspaceId: string; conversationId: string; sessionId: string; invocationId?: string };
};
type Draft = { id: string; title: string; content: string; revision: number; disabled: boolean };
const failureText = (error: unknown, t: Translator = fallbackTranslator) => error instanceof ApiClientError && error.status === 409
  ? t("memory.roleMemoryPanel.theContentHasChangedPleaseRefreshThe")
  : error instanceof ApiClientError && error.status === 403
    ? t("memory.roleMemoryPanel.thisRoleMemoryCannotBeAccessedAt")
    : t("memory.roleMemoryPanel.theOperationCannotBeCompletedAtThis");

/** 数据和草稿仅存于当前身份的面板生命周期；不把私有正文写入浏览器存储。 */
export function RoleMemoryPanel(props: Props) {
 return <RoleMemoryPanelBody key={`${props.viewerId}:${props.agentId}:${props.conversation?.workspaceId ?? props.workspaceId ?? ""}:${props.conversation?.conversationId ?? ""}`} {...props} />;
}
function RoleMemoryPanelBody({ viewerId, agentId, workspaceId, conversation, onBusyChange, continuousLearning = false }: Props) {
  const { t } = useI18n();
  const scopeWorkspace = conversation?.workspaceId ?? workspaceId;
  const [kind, setKind] = useState<"preference" | "business">(conversation ? "business" : "preference");
  const [search,setSearch] = useState("");
  const paging = useCursorPagination(JSON.stringify([kind,search]));
  const [draft, setDraft] = useState<Draft>();
  const [deleting, setDeleting] = useState<RoleMemoryEntry>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<ChatFeedback>("");
  const queryClient = useQueryClient();
  const focusRef = useRef<HTMLButtonElement>(null);
  const commandIds = useRef(new Map<string, string>());
  const request = useRef<AbortController | undefined>(undefined);
  const prefix = ["role-memory", viewerId, agentId, scopeWorkspace ?? "", conversation?.conversationId ?? "personal"] as const;
  const selection: RoleMemoryEntriesParams = kind === "business" && scopeWorkspace
    ? { agentId, kind, workspaceId: scopeWorkspace, ...(conversation ? { conversationId: conversation.conversationId } : {}) }
    : { agentId, kind: "preference" };
  const entries = useQuery({ queryKey: [...prefix, "entries", kind, search, paging.cursor], queryFn: ({ signal }) => getRoleMemories({...selection,query:search,cursor:paging.cursor,size:20}, signal), retry: false, gcTime: 0 });
  const settings = useQuery({ queryKey: [...prefix, "settings"], queryFn: ({ signal }) => getRoleMemorySettings(agentId, signal), enabled: !continuousLearning, retry: false, gcTime: 0 });
  const contribution = useQuery({
    queryKey: [...prefix, "contribution", conversation?.sessionId, conversation?.invocationId],
    queryFn: ({ signal }) => getRoleContribution(conversation!.sessionId, conversation!.invocationId!, signal),
    enabled: Boolean(conversation?.invocationId), retry: false, gcTime: 0,
    refetchInterval: adaptivePollInterval({ baseMs: 15_000, maxMs: 90_000, when: (query) => Boolean(query.state.data && query.state.data.phase !== "completed") }),
  });
  useEffect(() => () => {
    request.current?.abort();
    void queryClient.cancelQueries({ queryKey: prefix });
    queryClient.removeQueries({ queryKey: prefix });
  // 身份和范围由入口的 key 固定；切换时卸载清空，避免旧草稿跨范围复用。
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [queryClient, viewerId, agentId, scopeWorkspace, conversation?.conversationId]);

  useEffect(() => { onBusyChange?.(pending); return () => onBusyChange?.(false); }, [pending, onBusyChange]);

  async function command(intent: object, action: (idempotencyKey: string, signal: AbortSignal) => Promise<unknown>, done?: () => void) {
    if (pending) return;
    const fingerprint = JSON.stringify(intent);
    const key = commandIds.current.get(fingerprint) ?? createRequestId();
    commandIds.current.set(fingerprint, key);
    const controller = new AbortController();
    request.current = controller;
    setPending(true); setError("");
    try {
      await action(key, controller.signal);
      if (controller.signal.aborted) return;
      commandIds.current.delete(fingerprint);
      done?.();
      await queryClient.invalidateQueries({ queryKey: prefix });
    } catch (cause) {
      if (!controller.signal.aborted) setError({ render: (currentT) => failureText(cause, currentT) });
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }
  function saveDraft() {
    if (!draft) return;
    const input = { ...selection, entryId: draft.id, title: draft.title.trim(), content: draft.content.trim(), disabled: draft.disabled, expectedRevision: draft.revision };
    void command(input, (idempotencyKey, signal) => putRoleMemory({ ...input, idempotencyKey }, signal), () => setDraft(undefined));
  }
  function toggleEntry(entry: RoleMemoryEntry, enabled: boolean) {
    const input = { ...selection, entryId: entry.id, title: entry.title, content: entry.content, disabled: !enabled, expectedRevision: entry.revision };
    void command(input, (idempotencyKey, signal) => putRoleMemory({ ...input, idempotencyKey }, signal));
  }
  const saveLearning = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: async ({ input, signal }: { input: Parameters<typeof saveRoleMemorySettings>[0]; signal: AbortSignal }) => {
      const saved = await saveRoleMemorySettings(input, signal);
      if (signal.aborted) throw new CancelledError();
      return saved;
    },
  });
  const displayed = entries.isError ? [] : entries.data?.items ?? [];
  return (
    <section
      className="min-w-0 space-y-5"
      aria-label={t("memory.roleMemoryPanel.roleMemory")}
    >
      <div className="flex min-w-0 items-start justify-between gap-5 border-b border-border pb-4">
        <div className="min-w-0">
          <h2 className="m-0 text-sm font-semibold">
            {t("memory.roleMemoryPanel.myRoleMemory")}
          </h2>
          <p className="mt-1 mb-0 text-xs leading-5 text-muted-foreground">
            {t(
              "memory.roleMemoryPanel.personalPreferencesAreMaintainedByYouBusiness",
            )}
          </p>
        </div>
        <Button
          variant="outline"
          size="sm"
          disabled={pending || entries.isFetching}
          onClick={() => {
            setError("");
            void queryClient.invalidateQueries({ queryKey: prefix });
          }}
        >
          {t("memory.roleMemoryPanel.refreshList")}
        </Button>
      </div>
      {continuousLearning ? (
        <p className="text-xs text-muted-foreground">
          {t(
            "memory.roleMemoryPanel.asExperienceContinuesToAccumulateExistingRecords",
          )}
        </p>
      ) : (
        <div className="flex min-w-0 items-start justify-between gap-5 rounded-xl border border-border p-4">
          <div className="min-w-0">
            <label
              htmlFor={`role-learning-${agentId}`}
              className="text-xs font-semibold"
            >
              {t(
                "memory.roleMemoryPanel.automaticallyAccumulateBusinessExperience",
              )}
            </label>
            <p className="mt-1 mb-0 text-xs leading-5 text-muted-foreground">
              {t(
                "memory.roleMemoryPanel.distillFromRoleCompletionResultsWhileFollowing",
              )}
            </p>
          </div>
          {settings.data && !settings.isError ? (
            <Switch
              id={`role-learning-${agentId}`}
              aria-busy={saveLearning.isPending}
              checked={!settings.data.autoLearningPaused}
              disabled={pending || settings.isFetching}
              onCheckedChange={(checked) => {
                const input = {
                  agentId,
                  autoLearningPaused: !checked,
                  expectedRevision: settings.data.revision,
                };
                void command(input, (idempotencyKey, signal) =>
                  saveLearning.mutateAsync({
                    input: { ...input, idempotencyKey },
                    signal,
                  }),
                );
              }}
            />
          ) : (
            <span
              className="shrink-0 text-xs text-muted-foreground"
              role={settings.isError ? "alert" : "status"}
            >
              {settings.isError
                ? t("memory.roleMemoryPanel.settingsAreTemporarilyUnavailable")
                : t("memory.roleMemoryPanel.loading")}
            </span>
          )}
        </div>
      )}
      {error && (
        <p role="alert" className="text-xs text-destructive">
          {renderChatFeedback(t, error)}
        </p>
      )}
      <Input aria-label={t("memory.rootMemoryPanel.searchTitleOrContent")} placeholder={t("memory.rootMemoryPanel.searchTitleOrContent")} value={search} onChange={event => setSearch(event.target.value)} />
      <Tabs
        value={kind}
        onValueChange={(next) => {
          if (!pending) {
            setKind(next as typeof kind);
            setDraft(undefined);
            setDeleting(undefined);
            setError("");
          }
        }}
      >
        <TabsList
          variant="underline"
          aria-label={t("memory.roleMemoryPanel.roleMemoryScope")}
        >
          <TabsTrigger
            value="preference"
            variant="underline"
            disabled={pending}
          >
            {t("memory.roleMemoryPanel.personalInteractionPreferences")}
          </TabsTrigger>
          {scopeWorkspace && (
            <TabsTrigger
              value="business"
              variant="underline"
              disabled={pending}
            >
              {conversation
                ? t(
                    "memory.roleMemoryPanel.currentConversationalBusinessExperience",
                  )
                : t("memory.roleMemoryPanel.currentWorkspaceExperience")}
            </TabsTrigger>
          )}
        </TabsList>
        {(["preference", ...(scopeWorkspace ? ["business"] : [])] as const).map(
          (tab) => (
            <TabsContent
              value={tab}
              key={tab}
              className="min-w-0 space-y-3 pt-4"
            >
              <div className="flex items-center justify-between gap-4">
                <p className="m-0 text-xs text-muted-foreground">
                  {tab === "preference"
                    ? t(
                        "memory.roleMemoryPanel.onlyUsedForYourPrivateInteractionsWith",
                      )
                    : conversation
                      ? t(
                          "memory.roleMemoryPanel.exactScopeIsDeterminedByTheCurrent",
                        )
                      : t(
                          "memory.roleMemoryPanel.businessRecordsThatBelongOnlyToYou",
                        )}
                </p>
                <Button
                  ref={kind === tab ? focusRef : undefined}
                  size="sm"
                  disabled={pending || entries.isError || entries.isLoading}
                  onClick={() => {
                    setError("");
                    setDraft({
                      id: createRequestId(),
                      title: "",
                      content: "",
                      revision: 0,
                      disabled: false,
                    });
                  }}
                >
                  <Plus size={13} />
                  {t("memory.roleMemoryPanel.add")}
                </Button>
              </div>
              {entries.isLoading ? (
                <p role="status" className="py-5 text-xs text-muted-foreground">
                  {t("memory.roleMemoryPanel.loadingMemory")}
                </p>
              ) : entries.isError ? (
                <p role="alert" className="py-5 text-xs text-destructive">
                  {failureText(entries.error, t)}
                </p>
              ) : displayed.length === 0 ? (
                <p className="rounded-xl border border-dashed border-border px-4 py-7 text-center text-xs text-muted-foreground">
                  {t("memory.roleMemoryPanel.thereIsNoMemoryYetForThis")}
                </p>
              ) : (
                <div className="divide-y divide-border">
                  {displayed.map((entry) => (
                    <MemoryEntryCard key={entry.id} id={entry.id} title={entry.title}
                      status={[entry.disabled ? t("memory.actions.paused") : undefined, entry.scope.audience.kind === "group" ? t("memory.roleMemoryPanel.authorizedGroupScope") : undefined].filter(Boolean).join(" · ")}
                      actions={<MemoryEntryActions title={entry.title} disabled={pending}
                        onEdit={() => { setError(""); setDraft({ id: entry.id, title: entry.title, content: entry.content, revision: entry.revision, disabled: entry.disabled }); }}
                        onForget={() => { setError(""); setDeleting(entry); }}
                        onToggle={() => toggleEntry(entry, entry.disabled)} paused={entry.disabled}
                        source={entry.sourceConversationId || entry.scope.projectId ? <div className="space-y-2 text-sm">
                          {entry.scope.projectId && <p className="break-words">{t("memory.roleMemoryPanel.project", { value1: entry.scope.projectId })}</p>}
                          {entry.sourceConversationId && <p className="break-words">{t("memory.roleMemoryPanel.sourceSession", { value1: entry.sourceConversationId })}</p>}
                        </div> : undefined}
                      />}>
                      <p className="mt-2 whitespace-pre-wrap break-words text-sm">{entry.content}</p>
                    </MemoryEntryCard>
                  ))}
                </div>
              )}
            </TabsContent>
          ),
        )}
      </Tabs>
      {conversation?.invocationId && (
        <div
          className="min-w-0 border-t border-border pt-4 text-xs text-muted-foreground"
          aria-label={t("memory.roleMemoryPanel.recentlyExecutedMemoryState")}
        >
          {contribution.isError ? (
            <p className="m-0">
              {contribution.error instanceof ApiClientError &&
              contribution.error.status === 404
                ? t(
                    "memory.roleMemoryPanel.thereIsNoMemoryDistillationRecordFor",
                  )
                : t(
                    "memory.roleMemoryPanel.theDistillationStatusCannotBeReadAt",
                  )}
            </p>
          ) : !contribution.data ? (
            <p className="m-0" role="status">
              {t("memory.roleMemoryPanel.loadingDistillationStatus")}
            </p>
          ) : (
            <>
              <p className="m-0">
                {contribution.data.phase === "completed"
                  ? t(
                      "memory.roleMemoryPanel.thisContributionHasBeenProcessedItemsHave",
                      {
                        value1: contribution.data.entryIds.length,
                        value2: contribution.data.skipped,
                      },
                    )
                  : t(
                      "memory.roleMemoryPanel.theContributionHasBeenSavedAndIs",
                    )}
              </p>
              <Disclosure
                className="mt-2"
                title={t("memory.roleMemoryPanel.viewSource")}
              >
                <dl className="mt-2 grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2">
                  <dt>{t("memory.roleMemoryPanel.call")}</dt>
                  <dd className="m-0 break-all">
                    {contribution.data.invocationId}
                  </dd>
                  <dt>{t("memory.roleMemoryPanel.roleVersion")}</dt>
                  <dd className="m-0 break-all">
                    {contribution.data.release.releaseId}
                  </dd>
                  <dt>{t("memory.roleMemoryPanel.freezeSummary")}</dt>
                  <dd className="m-0 break-all">
                    {contribution.data.snapshotDigest}
                  </dd>
                  <dt>{t("memory.roleMemoryPanel.sourceSummary")}</dt>
                  <dd className="m-0 break-all">
                    {contribution.data.sourceDigest}
                  </dd>
                </dl>
              </Disclosure>
            </>
          )}
        </div>
      )}
      <CursorPagination page={paging.page} nextCursor={entries.data?.nextCursor} busy={entries.isFetching} onPrevious={paging.previous} onNext={() => paging.next(entries.data?.nextCursor ?? "")} />
      <Dialog
        layer="nested"
        open={Boolean(draft)}
        title={
          draft?.revision
            ? t("memory.actions.editTitle")
            : t("memory.actions.addTitle")
        }
        onClose={() => setDraft(undefined)}
        busy={pending}
        closeDisabled={pending}
        fallbackFocusRef={focusRef}
        footer={
          <>
            <Button
              variant="outline"
              disabled={pending}
              onClick={() => setDraft(undefined)}
            >
              {t("memory.roleMemoryPanel.cancel")}
            </Button>
            <Button
              disabled={
                pending || !draft?.title.trim() || !draft?.content.trim()
              }
              onClick={saveDraft}
            >
              {pending
                ? t("memory.roleMemoryPanel.saving")
                : t("memory.memoryEntryDialogs.saveMemory")}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <label className="block space-y-2 text-xs font-medium">
            {t("memory.roleMemoryPanel.title")}
            <Input
              value={draft?.title ?? ""}
              maxLength={200}
              disabled={pending}
              onChange={(event) =>
                setDraft(
                  (value) => value && { ...value, title: event.target.value },
                )
              }
            />
          </label>
          <label className="block space-y-2 text-xs font-medium">
            {t("memory.roleMemoryPanel.content")}
            <Textarea
              className="min-h-48"
              value={draft?.content ?? ""}
              maxLength={32768}
              disabled={pending}
              onChange={(event) =>
                setDraft(
                  (value) => value && { ...value, content: event.target.value },
                )
              }
            />
          </label>
          {error && (
            <p role="alert" className="text-xs text-destructive">
              {renderChatFeedback(t, error)}
            </p>
          )}
        </div>
      </Dialog>
      {deleting && <MemoryForgetDialog title={deleting.title} busy={pending} error={error ? renderChatFeedback(t, error) : undefined} onClose={() => setDeleting(undefined)} fallbackFocusRef={focusRef} onConfirm={() => {
        const input = { ...selection, entryId: deleting.id, expectedRevision: deleting.revision };
        void command({ operation: "delete", ...input }, (idempotencyKey, signal) => deleteRoleMemory({ ...input, idempotencyKey }, signal), () => setDeleting(undefined));
      }} />}

    </section>
  );
}

export function RoleMemoryDialog({ roleName, ...props }: Props & { roleName: string }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  return <><Button variant="outline" size="sm" className="mt-2 ml-2" onClick={() => setOpen(true)}>{t("memory.roleMemoryPanel.roleMemory")}</Button><Dialog layer="nested" open={open} busy={busy} closeDisabled={busy} title={t("memory.roleMemoryPanel.myMemory", { value1: roleName })} className="w-[min(48rem,calc(100vw-4rem))]" onClose={() => setOpen(false)}>{open && <RoleMemoryPanel key={`${props.viewerId}:${props.agentId}:${props.conversation?.conversationId}`} {...props} onBusyChange={setBusy} />}</Dialog></>;
}
