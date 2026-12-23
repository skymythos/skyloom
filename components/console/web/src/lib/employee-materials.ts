import { LocalizedError } from "./i18n-errors";
import { createRequestId } from "./request-id";

/** 资料只描述输入来源。在线引用由服务端按当前权限读取，不能把标题当正文。 */
export interface EmployeeMaterial {
  id: string;
  kind: "markdown" | "lark" | "knowledge";
  name: string;
  content?: string;
  url?: string;
  knowledgeBaseId?: string;
  documentId?: string;
  available?: boolean;
  unavailableReason?: string;
}

export function employeeMaterialKey(material: EmployeeMaterial): string {
  if (material.kind === "lark") return `lark:${material.url}`;
  if (material.kind === "knowledge") return `knowledge:${material.knowledgeBaseId}:${material.documentId}`;
  return `markdown:${material.name}:${material.content}`;
}

/** 先校验整批，再返回新集合；失败不会留下只添加了一半的资料。 */
export function mergeEmployeeMaterials(existing: EmployeeMaterial[], additions: EmployeeMaterial[]): EmployeeMaterial[] {
  const byKey = new Map(existing.map(item => [employeeMaterialKey(item), item]));
  for (const item of additions) if (!byKey.has(employeeMaterialKey(item))) byKey.set(employeeMaterialKey(item), item);
  const merged = [...byKey.values()];
  const bytes = merged.reduce((total, item) => {
    const size = new TextEncoder().encode(item.content ?? "").length;
    if (item.kind === "markdown" && size > 1024 * 1024) throw new LocalizedError("employee.cultivation.fileSize", { name: item.name });
    return total + size;
  }, 0);
  if (merged.length > 40 || bytes > 2 * 1024 * 1024) throw new LocalizedError("employee.cultivation.materialLimit");
  return merged;
}

export function employeeLarkMaterials(input: string): EmployeeMaterial[] {
  const lines = input.split(/\n/).map(line => line.trim()).filter(Boolean);
  if (!lines.length) throw new LocalizedError("employee.cultivation.linksEmpty");
  return mergeEmployeeMaterials([], lines.map((line, index) => {
    let url: URL;
    try { url = new URL(line); } catch { throw invalidLarkLine(index); }
    const provider = /(^|\.)feishu\.cn$/i.test(url.hostname) ? "Feishu" : /(^|\.)larksuite\.com$/i.test(url.hostname) ? "Lark" : undefined;
    if (url.protocol !== "https:" || !provider || url.username || url.password || url.port || !/^\/(docx|docs|wiki)\/[a-zA-Z0-9_-]+\/?$/.test(url.pathname)) throw invalidLarkLine(index);
    const normalized = `${url.origin}${url.pathname.replace(/\/$/, "")}`;
    return { id: createRequestId(), kind: "lark", name: `${provider} · ${url.pathname.split("/")[2]}`, url: normalized };
  }));
}

function invalidLarkLine(index: number) {
  return new LocalizedError("employee.cultivation.linkInvalid", { line: index + 1 });
}

export async function employeeMarkdownMaterial(file: File): Promise<EmployeeMaterial> {
  if (!/\.(md|markdown|txt)$/i.test(file.name)) throw new LocalizedError("employee.cultivation.fileType", { name: file.name });
  if (file.size > 1024 * 1024) throw new LocalizedError("employee.cultivation.fileSize", { name: file.name });
  let content: string;
  try { content = await file.text(); } catch { throw new LocalizedError("employee.cultivation.fileRead", { name: file.name }); }
  if (!content.trim()) throw new LocalizedError("employee.cultivation.fileEmpty", { name: file.name });
  return { id: createRequestId(), kind: "markdown", name: file.name, content };
}
