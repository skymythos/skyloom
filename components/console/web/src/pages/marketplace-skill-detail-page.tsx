import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RefreshCw, Sparkles } from "lucide-react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { CapabilityReferencingAgentsPanel } from "../components/capability-referencing-agents-panel";
import { PageBackLink, MarketplacePageFrame as PageFrame, PageHeader, PageState } from "../components/product/page";
import { ResourceAudit } from "../components/resource-audit";
import { SkillFileBrowser } from "../components/skill-file-browser";
import { SkillSourceAuthorization } from "../components/skill-source-authorization";
import { SkybotInstallButton } from "../components/skybot-install-button";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { canDeleteCapability, canMaintainCapability } from "../lib/access";
import { useCapabilityAgentReferences } from "../lib/capability-agent-references";
import {
  deleteCapability, deleteSkillDraft, getSkillDraft, getSkillReleaseBundle,
  listCapabilities, listSkillDrafts, listSkillSources,
  restoreSkillDraft, syncSkillSources,
} from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { hasPlatformPermission } from "../lib/permissions";
import { formatDisplayVersion } from "../lib/format-version";
import { safeWorkspaceReturnTo } from "../lib/marketplace-catalog-helpers";
import { isAutoSavedSnapshotVersion, useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import { CapabilityDeleteActions, capabilityDeletePayload } from "./capability-delete-actions";
import { MarketplaceSkillAssetDetail } from "./marketplace-skill-asset-detail";
import { SkillSystemSettings } from "./skill-system-settings";
import { SkillWorkspace, type SkillDraftView } from "./skill-workspace";

export function MarketplaceSkillDetailPage() {
  const { t } = useI18n();
  const { workspaceId = "", capabilityId = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const client = useQueryClient();
  const [editing, setEditing] = useState<SkillDraftView | null>(null);
  const [tab, setTab] = useState(() => (params.get("tab") === "agents" ? "agents" : "files"));

  useEffect(() => {
    setTab(params.get("tab") === "agents" ? "agents" : "files");
  }, [capabilityId, params]);

  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const agentRefs = useCapabilityAgentReferences(workspaceId);
  const catalog = useQuery({ queryKey: ["capabilities", workspaceId, "skill", "with-deprecated"], queryFn: () => listCapabilities({ workspaceId, kind: "skill", includeDeprecated: true }), retry: false });
  const drafts = useQuery({ queryKey: ["skill-drafts", workspaceId], queryFn: () => listSkillDrafts({ workspaceId }), retry: false });
  const item = catalog.data?.find((candidate) => candidate.id === capabilityId);
  const summary = drafts.data?.find((candidate) => candidate.capabilityId === capabilityId);
  const sourceWorkspaceId = item?.workspaceId || summary?.workspaceId || workspaceId;
  const draft = useQuery({ queryKey: ["skill-draft", sourceWorkspaceId, capabilityId], queryFn: () => getSkillDraft({ workspaceId: sourceWorkspaceId, capabilityId }), enabled: Boolean(summary), retry: false });
  const sources = useQuery({ queryKey: ["skill-sources", workspaceId], queryFn: () => listSkillSources({ workspaceId }), enabled: Boolean(item), retry: false });
  const source = sources.data?.find((candidate) => candidate.capabilityId === capabilityId);
  const latestRelease = item?.releases.find((candidate) => candidate.version === item.tags.latest);
  const previewRelease = item?.tags.preview ? item.releases.find((candidate) => candidate.version === item.tags.preview) : undefined;
  const release = previewRelease ?? latestRelease ?? item?.releases[0];
  const publishedVersions = (item?.releases ?? [])
    .filter((candidate) => !candidate.yankedAt && !isAutoSavedSnapshotVersion(candidate.version))
    .map((candidate) => candidate.version);
  const latestFormalVersion = publishedVersions[0];
  const bundle = useQuery({ queryKey: ["skill-release-bundle", workspaceId, capabilityId, release?.version], queryFn: () => getSkillReleaseBundle({ workspaceId, capabilityId, version: release!.version }), enabled: Boolean(release), retry: false });

  const restore = useMutation({
    mutationFn: () => (summary ? getSkillDraft({ workspaceId: sourceWorkspaceId, capabilityId }) : restoreSkillDraft({ workspaceId: sourceWorkspaceId, scope: item!.scope, name: item!.name })),
    onSuccess: (value) => {
      setEditing(value);
      void client.invalidateQueries({ queryKey: ["skill-drafts", workspaceId] });
    },
  });
  const sync = useMutation({
    mutationFn: () => syncSkillSources({ workspaceId, sourceIds: source ? [source.id] : [] }),
    onSuccess: () => { void sources.refetch(); void catalog.refetch(); },
  });

  const scope = item?.scope ?? summary?.scope;
  const originWorkspaceId = item?.workspaceId || summary?.workspaceId || source?.workspaceId;
  const ownerUserId = item?.ownerUserId ?? summary?.ownerUserId ?? source?.ownerUserId;
  const canManage = canMaintainCapability(identity.data, { scope, workspaceId: originWorkspaceId, ownerUserId });
  const canDelete = canDeleteCapability(identity.data, { scope, workspaceId: originWorkspaceId, ownerUserId });
  const canManageSystem = hasPlatformPermission(identity.data, "platform.capabilities:manage");
  const showSystemSettings = item?.scope === "public" && Boolean(latestRelease);
  const returnTo = safeWorkspaceReturnTo(workspaceId, params.get("returnTo"));
  const back = returnTo ?? `/w/${workspaceId}/marketplace?type=skill&scope=${scope === "public" ? "public" : "workspace"}`;
  const handleDeleted = () => {
    void client.invalidateQueries({ queryKey: ["capabilities", workspaceId, "skill"] });
    void client.invalidateQueries({ queryKey: ["skill-drafts", workspaceId] });
    void client.invalidateQueries({ queryKey: ["skill-draft", sourceWorkspaceId, capabilityId] });
    navigate(back);
  };
  const editor = canManage ? (editing ?? (params.get("edit") === "1" ? draft.data : undefined)) : undefined;
  useEffect(() => {
    if (params.get("edit") === "1" && canManage && !editing && !summary && item && drafts.isSuccess && !restore.isPending && !restore.isError && !restore.isSuccess) {
      restore.mutate();
    }
  }, [canManage, drafts.isSuccess, editing, item, params, restore, summary]);
  const closeEditor = () => {
    setEditing(null);
    setParams((previous) => {
      const next = new URLSearchParams(previous);
      next.delete("edit");
      return next;
    }, { replace: true });
    void catalog.refetch();
    void drafts.refetch();
    if (release) void bundle.refetch();
  };

  if (editor) return <PageFrame variant="workbench"><SkillWorkspace workspaceId={sourceWorkspaceId} initialDraft={editor} currentVersion={release?.version} publishedVersions={publishedVersions} onPublished={() => { void catalog.refetch(); void drafts.refetch(); if (release) void bundle.refetch(); }} canDelete={canDelete} onDeleted={handleDeleted} onClose={closeEditor} /></PageFrame>;
  if (catalog.isSuccess && drafts.isSuccess && !item && !summary) return <MarketplaceSkillAssetDetail />;

  const backLabel = returnTo ? t("marketplace.backToPrevious") : t("skill.marketplaceSkillDetailPage.backToSkill");
  const unavailable = catalog.isLoading || drafts.isLoading ? (
    <PageState kind="loading" title={t("skill.marketplaceSkillDetailPage.loadingSkill")} />
  ) : catalog.isError || drafts.isError ? (
    <PageState kind="error" title={t("skill.marketplaceSkillDetailPage.theSkillCatalogIsUnavailableTryAgainLater")} />
  ) : !item && !summary ? (
    <PageState kind="error" title={t("skill.marketplaceSkillDetailPage.unableToLoadTheSkillItMayNotExist")} />
  ) : null;

  if (unavailable) return <PageFrame variant="workbench" className="overflow-auto"><div className="mb-2"><PageBackLink to={back}>{backLabel}</PageBackLink></div>{unavailable}</PageFrame>;

  const referencingAgents = agentRefs.forCapability({
    kind: "skill",
    ids: [capabilityId],
    names: [item?.name ?? summary?.name ?? "", item?.displayName ?? summary?.displayName ?? ""].filter(Boolean),
  });

  const skillName = item?.displayName || summary?.displayName || item?.name || summary?.name || "";
  const isPreviewVersion = Boolean(release?.version && isAutoSavedSnapshotVersion(release.version));
  const editParams = new URLSearchParams({ edit: "1" });
  if (returnTo) editParams.set("returnTo", returnTo);
  const editHref = `/w/${encodeURIComponent(workspaceId)}/marketplace/skills/${encodeURIComponent(capabilityId)}?${editParams}`;
  const confirmDelete = () => summary
    ? deleteSkillDraft({ workspaceId: sourceWorkspaceId, capabilityId, expectedRevision: summary.revision })
    : deleteCapability(capabilityDeletePayload(item!));

  return (
    <PageFrame variant="workbench" className="overflow-auto">
      <PageHeader
        back={{ label: backLabel, to: back }}
        title={<><Sparkles size={20} aria-hidden="true" /><span className="min-w-0 break-words">{skillName}</span></>}
        meta={<span>{t(scope === "public" ? "skill.lifecycle.public" : "skill.lifecycle.workspace")} · {item?.ownerDisplayName || summary?.ownerDisplayName || resolveActor(item?.owner || summary?.owner)}{release?.version ? (isPreviewVersion ? <> · {latestFormalVersion ? <><span title={latestFormalVersion}>{formatDisplayVersion(latestFormalVersion)}</span> <Badge tone="warning">{t("skill.lifecycle.hasUnpublishedChangesBadge")}</Badge></> : <Badge tone="warning">{t("skill.lifecycle.unpublishedDraftBadge")}</Badge>}{canManage && source?.type !== "git" && <Link className="ml-1.5 font-medium text-console-action hover:underline" to={editHref}>{t("skill.marketplaceSkillDetailPage.publishPreviewAction")}</Link>}</> : <> · <span title={release.version}>{formatDisplayVersion(release.version)}</span></>) : null}</span>}
        actions={(release || canManage || canDelete) ? (
          <>
            {release && <SkybotInstallButton kind="skill" id={capabilityId} name={skillName} workspaceId={workspaceId} />}
            {canManage && (source?.type === "git" ? (
              <><SkillSourceAuthorization workspaceId={workspaceId} source={source} /><Button variant="outline" size="sm" disabled={sync.isPending} onClick={() => sync.mutate()}><RefreshCw size={14} aria-hidden="true" />{t("skill.marketplaceSkillDetailPage.syncRepository")}</Button></>
            ) : (
              <Button variant="outline" size="sm" disabled={restore.isPending} onClick={() => restore.mutate()}>{t("skill.lifecycle.edit")}</Button>
            ))}
            {canDelete && (
              <CapabilityDeleteActions
                resourceName={skillName}
                resourceId={capabilityId}
                onConfirmDelete={confirmDelete}
                onDeleted={handleDeleted}
              />
            )}
          </>
        ) : undefined}
      />
      {(restore.isError || sync.isError) && <p role="alert" className="pb-3 text-xs text-destructive">{t("skill.marketplaceSkillDetailPage.operationFailedCheckPermissionsAndResourceStatusThenTry")}</p>}
      <ResourceAudit hideCreator createdAt={item?.createdAt ?? summary?.createdAt} updatedBy={item?.updatedByDisplayName || summary?.updatedByDisplayName || resolveActor(item?.updatedBy ?? summary?.updatedBy)} updatedAt={item?.updatedAt ?? summary?.updatedAt} />
      <Tabs value={tab} onValueChange={setTab} className="flex min-h-0 flex-1 flex-col">
        <TabsList variant="underline" aria-label={t("skill.marketplaceSkillDetailPage.skillDetailView")}>
          <TabsTrigger variant="underline" value="files">{t("skill.marketplaceSkillDetailPage.filesAndInstructions")}</TabsTrigger>
          <TabsTrigger variant="underline" value="agents" className="gap-1.5">
            <span>{t("marketplace.referencingAgents")}</span>
            {referencingAgents.length > 0 && <Badge tone="muted">{referencingAgents.length}</Badge>}
          </TabsTrigger>
          {showSystemSettings && <TabsTrigger variant="underline" value="system">{t("skill.marketplaceSkillDetailPage.systemSettings")}</TabsTrigger>}
        </TabsList>
        <TabsContent value="files" className="mt-3 flex min-h-120 min-w-0 flex-1 flex-col data-[state=inactive]:hidden">
          {bundle.isLoading || draft.isLoading ? (
            <p role="status" className="p-4 text-xs">{t("skill.marketplaceSkillDetailPage.loadingFiles")}</p>
          ) : bundle.isError || draft.isError ? (
            <p role="alert" className="p-4 text-xs text-destructive">{t("skill.marketplaceSkillDetailPage.unableToLoadFilesRefreshAndTryAgain")}</p>
          ) : (
            <>
              <SkillFileBrowser resourceId={`${capabilityId}/${release?.version || "current"}`} files={draft.data?.files ?? bundle.data?.files ?? []} />
              {source && <p className="mt-3 text-xs text-muted-foreground">{t("catalog.sentences.marketplace_skill_detail_page.git57", { value0: source.repository, value1: source.ref, value2: source.discoveryRoot })}</p>}
            </>
          )}
        </TabsContent>
        <TabsContent value="agents" className="min-h-0 min-w-0 flex-1 overflow-auto">
          <CapabilityReferencingAgentsPanel agents={referencingAgents} workspaceId={workspaceId} identity={identity.data} isLoading={agentRefs.isLoading} />
        </TabsContent>
        {showSystemSettings && latestRelease && (
          <TabsContent value="system" className="min-w-0">
            <SkillSystemSettings key={capabilityId} capabilityId={capabilityId} displayName={item?.displayName || item?.name || "Skill"} description={bundle.data?.summary?.metadata?.description || ""} canManage={canManageSystem} onViewFiles={() => setTab("files")} />
          </TabsContent>
        )}
      </Tabs>
    </PageFrame>
  );
}
