export type CandidateSourceNormalizer = (kind: PlatformResourceKind, source: string) => string;

export type PlatformResourceKind = "employee" | "managed_agent" | "skill" | "flow" | "worknode";
export type PlatformResourceScope = "workspace" | "public";

/** 工具只提供候选；未保存正文和版本由所属会话的草稿宿主持有。 */
export interface PlatformResourceCandidate {
  resourceKind: PlatformResourceKind;
  draftId: string;
  baseRevision: number;
  source: string;
  scope: PlatformResourceScope;
  parentDraftId?: string;
}

/** 标识来自正式创建接口的回执，卡片完成状态仍须服务端核实。 */
export interface PlatformResourceResult {
  resourceKind: PlatformResourceKind;
  resourceId: string;
  link?: string;
  receipt?: Record<string, unknown>;
}

export interface PlatformResourceFormProps {
  workspaceId: string;
  draftId: string;
  kind: PlatformResourceKind;
  source: string;
  scope: PlatformResourceScope;
  revision: number;
  disabled?: boolean;
  onChange: (source: string, scope?: PlatformResourceScope) => void;
  onCreated: (result: PlatformResourceResult) => void;
  onBusyChange: (busy: boolean) => void;
  onCancel: () => void;
}

export interface PlatformResourceDraft extends PlatformResourceCandidate {
  summary?: string;
  originProposalId: string;
  originRevision: number;
  revision: number;
  userEdited: boolean;
  seen: string[];
  pending?: { proposalId: string; candidate: PlatformResourceCandidate; reviewRevision: number };
  status: "editing" | "receipt_pending" | "complete";
  result?: PlatformResourceResult;
  parentRevision?: number;
}

const kinds: PlatformResourceKind[] = ["employee", "managed_agent", "skill", "flow", "worknode"];
const identifier = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;
const record = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);
const validId = (value: unknown): value is string => typeof value === "string" && identifier.test(value);
const revision = (value: unknown, minimum = 0) => Number.isSafeInteger(value) && Number(value) >= minimum;

function candidateIdentity(value: Record<string, unknown>) {
  if (!kinds.includes(value.resourceKind as PlatformResourceKind) || !validId(value.draftId)) return false;
  if (value.scope !== "workspace" && value.scope !== "public") return false;
  return value.parentDraftId === undefined || validId(value.parentDraftId) && value.parentDraftId !== value.draftId;
}

export function resourceCandidate(value: unknown, normalize?: CandidateSourceNormalizer): PlatformResourceCandidate | undefined {
  if (!record(value) || !candidateIdentity(value) || !revision(value.baseRevision)) return;
  if (typeof value.source !== "string" || new TextEncoder().encode(value.source).length > 32768) return;
  const source = normalize ? normalize(value.resourceKind as PlatformResourceKind, value.source) : value.source;
  return { ...(value as unknown as PlatformResourceCandidate), source };
}

/** 候选只有在相同基点且没有人工编辑时自动采用；迟到结果进入审核区。 */
export function receiveResourceCandidate(drafts: PlatformResourceDraft[], proposalId: string, proposalRevision: number, candidate: PlatformResourceCandidate): PlatformResourceDraft[] {
  const current = drafts.find(item => item.draftId === candidate.draftId);
  if (!current) {
    if (candidate.baseRevision !== 0 || candidate.draftId !== proposalId) return drafts;
    const parent = drafts.find(item => item.draftId === candidate.parentDraftId);
    return [...drafts, { ...candidate, originProposalId: proposalId, originRevision: proposalRevision, revision: 1, userEdited: false, seen: [proposalId], status: "editing", parentRevision: parent?.revision }];
  }
  if (current.resourceKind !== candidate.resourceKind || current.parentDraftId !== candidate.parentDraftId || current.status !== "editing" || current.seen.includes(proposalId)) return drafts;
  const next = { ...current, seen: [...current.seen, proposalId] };
  if (current.userEdited || current.revision !== candidate.baseRevision) next.pending = { proposalId, candidate, reviewRevision: current.revision };
  else Object.assign(next, { source: candidate.source, scope: candidate.scope, revision: current.revision + 1, pending: undefined });
  return drafts.map(item => item === current ? next : item);
}

export function editResourceDraft(drafts: PlatformResourceDraft[], id: string, source: string, scope?: PlatformResourceScope): PlatformResourceDraft[] {
  return drafts.map(item => item.draftId !== id || item.status !== "editing" || item.source === source && (!scope || item.scope === scope) ? item : {
    ...item, source, scope: scope ?? item.scope, revision: item.revision + 1, userEdited: true,
  });
}

export function reviewResourceCandidate(drafts: PlatformResourceDraft[], id: string, accept: boolean): PlatformResourceDraft[] {
  return drafts.map(item => {
    if (item.draftId !== id || item.status !== "editing" || !item.pending) return item;
    if (!accept) return { ...item, pending: undefined };
    if (item.pending.reviewRevision !== item.revision) return item;
    return { ...item, source: item.pending.candidate.source, scope: item.pending.candidate.scope, revision: item.revision + 1, pending: undefined, userEdited: false };
  });
}

export function resultResourceDraft(drafts: PlatformResourceDraft[], id: string, result: PlatformResourceResult): PlatformResourceDraft[] {
  return drafts.map(item => item.draftId !== id || item.resourceKind !== result.resourceKind || item.result ? item : { ...item, result, pending: undefined, status: "receipt_pending" });
}

/** 存储只恢复同标签页的未保存内容；创建事实须由服务端回执恢复。 */
export function restoreResourceDrafts(value: unknown, normalize?: CandidateSourceNormalizer): PlatformResourceDraft[] {
  if (!Array.isArray(value)) return [];
  const ids = new Set<string>();
  return value.filter((item): item is PlatformResourceDraft => {
    if (!record(item) || !validStoredDraft(item, normalize) || ids.has(String(item.draftId))) return false;
    ids.add(String(item.draftId));
    return true;
  });
}

function validStoredDraft(item: Record<string, unknown>, normalize?: CandidateSourceNormalizer) {
  if (!candidateIdentity(item) || item.originProposalId !== item.draftId || !revision(item.baseRevision)) return false;
  if (!revision(item.revision, 1) || !revision(item.originRevision, 1) || typeof item.userEdited !== "boolean") return false;
  if (typeof item.source !== "string" || new TextEncoder().encode(item.source).length > 1048576) return false;
  if (item.summary !== undefined && (typeof item.summary !== "string" || item.summary.length > 1000)) return false;
  return validStoredState(item) && validStoredPending(item, normalize);
}

function validStoredState(item: Record<string, unknown>) {
  if (!Array.isArray(item.seen) || !item.seen.every(validId)) return false;
  if (item.parentRevision !== undefined && !revision(item.parentRevision, 1)) return false;
  if (!["editing", "receipt_pending", "complete"].includes(String(item.status))) return false;
  if (item.status === "editing") return item.result === undefined;
  const result = item.result;
  if (!record(result) || result.resourceKind !== item.resourceKind || typeof result.resourceId !== "string" || !result.resourceId) return false;
  return result.link === undefined || typeof result.link === "string";
}

function validStoredPending(item: Record<string, unknown>, normalize?: CandidateSourceNormalizer) {
  if (item.pending === undefined) return true;
  const pending = item.pending;
  if (!record(pending) || !validId(pending.proposalId) || !revision(pending.reviewRevision, 1)) return false;
  const candidate = resourceCandidate(pending.candidate, normalize);
  return candidate?.draftId === item.draftId && candidate?.resourceKind === item.resourceKind && candidate?.parentDraftId === item.parentDraftId;
}
