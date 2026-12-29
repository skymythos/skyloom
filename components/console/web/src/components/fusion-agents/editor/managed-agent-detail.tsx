import { useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, Bot, CheckCircle2, ExternalLink, KeyRound, MessageSquare, Play, Terminal, Trash2 } from "lucide-react";
import { Link, useNavigate } from "react-router-dom";
import type { AutopilotAgentTrigger, AutopilotChannelConfig, AutopilotManagedAgent } from "../../../api/generated/models";
import { useAutopilotSessions, useCreateAutopilotSession } from "../../../lib/autopilot/queries";
import { MANAGED_SESSION_STATUS_BADGE } from "../../../lib/autopilot/session-status";
import { useCurrentIdentity } from "../../../lib/auth-api";
import { colleagueApi } from "../../../lib/colleague-api";
import { listManagedRoleModels } from "../../../lib/http-api";
import { formatDateTime } from "../../../lib/i18n";
import { canDeleteByOwnership } from "../../../lib/permissions";
import { describeError } from "../../../lib/query-feedback";
import { useAgentCapabilityCatalog } from "../../../pages/agent-capability-data";
import { AgentAvatarIcon } from "../../agent-avatar-icon";
import { resolveCapabilityOptionMatch } from "../../capability-multi-select";
import { PageFormField, PageHeader, PageSection } from "../../product/page";
import { QueryState } from "../../query-state";
import { Badge } from "../../ui/badge";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { Input } from "../../ui/input";
import { SaveButton } from "../../ui/save-button";
import { SelectControl } from "../../ui/select";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../ui/tabs";
import { Textarea } from "../../ui/textarea";
import { useI18n } from "../../use-i18n";
import { OpenApiChannelForm } from "../deploy/openapi-channel-form";
import { toManagedAgentCapabilities } from "../managed-agent-step-define";
import { useAgentsHref } from "../primitives";
import { IdCell } from "../resource-table";
import { SessionChannelLabel } from "../session-channel-label";
import { ManagedAgentTriggersTable } from "./managed-agent-triggers-table";

export type ManagedAgentTab = "triggers" | "sessions";

export function managedAgentTab(raw: string | null): ManagedAgentTab {
  return raw === "sessions" ? "sessions" : "triggers";
}

export function ManagedAgentDetail({
  draft,
  missingEnvKeys = [],
  hasWorkspaceMcps = false,
  busy,
  tab,
  onTab,
  onDelete,
  feedback,
  onSavePatch,
  onSaveTriggers,
  onToggleIM,
  onAgentUpdated,
  onOpenCredentials,
}: {
  draft: AutopilotManagedAgent;
  missingEnvKeys?: string[];
  hasWorkspaceMcps?: boolean;
  busy: boolean;
  tab: ManagedAgentTab;
  onTab: (tab: ManagedAgentTab) => void;
  onDelete: () => void;
  feedback: React.ReactNode;
  onSavePatch?: (patch: Partial<AutopilotManagedAgent>) => Promise<AutopilotManagedAgent>;
  onSaveTriggers?: (nextTriggers: AutopilotAgentTrigger[]) => Promise<AutopilotManagedAgent>;
  onToggleIM?: (provider: string, enabled: boolean) => Promise<void>;
  onAgentUpdated?: (agent: AutopilotManagedAgent) => void;
  onOpenCredentials?: (missingKeys: string[]) => void;
}) {
  const { t, language } = useI18n();
  const navigate = useNavigate();
  const identity = useCurrentIdentity();
  const href = useAgentsHref();
  const sessionsQuery = useAutopilotSessions(draft.workspaceId, draft.id);
  const createSession = useCreateAutopilotSession(draft.workspaceId);
  const catalog = useAgentCapabilityCatalog(draft.workspaceId);
  const models = useQuery({
    queryKey: ["managed-role-default-models", draft.workspaceId],
    queryFn: () => listManagedRoleModels(draft.workspaceId),
    enabled: Boolean(draft.workspaceId),
    retry: false,
  });
  const employeesQuery = useQuery({
    queryKey: ["managed-detail-employees", draft.workspaceId, identity.data?.userId],
    queryFn: ({ signal }) => colleagueApi.list({ ownerId: identity.data?.userId ?? "", workspaceId: draft.workspaceId, page: 1, size: 100, kind: "professional" }, signal),
    enabled: Boolean(draft.workspaceId && identity.data?.userId),
    staleTime: 60_000,
    retry: false,
  });

  const [apiDialogOpen, setApiDialogOpen] = useState(false);
  const [startDialogOpen, setStartDialogOpen] = useState(false);
  const [initialMessage, setInitialMessage] = useState("");
  const [switchDialogOpen, setSwitchDialogOpen] = useState(false);
  const [switchEmployeeId, setSwitchEmployeeId] = useState("");
  const [switchName, setSwitchName] = useState("");

  const canDelete = canDeleteByOwnership(identity.data, draft.workspaceId, "agent.managed:delete_any", "agent.managed:delete_own", draft.createdBy).allowed;
  const employeeId = draft.employeeSource?.employeeId ?? (draft.sourceMode === "employee" ? draft.employeeRefId : "") ?? "";
  const employees = employeesQuery.data?.items ?? [];
  const matchedEmployee = employees.find((item) => item.id === employeeId);
  const employeeLabel = matchedEmployee?.name ?? (employeeId ? employeeId.slice(0, 8) : "");

  const modelEntry = models.data?.models?.find(({ modelRef }) => `${modelRef.gatewayId}::${modelRef.model}` === draft.model);
  const modelDisplay = modelEntry?.displayName || draft.model || t("managedDetail.modelEmpty");
  const refs = toManagedAgentCapabilities(draft, catalog.data ?? []);
  const capabilityLabels = refs.map((ref) => resolveCapabilityOptionMatch(catalog.data ?? [], ref)?.option.displayName || ref.name);
  const summaryParts = [modelDisplay, ...capabilityLabels].filter(Boolean);

  const ready = (draft.publishedVersion ?? 0) > 0 || Boolean(employeeId);
  const triggerCount = (draft.channels.imBindings?.length ?? 0) + (draft.triggers?.length ?? 0);
  const sessionCount = sessionsQuery.data?.length ?? 0;

  const openSwitchDialog = () => {
    setSwitchEmployeeId(employeeId || employees[0]?.id || "");
    setSwitchName(draft.name);
    setSwitchDialogOpen(true);
  };

  const handleSwitchSubmit = async (event: FormEvent) => {
    event.preventDefault();
    const cleanName = switchName.trim() || draft.name;
    await onSavePatch?.({
      name: cleanName,
      ...(switchEmployeeId ? { sourceMode: "employee", employeeRefId: switchEmployeeId } : {}),
    });
    setSwitchDialogOpen(false);
  };

  const handleStartSession = (event: FormEvent) => {
    event.preventDefault();
    const slug = draft.slug || draft.id;
    if (!slug || !initialMessage.trim()) return;
    createSession.mutate(
      { slug, initialMessage: initialMessage.trim() },
      {
        onSuccess: (sess) => {
          setStartDialogOpen(false);
          setInitialMessage("");
          navigate(href(`sessions/${sess.id}`));
        },
      },
    );
  };

  const handlePatchChannels = (patch: Partial<AutopilotChannelConfig>) => {
    void onSavePatch?.({ channels: { ...draft.channels, ...patch } });
  };

  return (
    <>
      <PageHeader
        back={{ label: t("autopilot.agents.simplifiedTitle"), to: href("managed") }}
        title={
          <>
            <Bot className="size-6 shrink-0 text-console-action" aria-hidden="true" />
            <span className="min-w-0 break-all">{draft.name.trim() || t("managedDetail.untitled")}</span>
            <Badge tone={ready ? "success" : "muted"}>
              {ready ? t("managedDetail.statusActive") : t("managedDetail.statusPending")}
            </Badge>
          </>
        }
        description={
          <span className="inline-flex flex-wrap items-center gap-x-2.5 gap-y-1.5 text-xs">
            <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
              <AgentAvatarIcon size={16} className="shrink-0" />
              <span>{employeeLabel ? `@${employeeLabel}` : t("autopilot.agents.sourceDirect")}</span>
            </span>
            {summaryParts.length > 0 && (
              <span className="text-muted-foreground">{summaryParts.join(" · ")}</span>
            )}
            {employeeId && (
              <Link
                to={`/w/${encodeURIComponent(draft.workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(employeeId)}`}
                className="inline-flex items-center gap-1 font-medium text-console-action hover:underline"
              >
                <span>{t("managedDetail.editEmployee")}</span>
                <ExternalLink className="size-3" aria-hidden="true" />
              </Link>
            )}
            <Button type="button" variant="ghost" size="xs" disabled={busy} onClick={openSwitchDialog}>
              {t("managedDetail.switchEmployee")}
            </Button>
            {missingEnvKeys.length > 0 ? (
              <Button
                type="button"
                variant="outline"
                size="xs"
                className="border-warning/40 bg-warning-soft text-foreground"
                disabled={busy}
                onClick={() => onOpenCredentials?.(missingEnvKeys)}
              >
                <AlertTriangle className="size-3.5 text-warning" aria-hidden="true" />
                {t("managedDetail.credentialsMissing", { count: missingEnvKeys.length })}
              </Button>
            ) : hasWorkspaceMcps ? (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="text-muted-foreground"
                disabled={busy}
                onClick={() => onOpenCredentials?.([])}
              >
                <CheckCircle2 className="size-3.5 text-success" aria-hidden="true" />
                {t("managedDetail.credentialsReady")}
              </Button>
            ) : null}
          </span>
        }
        actions={
          <>
            <Button type="button" variant="outline" disabled={busy} onClick={() => setApiDialogOpen(true)}>
              <Terminal className="size-4" aria-hidden="true" />
              {t("managedDetail.apiAccess")}
            </Button>
            <Button type="button" disabled={busy || !ready} onClick={() => setStartDialogOpen(true)}>
              <Play className="size-4" aria-hidden="true" />
              {t("managedDetail.startSession")}
            </Button>
            {canDelete && (
              <Button type="button" variant="destructive-ghost" disabled={busy} onClick={onDelete}>
                <Trash2 className="size-4" aria-hidden="true" />
                {t("autopilot.agents.actionDelete")}
              </Button>
            )}
          </>
        }
      />

      <Tabs activationMode="manual" value={tab} onValueChange={(value) => onTab(managedAgentTab(value))}>
        <div className="flex flex-wrap items-center justify-between gap-x-4 border-b border-border">
          <TabsList variant="underline" className="border-0" aria-label={t("autopilot.agents.simplifiedTitle")}>
            <TabsTrigger value="triggers" variant="underline" disabled={busy}>
              <span>{t("managedDetail.triggers")}</span>
              <span className="ml-1.5 text-xs text-muted-foreground tabular-nums">{triggerCount}</span>
            </TabsTrigger>
            <TabsTrigger value="sessions" variant="underline" disabled={busy}>
              <span>{t("managedDetail.sessions")}</span>
              <span className="ml-1.5 text-xs text-muted-foreground tabular-nums">{sessionCount}</span>
            </TabsTrigger>
          </TabsList>
          <span className="py-2 text-xs text-muted-foreground">{t("managedDetail.liveSyncHint")}</span>
        </div>

        {feedback}

        <TabsContent value="triggers" className="pt-6">
          <PageSection variant="plain" sectionId="agent-triggers">
            <ManagedAgentTriggersTable
              workspaceId={draft.workspaceId}
              draft={draft}
              busy={busy}
              onSaveTriggers={onSaveTriggers ?? (async () => draft)}
              onToggleIM={onToggleIM ?? (async () => undefined)}
              onAgentUpdated={onAgentUpdated ?? (() => undefined)}
            />
          </PageSection>
        </TabsContent>

        <TabsContent value="sessions" className="pt-6">
          <PageSection variant="plain" sectionId="agent-sessions">
            <QueryState
              query={sessionsQuery}
              isEmpty={sessionCount === 0}
              empty={{
                title: t("autopilot.sessions.empty"),
                action: (
                  <Button type="button" size="sm" disabled={!ready} onClick={() => setStartDialogOpen(true)}>
                    <Play className="size-4" aria-hidden="true" />
                    {t("managedDetail.startSession")}
                  </Button>
                ),
              }}
            >
              <Table className="min-w-180 text-xs">
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("autopilot.sessions.colSession")}</TableHead>
                    <TableHead>{t("autopilot.sessions.colChannel")}</TableHead>
                    <TableHead>{t("autopilot.sessions.colStatus")}</TableHead>
                    <TableHead>{t("autopilot.sessions.colUpdated")}</TableHead>
                    <TableHead className="w-32 text-right">{t("autopilot.sessions.colActions")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(sessionsQuery.data ?? []).map((s) => {
                    const badge = MANAGED_SESSION_STATUS_BADGE[s.status];
                    return (
                      <TableRow key={s.id}>
                        <TableCell className="min-w-52 whitespace-normal">
                          <Link
                            to={href(`sessions/${s.id}`)}
                            className="block font-medium text-foreground hover:underline focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft"
                          >
                            {s.summary?.trim() || t("autopilot.sessions.noSummary")}
                          </Link>
                          <div className="mt-0.5 text-muted-foreground">
                            <IdCell id={s.id} />
                          </div>
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          <SessionChannelLabel channel={s.channel} />
                        </TableCell>
                        <TableCell>
                          <Badge tone={badge?.tone ?? "default"}>{badge ? t(badge.label) : s.status}</Badge>
                        </TableCell>
                        <TableCell className="whitespace-nowrap text-muted-foreground">
                          {formatDateTime(language, s.updatedAt)}
                        </TableCell>
                        <TableCell className="text-right">
                          <TableActions>
                            <TableActionButton asChild>
                              <Link to={href(`sessions/${s.id}`)}>
                                <MessageSquare aria-hidden="true" />
                                {t("autopilot.triggers.continueChat")}
                              </Link>
                            </TableActionButton>
                          </TableActions>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </QueryState>
          </PageSection>
        </TabsContent>
      </Tabs>

      {apiDialogOpen && (
        <Dialog
          open
          title={t("managedDetail.apiAccess")}
          busy={busy}
          closeDisabled={busy}
          onClose={() => setApiDialogOpen(false)}
          className="w-[min(48rem,calc(100vw-2rem))]"
        >
          <OpenApiChannelForm workspaceId={draft.workspaceId} draft={draft} onPatchChannels={handlePatchChannels} nested />
        </Dialog>
      )}

      {startDialogOpen && (
        <Dialog
          open
          title={t("autopilot.sessions.dialogTitle")}
          busy={createSession.isPending}
          closeDisabled={createSession.isPending}
          onClose={() => setStartDialogOpen(false)}
          footer={
            <>
              <Button type="button" variant="ghost" disabled={createSession.isPending} onClick={() => setStartDialogOpen(false)}>
                {t("autopilot.sessions.dialogCancel")}
              </Button>
              <SaveButton form="detail-start-session-form" pending={createSession.isPending} disabled={!initialMessage.trim()}>
                {t("autopilot.sessions.dialogSubmit")}
              </SaveButton>
            </>
          }
        >
          <form id="detail-start-session-form" onSubmit={handleStartSession} className="grid gap-4">
            <PageFormField label={t("autopilot.sessions.dialogMessage")} htmlFor="detail-session-msg">
              <Textarea
                id="detail-session-msg"
                rows={3}
                placeholder={t("autopilot.sessions.dialogMessagePlaceholder")}
                value={initialMessage}
                onChange={(e) => setInitialMessage(e.target.value)}
              />
            </PageFormField>
            {createSession.isError && (
              <p role="alert" className="text-xs text-destructive">{describeError(createSession.error, { t }).message}</p>
            )}
          </form>
        </Dialog>
      )}

      {switchDialogOpen && (
        <Dialog
          open
          title={t("managedDetail.switchDialogTitle")}
          busy={busy}
          closeDisabled={busy}
          onClose={() => setSwitchDialogOpen(false)}
          footer={
            <>
              <Button type="button" variant="ghost" disabled={busy} onClick={() => setSwitchDialogOpen(false)}>
                {t("common.cancel")}
              </Button>
              <SaveButton form="switch-managed-employee-form" pending={busy} disabled={busy || !switchName.trim()}>
                {t("common.save")}
              </SaveButton>
            </>
          }
        >
          <form id="switch-managed-employee-form" onSubmit={(e) => void handleSwitchSubmit(e)} className="grid gap-4">
            <p className="text-xs text-muted-foreground">{t("managedDetail.switchDialogDesc")}</p>
            <PageFormField label={t("autopilot.editor.name")} htmlFor="switch-ma-name">
              <Input
                id="switch-ma-name"
                value={switchName}
                onChange={(e) => setSwitchName(e.target.value)}
              />
            </PageFormField>
            <PageFormField label={t("autopilot.create.employeeLabel")}>
              <SelectControl
                ariaLabel={t("autopilot.create.employeeLabel")}
                value={switchEmployeeId}
                placeholder={t("autopilot.create.employeePlaceholder")}
                options={employees.map((emp) => ({ value: emp.id, label: emp.name }))}
                onChange={(nextId) => setSwitchEmployeeId(nextId)}
              />
            </PageFormField>
            {hasWorkspaceMcps && (
              <div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setSwitchDialogOpen(false);
                    onOpenCredentials?.(missingEnvKeys);
                  }}
                >
                  <KeyRound className="size-3.5" aria-hidden="true" />
                  {t("autopilot.editor.mcpEnvConfigure")}
                </Button>
              </div>
            )}
          </form>
        </Dialog>
      )}
    </>
  );
}
