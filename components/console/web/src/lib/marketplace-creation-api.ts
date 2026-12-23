import { createMarketplaceAssetDraft, createPlatformSkillDraft, getSkillDraft, publishSkillDraft, saveSkillDraft, saveSkillDraftFile } from "./http-api";
import { LocalizedError } from "./i18n-errors";
import { parseCreationDefinition, type MarketplaceCreationInput } from "./marketplace-creation-source";
import { tryAutoInstallSkybotSkill } from "./skybot-capabilities-api";
import type { SkillDraftView } from "./types";
export type CreationResult = { id: string; name: string; href: string };
/** 分步保存失败保留回执；重试先核对当前版本，不能覆盖并发编辑。 */
export async function createFromAssistant(input: MarketplaceCreationInput & { id: string; source: string }, owner: string, retained: SkillDraftView | undefined, accept: (draft: SkillDraftView) => void): Promise<CreationResult> {
  const definition = parseCreationDefinition(input.kind, input.source);
  const base = `/w/${encodeURIComponent(input.workspaceId)}/marketplace`;
  if (input.kind !== "skill") {
    const asset = await createMarketplaceAssetDraft({ kind: input.kind, name: definition.name, displayName: definition.displayName, content: definition.content, scope: input.scope, workspaceId: input.workspaceId, idempotencyKey: input.id });
    return { id: asset.id, name: asset.name, href: `${base}/templates/${encodeURIComponent(asset.id)}?edit=1` };
  }
  const scope = input.scope === "public" ? "public" : "workspace_private";
  if (retained && (retained.name !== definition.name || retained.scope !== scope)) throw new LocalizedError("marketCreate.locked");
  let draft = retained ? await reconcileSkill(input.workspaceId, retained, input.source) : await createPlatformSkillDraft({ workspaceId: input.workspaceId, scope, name: definition.name, displayName: definition.name, owner, idempotencyKey: input.id });
  accept(draft);
  if (draft.files.find(file => file.path === "SKILL.md")?.content !== input.source) {
    draft = await saveSkillDraftFile({ workspaceId: input.workspaceId, capabilityId: draft.capabilityId, path: "SKILL.md", dataBase64: textBase64(input.source), expectedRevision: draft.revision });
    accept(draft);
  }
  draft = await saveSkillDraft({ workspaceId: input.workspaceId, capabilityId: draft.capabilityId, expectedRevision: draft.revision, scope });
  accept(draft);
  if (draft.validation?.valid !== false) {
    try {
      const published = await publishSkillDraft({ workspaceId: input.workspaceId, capabilityId: draft.capabilityId, expectedRevision: draft.revision, version: draft.validation?.version || "1.0.0" });
      draft = published.draft;
      accept(draft);
    } catch {
    }
  }
  await tryAutoInstallSkybotSkill(input.workspaceId, draft.capabilityId);
  return { id: draft.capabilityId, name: draft.name, href: `${base}/skills/${encodeURIComponent(draft.capabilityId)}?edit=1` };
}
async function reconcileSkill(workspaceId: string, retained: SkillDraftView, source: string): Promise<SkillDraftView> {
  const latest = await getSkillDraft({ workspaceId, capabilityId: retained.capabilityId });
  if (latest.capabilityId !== retained.capabilityId || latest.name !== retained.name || latest.scope !== retained.scope || latest.revision < retained.revision) throw new LocalizedError("marketCreate.retryConflict");
  if (latest.revision === retained.revision) return latest;
  // 新建任务只拥有 SKILL.md；任何额外文件或不同正文均交还已有编辑器处理。
  if (latest.files.length !== 1 || latest.files[0].path !== "SKILL.md" || latest.files[0].content !== source || latest.files[0].executable || retained.files.some(file => file.path !== "SKILL.md")) throw new LocalizedError("marketCreate.retryConflict");
  return latest;
}
function textBase64(source: string) {
  const bytes = new TextEncoder().encode(source);
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += 8192) binary += String.fromCharCode(...bytes.subarray(offset, offset + 8192));
  return btoa(binary);
}
