import type { QueryClient } from "@tanstack/react-query";
import type { ChatProject } from "../../api/chat-projects";
import { skybotLocalConnectorClearImportStaging } from "../../api/generated/skybot-local-connector/skybot-local-connector";
import type { ClientDraftScope } from "../client-draft-scope";
import type { MessageKey } from "../i18n";
import { getPersonalInstructions, savePersonalInstructions } from "../personal-instructions";
import { importLocalAsset, importLocalSession, saveProjectInstructions } from "../skybot-import";
import { itemImportCategory, type ItemDiffInfo } from "../skybot-import-diff";
import { skybotImportStore, type ImportResult, type ProjectImportTarget } from "../skybot-import-draft";
import type { LocalImportItem } from "../skybot-import-package";

type Store = ReturnType<typeof skybotImportStore>;
type InstructionData = Awaited<ReturnType<typeof getPersonalInstructions>>;

export type ImportContext = {
  store: Store;
  scope: ClientDraftScope;
  ownerId: string;
  owner: string;
  workspaceId: string;
  canImportAssets: boolean;
  client: QueryClient;
  instructions?: InstructionData;
  text: string;
  diffs: Map<string, ItemDiffInfo>;
  projectTextFor: (target: ProjectImportTarget, targetObj?: ChatProject) => string;
  refetch: () => void;
};

export function importItemSaved(result?: ImportResult) { return result !== undefined && result.error === undefined; }
export function importFailureKey(error: unknown): MessageKey {
  return typeof error === "object" && error !== null && "status" in error && error.status === 409 ? "skybot.import.conflict" : "skybot.import.failed";
}
export function projectTargetKey(target: ProjectImportTarget): string {
  return target.mode === "existing" ? `existing:${target.projectId}` : `create:${target.projectName?.trim() || "Project"}`;
}

async function savePersonalImportedInstructions(context: ImportContext, pending: LocalImportItem[], assertCurrent: () => void) {
  const items = pending.filter(item => itemImportCategory(item) === "instructions");
  if (!items.length || !context.instructions) return;
  const { store, ownerId, text, instructions } = context;
  let result: ImportResult = {};
  try {
    assertCurrent();
    if (text !== instructions.text || !instructions.enabled) await savePersonalInstructions(ownerId, { text, enabled: true, expectedRevision: instructions.revision });
    assertCurrent();
    void context.client.invalidateQueries({ queryKey: ["personal-instructions"] });
  } catch (error) {
    assertCurrent();
    if (importFailureKey(error) === "skybot.import.conflict") { store.update({ review: undefined }); context.refetch(); }
    result = { error };
  }
  store.update({ results: { ...store.state.results, ...Object.fromEntries(items.map(item => [item.id, result])) } });
}

async function saveProjectImportedInstructions(context: ImportContext, pending: LocalImportItem[], assertCurrent: () => void) {
  const projectItems = pending.filter(item => itemImportCategory(item) === "project-instructions");
  if (!projectItems.length) return;
  const groups = new Map<string, { target: ProjectImportTarget; project?: ChatProject; items: LocalImportItem[] }>();
  for (const item of projectItems) {
    const diff = context.diffs.get(item.id);
    const target: ProjectImportTarget = diff?.targetProject ?? { mode: "create", projectName: item.projectName?.trim() || item.name };
    const key = projectTargetKey(target);
    const existing = groups.get(key);
    if (existing) existing.items.push(item);
    else groups.set(key, { target, project: diff?.targetProjectObj, items: [item] });
  }
  for (const [key, group] of groups) {
    const nextText = context.projectTextFor(group.target, group.project);
    let result: ImportResult;
    try {
      assertCurrent();
      const attempt = context.store.progress.get(`project:${key}`) ?? {};
      context.store.progress.set(`project:${key}`, attempt);
      const saved = await saveProjectInstructions({
        workspaceId: context.workspaceId,
        project: group.project,
        createName: group.target.mode === "create" ? group.target.projectName : undefined,
        instructions: nextText,
        progress: attempt,
        assertCurrent,
      });
      result = { projectId: saved.id };
    } catch (error) {
      assertCurrent();
      result = { error };
    }
    context.store.update({ results: { ...context.store.state.results, ...Object.fromEntries(group.items.map(item => [item.id, result])) } });
  }
}

async function saveImportedAssets(context: ImportContext, pending: LocalImportItem[], assertCurrent: () => void) {
  const { store } = context;
  for (const item of pending) {
    if (item.kind !== "skill" && item.kind !== "mcp") continue;
    let result: ImportResult;
    try {
      assertCurrent();
      const attempt = store.progress.get(item.id) ?? {};
      store.progress.set(item.id, attempt);
      const existingMCP = item.kind === "mcp" ? context.diffs.get(item.id)?.existingMCP : undefined;
      result = { assetId: await importLocalAsset(item, context.workspaceId, attempt, assertCurrent, store.state.options[item.id], context.owner, existingMCP) };
      assertCurrent();
    } catch (error) { assertCurrent(); result = { error }; }
    store.update({ results: { ...store.state.results, [item.id]: result } });
  }
}

async function saveImportedSessions(context: ImportContext, pending: LocalImportItem[], assertCurrent: () => void) {
  const { store } = context;
  for (const item of pending) {
    if (item.kind !== "session") continue;
    let result: ImportResult;
    try {
      assertCurrent();
      const attempt = store.progress.get(item.id) ?? {};
      store.progress.set(item.id, attempt);
      const explicitProject = item.id in store.state.sessionProjectTargets ? store.state.sessionProjectTargets[item.id] : undefined;
      const matched = context.diffs.get(item.id)?.matchedProject;
      const cwd = (item.session.cwd || item.projectPath || "").trim().replace(/[\\/]+$/, "");
      const matchedPath = (matched?.rootPath || "").trim().replace(/[\\/]+$/, "");
      const projectId = explicitProject ?? (matched && cwd && matchedPath && cwd === matchedPath ? matched.id : "");
      result = { conversationId: await importLocalSession(item, context.workspaceId, attempt, assertCurrent, projectId) };
      assertCurrent();
    } catch (error) { assertCurrent(); result = { error }; }
    store.update({ results: { ...store.state.results, [item.id]: result } });
  }
}

export async function runImport(context: ImportContext) {
  const { store, scope } = context;
  if (store.state.busy || !scope.isActive) return;
  const pending = store.state.source?.items.filter(item => store.state.selected.has(item.id) && !importItemSaved(store.state.results[item.id]) && context.diffs.get(item.id)?.status !== "conflict") ?? [];
  const hasPersonal = pending.some(item => itemImportCategory(item) === "instructions");
  if (!pending.length || (hasPersonal && (!context.instructions || Array.from(context.text).length > 6000))) return;
  if (!context.canImportAssets && pending.some(item => item.kind === "skill" || item.kind === "mcp")) return;
  const captured = scope.capture();
  const assertCurrent = () => scope.assertCurrent(captured);
  store.update({ busy: true });
  try {
    await savePersonalImportedInstructions(context, pending, assertCurrent);
    await saveProjectImportedInstructions(context, pending, assertCurrent);
    await saveImportedAssets(context, pending, assertCurrent);
    await saveImportedSessions(context, pending, assertCurrent);
    if (captured() && pending.every(item => importItemSaved(store.state.results[item.id]))) {
      await skybotLocalConnectorClearImportStaging({}).catch(() => undefined);
    }
  } finally {
    if (captured()) {
      store.update({ busy: false });
      for (const key of ["chat-projects", "chat-conversations", "conversations", "marketplace-assets", "capabilities", "skill-drafts", "skill-draft", "composer-mcp", "connector-mcp-catalog", "skybot-marketplace-skills", "agent-capability-catalog"]) {
        void context.client.invalidateQueries({ queryKey: [key] });
      }
    }
  }
}
