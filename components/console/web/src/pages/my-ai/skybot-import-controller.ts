import { useEffect, useMemo, useSyncExternalStore } from "react";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import { listChatProjects, type ChatProject } from "../../api/chat-projects";
import { skybotLocalConnectorClearImportStaging, skybotLocalConnectorGetImportStaging } from "../../api/generated/skybot-local-connector/skybot-local-connector";
import { canManageWorkspaceResource } from "../../lib/access";
import { useClientDraftScope, type ClientDraftScope } from "../../lib/client-draft-scope";
import { getSkillDraft, listMarketplaceAssets, listSkillDrafts } from "../../lib/http-api";
import { useCurrentIdentity } from "../../lib/auth-api";
import type { MessageKey } from "../../lib/i18n";
import { useI18n } from "../../components/use-i18n";
import { formatIdentityWorkspaceName } from "../../lib/workspace-name";
import { getLocalConnectorStatus, localConnectorQueryKey } from "../../lib/local-connector-api";
import { getPersonalInstructions } from "../../lib/personal-instructions";
import { importMCPConnection, localAssetName, mergeLocalInstructions, type MCPImportOptions } from "../../lib/skybot-import";
import {
  canMaintainExistingSkillDraft,
  compareLocalSkillWithDraft,
  computeImportDiffs,
  itemImportCategory,
  type ItemDiffInfo,
  type SkillComparison,
} from "../../lib/skybot-import-diff";
import { skybotImportStore, type ProjectImportTarget } from "../../lib/skybot-import-draft";
import { parseLocalImportManifest, readLocalImportFile, type LocalImportItem } from "../../lib/skybot-import-package";
import type { SkillDraftSummaryView, SkillDraftView } from "../../lib/types";
import { importFailureKey, importItemSaved, projectTargetKey, runImport } from "../../lib/skybot-import/runner";

export { importFailureKey, importItemSaved, projectTargetKey };
export type { ItemDiffInfo };
type Store = ReturnType<typeof skybotImportStore>;

export function mcpImportError(item: LocalImportItem, options?: MCPImportOptions): unknown {
  if (item.kind !== "mcp") return undefined;
  try { importMCPConnection(localAssetName(item), item.mcp, options); return undefined; }
  catch (error) { return error; }
}

export function isUnsupportedStdioMcp(item: LocalImportItem): boolean {
  return item.kind === "mcp" && item.mcp.transport === "stdio" && mcpImportError(item) !== undefined;
}

export function useSkyBotImportController(ownerId: string, workspaceId: string) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const scope = useClientDraftScope(workspaceId);
  const store = skybotImportStore(scope, ownerId);
  const state = useSyncExternalStore(store.subscribe, store.snapshot);
  const active = scope.isActive && (scope.userId === ownerId || scope.userId === "standalone");

  const items = state.source?.items ?? [];
  const hasPersonalInstructions = items.some(item => itemImportCategory(item) === "instructions");
  const hasProjectInstructions = items.some(item => itemImportCategory(item) === "project-instructions");
  const hasSkills = items.some(item => item.kind === "skill");
  const hasMcps = items.some(item => item.kind === "mcp");
  const hasSessions = items.some(item => item.kind === "session");

  const identity = useCurrentIdentity({ enabled: active });
  const connectorStatus = useQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    enabled: active && !state.source,
    retry: false,
  });
  const instructions = useQuery({
    queryKey: ["personal-instructions", "import", ownerId, workspaceId, scope.getSnapshot()],
    queryFn: ({ signal }) => getPersonalInstructions(ownerId, signal),
    enabled: active && hasPersonalInstructions,
    retry: false,
    gcTime: 0,
  });
  const chatProjects = useQuery({
    queryKey: ["chat-projects", "import", workspaceId, scope.getSnapshot()],
    queryFn: () => listChatProjects(workspaceId),
    enabled: active && (hasProjectInstructions || hasSessions),
    retry: false,
    gcTime: 0,
  });
  const skillDrafts = useQuery({
    queryKey: ["skill-drafts", "import", workspaceId, scope.getSnapshot()],
    queryFn: () => listSkillDrafts({ workspaceId }),
    enabled: active && hasSkills,
    retry: false,
    gcTime: 0,
  });
  const mcpAssets = useQuery({
    queryKey: ["marketplace-assets", "import", workspaceId, "mcp", scope.getSnapshot()],
    queryFn: () => listMarketplaceAssets({ scope: "workspace", workspaceId, kind: "mcp" }),
    enabled: active && hasMcps,
    retry: false,
    gcTime: 0,
  });

  const editableSkillMatches = useMemo(() => {
    const drafts = skillDrafts.data;
    if (!drafts || !identity.data) return [];
    const seen = new Set<string>();
    const result: SkillDraftSummaryView[] = [];
    for (const item of items) {
      if (item.kind !== "skill") continue;
      const matched = drafts.find(draft => draft.name === localAssetName(item));
      if (!matched || !canMaintainExistingSkillDraft(matched, identity.data, workspaceId) || seen.has(matched.capabilityId)) continue;
      seen.add(matched.capabilityId);
      result.push(matched);
    }
    return result;
  }, [items, skillDrafts.data, identity.data, workspaceId]);

  const skillDetailQueries = useQueries({
    queries: editableSkillMatches.map(summary => ({
      queryKey: ["skill-draft", "import", workspaceId, summary.capabilityId, scope.getSnapshot()],
      queryFn: () => getSkillDraft({ workspaceId, capabilityId: summary.capabilityId }),
      enabled: active && hasSkills,
      retry: false,
      gcTime: 0,
    })),
  });

  const skillDetailMap = useMemo(() => {
    const map = new Map<string, { data?: SkillDraftView; isPending: boolean; isError: boolean }>();
    editableSkillMatches.forEach((summary, index) => {
      const query = skillDetailQueries[index];
      if (query) map.set(summary.capabilityId, { data: query.data, isPending: query.isPending, isError: query.isError });
    });
    return map;
  }, [editableSkillMatches, skillDetailQueries]);

  const skillDiffTargets = useMemo(() => {
    const list: { item: Extract<LocalImportItem, { kind: "skill" }>; detail: SkillDraftView }[] = [];
    for (const item of items) {
      if (item.kind !== "skill" || !skillDrafts.data || !identity.data) continue;
      const summary = skillDrafts.data.find(draft => draft.name === localAssetName(item));
      if (!summary || !canMaintainExistingSkillDraft(summary, identity.data, workspaceId)) continue;
      const detail = skillDetailMap.get(summary.capabilityId)?.data;
      if (detail) list.push({ item, detail });
    }
    return list;
  }, [items, skillDrafts.data, identity.data, workspaceId, skillDetailMap]);

  const skillComparisonQueries = useQueries({
    queries: skillDiffTargets.map(({ item, detail }) => ({
      queryKey: ["skybot-import-skill-diff", item.id, detail.capabilityId, detail.revision, detail.updatedAt ?? ""],
      queryFn: () => compareLocalSkillWithDraft(item.archiveBase64, detail),
      enabled: active,
      retry: false,
      gcTime: 0,
    })),
  });

  const skillComparisonMap = useMemo(() => {
    const map = new Map<string, { data?: SkillComparison; isPending: boolean; isError: boolean }>();
    skillDiffTargets.forEach(({ item }, index) => {
      const query = skillComparisonQueries[index];
      if (query) map.set(item.id, { data: query.data, isPending: query.isPending, isError: query.isError });
    });
    return map;
  }, [skillDiffTargets, skillComparisonQueries]);

  const diffs = useMemo(() => computeImportDiffs({
    items,
    workspaceId,
    identity: { data: identity.data, isPending: identity.isPending, isError: identity.isError },
    instructions: { data: instructions.data, isPending: instructions.isPending, isError: instructions.isError },
    chatProjects: { data: chatProjects.data, isPending: chatProjects.isPending, isError: chatProjects.isError },
    skillDrafts: { data: skillDrafts.data, isPending: skillDrafts.isPending, isError: skillDrafts.isError },
    skillDetailMap,
    skillComparisonMap,
    mcpAssets: { data: mcpAssets.data, isPending: mcpAssets.isPending, isError: mcpAssets.isError },
    projectTargets: state.projectTargets,
    options: state.options,
  }), [items, workspaceId, identity.data, identity.isPending, identity.isError, instructions.data, instructions.isPending, instructions.isError, chatProjects.data, chatProjects.isPending, chatProjects.isError, skillDrafts.data, skillDrafts.isPending, skillDrafts.isError, skillDetailMap, skillComparisonMap, mcpAssets.data, mcpAssets.isPending, mcpAssets.isError, state.projectTargets, state.options]);

  // 自动勾选新增/可更新条目（历史会话最多自动预选前 5 条最新），保持无变化默认不勾选，禁选同名冲突条目。
  useEffect(() => {
    if (!state.source) return;
    let changed = false;
    const next = new Set(state.selected);
    let autoSelectedSessions = state.source.items.filter(item => item.kind === "session" && next.has(item.id)).length;
    for (const item of state.source.items) {
      if (importItemSaved(state.results[item.id])) continue;
      const diff = diffs.get(item.id);
      if (!diff) continue;
      if (diff.status === "conflict" || isUnsupportedStdioMcp(item)) {
        if (next.delete(item.id)) changed = true;
        continue;
      }
      if ((diff.status === "new" || diff.status === "updatable" || diff.status === "unchanged") && !store.autoApplied.has(item.id) && !store.manualTouched.has(item.id)) {
        store.autoApplied.add(item.id);
        if (item.kind === "session") {
          if (diff.status === "new" && autoSelectedSessions < 5 && !next.has(item.id)) {
            next.add(item.id);
            autoSelectedSessions++;
            changed = true;
          }
          continue;
        }
        if ((diff.status === "new" || diff.status === "updatable") && !next.has(item.id)) {
          next.add(item.id);
          changed = true;
        }
      }
    }
    if (changed) store.update({ selected: next });
  }, [state.source, state.selected, state.results, diffs, store]);

  // 处理 ?staged=latest 与首次挂载自动拉取未消费 staging。
  useEffect(() => {
    if (!active || state.busy) return;
    if (searchParams.get("staged") === "latest") {
      const next = new URLSearchParams(searchParams);
      next.delete("staged");
      setSearchParams(next, { replace: true });
      void loadStagedPackage(store, scope, true);
      return;
    }
    if (!state.source && !store.autoStageChecked) {
      store.autoStageChecked = true;
      void loadStagedPackage(store, scope, false);
    }
  }, [active, state.busy, state.source, searchParams, setSearchParams, store, scope]);

  // 唤起 Connector 推送后轻量轮询待审槽位。
  useEffect(() => {
    if (!active || state.source || !state.awaitingPush) return;
    const timer = window.setInterval(() => {
      void loadStagedPackage(store, scope, false);
    }, 2000);
    return () => window.clearInterval(timer);
  }, [active, state.source, state.awaitingPush, store, scope]);

  const selectable = items.filter(item => !importItemSaved(state.results[item.id]) && diffs.get(item.id)?.status !== "conflict" && !isUnsupportedStdioMcp(item));
  const pending = selectable.filter(item => state.selected.has(item.id));
  const hasAssets = pending.some(item => item.kind === "skill" || item.kind === "mcp");
  const canImportAssets = identity.data?.userId === ownerId && canManageWorkspaceResource(identity.data, workspaceId);
  const workspaceName = formatIdentityWorkspaceName(t, identity.data, workspaceId);
  const assetImportIssue: MessageKey | undefined = !hasAssets || canImportAssets ? undefined
    : identity.isPending ? "common.loading"
    : identity.isError ? "skybot.import.workspacePermissionUnknown" : "skybot.import.workspaceReadOnly";

  const incomingPersonal = pending.flatMap(item => item.kind === "instructions" && item.scope !== "project" ? [item.text] : []);
  const text = state.review ?? mergeLocalInstructions(instructions.data?.text ?? "", incomingPersonal);
  const tooLong = Array.from(text).length > 6000;

  const projectTextFor = (target: ProjectImportTarget, targetObj?: ChatProject) => {
    const key = projectTargetKey(target);
    if (state.projectReviews[key] !== undefined) return state.projectReviews[key];
    const groupTexts = pending
      .filter(entry => itemImportCategory(entry) === "project-instructions")
      .filter(entry => {
        const entryTarget = diffs.get(entry.id)?.targetProject;
        return entryTarget && projectTargetKey(entryTarget) === key;
      })
      .map(entry => (entry.kind === "instructions" ? entry.text : ""));
    return mergeLocalInstructions(targetObj?.instructions ?? "", groupTexts);
  };

  const projectTooLong = pending.some(item => {
    if (itemImportCategory(item) !== "project-instructions") return false;
    const diff = diffs.get(item.id);
    if (!diff?.targetProject) return false;
    return Array.from(projectTextFor(diff.targetProject, diff.targetProjectObj)).length > 16000;
  });

  const blocked = !active || state.busy;
  const owner = identity.data?.displayName || identity.data?.email || identity.data?.userId || ownerId;

  const sessionProjectIdFor = (item: LocalImportItem) => {
    if (item.kind !== "session") return "";
    if (item.id in state.sessionProjectTargets) return state.sessionProjectTargets[item.id] ?? "";
    const matched = diffs.get(item.id)?.matchedProject;
    const cwd = (item.session.cwd || item.projectPath || "").trim().replace(/[\\/]+$/, "");
    const matchedPath = (matched?.rootPath || "").trim().replace(/[\\/]+$/, "");
    return matched && cwd && matchedPath && cwd === matchedPath ? matched.id : "";
  };

  return {
    ...state, store, scope, ownerId, workspaceId, workspaceName, active, blocked,
    connectorStatus, instructions, chatProjects, skillDrafts, mcpAssets, diffs,
    selectable, pending, text, tooLong, projectTooLong, hasAssets, assetImportIssue, projectTextFor, sessionProjectIdFor,
    canSubmit: !blocked && !assetImportIssue && pending.length > 0 && (!incomingPersonal.length || Boolean(instructions.data && !tooLong)) && !projectTooLong,
    startAwaitingPush: () => { if (active && !state.busy) store.update({ awaitingPush: true, stagingNotice: undefined, fileError: undefined }); },
    cancelAwaitingPush: () => store.update({ awaitingPush: false }),
    checkStagingNow: () => loadStagedPackage(store, scope, true),
    uploadNewPackage: () => {
      store.resetPackage({ skipAutoStage: true });
      void skybotLocalConnectorClearImportStaging({}).catch(() => undefined);
    },
    selectFile: (files: FileList | null) => selectImportFile(store, scope, active, files?.item(0)),
    selectFiles: (files: File[]) => selectImportFile(store, scope, active, files[0]),
    toggleItems: (targetItems: LocalImportItem[], checked: boolean) => { if (!blocked) toggleImportItems(store, targetItems, diffs, checked); },
    changeOptions: (item: LocalImportItem, options: MCPImportOptions) => {
      if (!blocked && !store.progress.get(item.id)?.createKey) store.update({ options: { ...store.state.options, [item.id]: options } });
    },
    setProjectTarget: (item: LocalImportItem, target: ProjectImportTarget) => {
      if (blocked || store.progress.get(item.id)?.createKey) return;
      store.update({ projectTargets: { ...store.state.projectTargets, [item.id]: target } });
    },
    setProjectReview: (target: ProjectImportTarget, value: string) => {
      if (blocked) return;
      store.update({ projectReviews: { ...store.state.projectReviews, [projectTargetKey(target)]: value } });
    },
    setSessionProjectTarget: (item: LocalImportItem, projectId: string) => {
      if (blocked || store.progress.get(item.id)?.createKey) return;
      store.update({ sessionProjectTargets: { ...store.state.sessionProjectTargets, [item.id]: projectId } });
    },
    submit: () => runImport({
      store, scope, ownerId, owner, workspaceId, canImportAssets, client,
      instructions: instructions.data, text, diffs, projectTextFor,
      refetch: () => { void instructions.refetch(); },
    }),
  };
}

export type SkyBotImportController = ReturnType<typeof useSkyBotImportController>;

async function loadStagedPackage(store: Store, scope: ClientDraftScope, explicit: boolean) {
  if (!scope.isActive || store.state.busy) return;
  const revision = ++store.fileRead;
  const guard = scope.capture();
  try {
    const response = await skybotLocalConnectorGetImportStaging();
    scope.assertCurrent(guard);
    if (revision !== store.fileRead) return;
    if (!response.data.available || !response.data.manifest) {
      if (explicit) store.update({ awaitingPush: false, stagingNotice: { kind: "empty" } });
      return;
    }
    const source = parseLocalImportManifest(response.data.manifest);
    const fileName = response.data.deviceName?.trim()
      ? `${response.data.deviceName.trim()} · SkyBot`
      : "SkyBot";
    store.resetPackage({ skipAutoStage: true });
    store.update({
      source,
      staging: { stagingId: response.data.stagingId, deviceName: response.data.deviceName, createdAt: response.data.createdAt, expiresAt: response.data.expiresAt },
      fileName,
      inspectedId: source.items[0]?.id,
    });
  } catch (error) {
    if (revision === store.fileRead && guard() && explicit) store.update({ awaitingPush: false, stagingNotice: { kind: "error", error } });
  }
}

async function selectImportFile(store: Store, scope: ClientDraftScope, active: boolean, file?: File | null) {
  if (!file || !active || store.state.busy) return;
  store.resetPackage({ skipAutoStage: true });
  const revision = store.fileRead;
  const guard = scope.capture();
  try {
    const source = await readLocalImportFile(file);
    scope.assertCurrent(guard);
    if (revision === store.fileRead) store.update({ source, fileName: file.name, inspectedId: source.items[0]?.id });
  } catch (error) {
    if (revision === store.fileRead && guard()) store.update({ fileError: error });
  }
}

function toggleImportItems(store: Store, items: LocalImportItem[], diffs: Map<string, ItemDiffInfo>, checked: boolean) {
  const { selected, results } = store.state;
  const eligible = items.filter(item => !importItemSaved(results[item.id]) && diffs.get(item.id)?.status !== "conflict" && !isUnsupportedStdioMcp(item));
  const next = new Set(selected);
  let personalChanged = false;
  for (const item of eligible) {
    store.manualTouched.add(item.id);
    if (itemImportCategory(item) === "instructions" && selected.has(item.id) !== checked) personalChanged = true;
    if (checked) next.add(item.id); else next.delete(item.id);
  }
  store.update({ selected: next, ...(personalChanged ? { review: undefined } : {}) });
}
