import { parseDocument } from "yaml";
import type { Translator } from "./i18n";
import { LocalizedError } from "./i18n-errors";
import { currentTemplateDefinition } from "./template-definition";
export type MarketplaceCreationKind = "skill" | "flow" | "worknode";
export type MarketplaceCreationInput = { kind: MarketplaceCreationKind; scope: "workspace" | "public"; workspaceId: string };
export type CreationDefinition = { name: string; displayName: string; description: string; content: unknown };
const record = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);
const validName = (value: unknown): value is string => typeof value === "string" && /^[a-z][a-z0-9-]{0,62}$/.test(value);
function yaml(source: string): unknown {
  const document = parseDocument(source);
  if (document.errors.length) throw new LocalizedError("marketCreate.invalid");
  return document.toJS({ maxAliasCount: 0 });
}
/** 只解析候选数据；资源创建仍经过原有授权、校验与保存 API。 */
export function parseCreationDefinition(kind: MarketplaceCreationKind, source: string): CreationDefinition {
  if (new TextEncoder().encode(source).length > (kind === "skill" ? 1 : 2) * 1024 * 1024) throw new LocalizedError(kind === "skill" ? "marketCreate.skillTooLarge" : "marketCreate.tooLarge");
  if (kind === "skill") {
    const match = /^---\r?\n([\s\S]*?)\r?\n---\r?\n([\s\S]+)$/.exec(source.trim());
    if (!match) throw new LocalizedError("marketCreate.invalidSkill");
    const frontmatter = yaml(match[1]);
    if (!record(frontmatter) || !validName(frontmatter.name) || typeof frontmatter.description !== "string" || !frontmatter.description.trim() || !match[2].trim()) throw new LocalizedError("marketCreate.invalidSkill");
    return { name: frontmatter.name, displayName: frontmatter.name, description: frontmatter.description, content: source };
  }
  const value = yaml(source);
  if (!record(value) || value.apiVersion !== "fusion.io/v1alpha1" || value.kind !== (kind === "flow" ? "Flow" : "WorkNode") || !record(value.metadata) || !validName(value.metadata.name) || !record(value.spec)) throw new LocalizedError("marketCreate.invalidTemplate");
  if (kind === "flow" ? !Array.isArray(value.spec.worknodes) : !validWorkNodeSource(value.spec)) throw new LocalizedError("marketCreate.invalidTemplate");
  return { name: value.metadata.name, displayName: typeof value.spec.title === "string" && value.spec.title.trim() ? value.spec.title : value.metadata.name, description: typeof value.spec.description === "string" ? value.spec.description : "", content: currentTemplateDefinition(value) };
}
function validWorkNodeSource(spec: Record<string, unknown>): boolean {
  if (typeof spec.title === "string" && !spec.title.trim()) return false;
  if ("outputs" in spec) return false;
  if (spec.unitGate !== undefined && (typeof spec.unitGate !== "string" || !spec.unitGate.trim())) return false;
  if (spec.employee !== undefined) {
    if (typeof spec.prompt === "string" && spec.prompt.trim()) return false;
    if (typeof spec.model === "string" && spec.model.trim()) return false;
    return record(spec.employee) && typeof spec.employee.id === "string" && !!spec.employee.id.trim();
  }
  return typeof spec.prompt === "string" && !!spec.prompt.trim();
}

export { creationInstruction } from "./marketplace-creation-instruction";
/** 字段编辑只更新已有 YAML 路径，正文、引用和其余配置保持原样。 */
export function updateCreationMetadata(kind: MarketplaceCreationKind, source: string, patch: { name?: string; description?: string }): string {
  if (!readCreationMetadata(kind, source).editable) return source;
  try {
    const match = kind === "skill" ? /^---\r?\n([\s\S]*?)\r?\n---\r?\n([\s\S]*)$/.exec(source.trim()) : undefined;
    const document = parseDocument(match ? match[1] : source);
    if (document.errors.length) return source;
    if (patch.name !== undefined) document.setIn(kind === "skill" ? ["name"] : ["metadata", "name"], patch.name);
    if (patch.description !== undefined) document.setIn(kind === "skill" ? ["description"] : ["spec", "description"], patch.description);
    return match ? `---\n${document.toString()}---\n${match[2]}` : document.toString();
  } catch { return source; }
}
export function readCreationMetadata(kind: MarketplaceCreationKind, source: string): { name: string; description: string; editable: boolean } {
  try {
    const match = kind === "skill" ? /^---\r?\n([\s\S]*?)\r?\n---\r?\n/.exec(source.trim()) : undefined;
    const value = yaml(match ? match[1] : source);
    if (!record(value) || (kind === "skill" ? !match : !record(value.metadata) || !record(value.spec))) return { name: "", description: "", editable: false };
    const name = kind === "skill" ? value.name : (value.metadata as Record<string, unknown>).name;
    const description = kind === "skill" ? value.description : (value.spec as Record<string, unknown>).description;
    return { name: typeof name === "string" ? name : "", description: typeof description === "string" ? description : "", editable: true };
  } catch { return { name: "", description: "", editable: false }; }
}
