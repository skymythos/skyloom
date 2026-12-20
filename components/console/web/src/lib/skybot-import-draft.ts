import type { ClientDraftScope } from "./client-draft-scope";
import type { LocalImportPackage } from "./skybot-import-package";
import type { AssetImportProgress, MCPImportOptions } from "./skybot-import";

export type ProjectImportTarget =
  | { mode: "existing"; projectId: string }
  | { mode: "create"; projectName?: string };

type StagingInfo = {
  stagingId?: string;
  deviceName?: string;
  createdAt?: string;
  expiresAt?: string;
};

export type ImportResult = { assetId?: string; projectId?: string; conversationId?: string; error?: unknown };
type ImportDraft = {
  source?: LocalImportPackage;
  staging?: StagingInfo;
  fileName?: string;
  fileError?: unknown;
  stagingNotice?: { kind: "empty" | "error"; error?: unknown };
  awaitingPush: boolean;
  selected: Set<string>;
  options: Record<string, MCPImportOptions>;
  projectTargets: Record<string, ProjectImportTarget>;
  projectReviews: Record<string, string>;
  sessionProjectTargets: Record<string, string>;
  results: Record<string, ImportResult>;
  review?: string;
  inspectedId?: string;
  previewFiles?: Record<string, string>;
  previewModes?: Record<string, string>;
  busy: boolean;
};

const initialDraft = (): ImportDraft => ({
  awaitingPush: false,
  selected: new Set(),
  options: {},
  projectTargets: {},
  projectReviews: {},
  sessionProjectTargets: {},
  results: {},
  busy: false,
});

class ImportStore {
  state: ImportDraft = initialDraft();
  progress = new Map<string, AssetImportProgress>();
  autoApplied = new Set<string>();
  manualTouched = new Set<string>();
  autoStageChecked = false;
  fileRead = 0;
  private listeners = new Set<() => void>();
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener); }; };
  snapshot = () => this.state;
  update(change: Partial<ImportDraft>) { this.state = { ...this.state, ...change }; this.listeners.forEach(listener => listener()); }
  resetPackage(options?: { skipAutoStage?: boolean }) {
    this.progress.clear();
    this.autoApplied.clear();
    this.manualTouched.clear();
    if (options?.skipAutoStage) this.autoStageChecked = true;
    this.fileRead++;
    this.state = initialDraft();
    this.listeners.forEach(listener => listener());
  }
  clear() {
    this.autoStageChecked = false;
    this.resetPackage();
  }
}

const stores = new WeakMap<ClientDraftScope, Map<string, ImportStore>>();
export function skybotImportStore(scope: ClientDraftScope, ownerId: string) {
  let owners = stores.get(scope);
  if (!owners) {
    owners = new Map();
    stores.set(scope, owners);
    const captured = owners;
    scope.onClear(() => { captured.forEach(store => store.clear()); captured.clear(); stores.delete(scope); });
  }
  let store = owners.get(ownerId);
  if (!store) { store = new ImportStore(); owners.set(ownerId, store); }
  return store;
}

export function skybotImportConnectorHref(workspaceId: string, assetId: string) {
  const params = new URLSearchParams({ connector: `mcp:${assetId}`, from: "skybot-import" });
  return `/w/${encodeURIComponent(workspaceId)}/connectors?${params}`;
}

export function skybotImportReturn(scope: ClientDraftScope, userId: string, workspaceId: string, params: URLSearchParams) {
  if (!scope.isActive || scope.userId !== userId || scope.workspaceId !== workspaceId || params.get("from") !== "skybot-import") return undefined;
  const requested = params.get("connector");
  if (!requested?.startsWith("mcp:")) return undefined;
  const store = stores.get(scope)?.get(userId);
  const assetId = requested.slice(4);
  if (!assetId || !store?.state.source?.items.some(item => item.kind === "mcp" && store.state.results[item.id]?.assetId === assetId && !store.state.results[item.id]?.error)) return undefined;
  return `/w/${encodeURIComponent(workspaceId)}/my-ai?section=skybot&tab=import&importKind=mcp&importStatus=imported`;
}
