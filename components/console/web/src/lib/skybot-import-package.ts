import { LocalizedError } from "./i18n-errors";

export type LocalMCP = {
  transport: "http" | "sse" | "stdio";
  url?: string;
  headerNames?: string[];
  bearerHeaderNames?: string[];
  queryNames?: string[];
  command?: string;
  args?: string[];
  envNames?: string[];
  issue?: string;
};

export type LocalSessionMessage = {
  role: "user" | "assistant";
  text: string;
  createdAt?: string;
};

export type LocalSession = {
  sessionId?: string;
  title?: string;
  cwd?: string;
  updatedAt?: string;
  messageCount: number;
  truncated?: boolean;
  messages: LocalSessionMessage[];
};

export type ImportScope = "global" | "project";
type ImportSource = "codex" | "claude";
type ItemIdentity = {
  id: string;
  source: ImportSource;
  sources?: ImportSource[];
  name: string;
  scope?: ImportScope;
  projectName?: string;
  projectPath?: string;
};
export type LocalImportItem = ItemIdentity & (
  { kind: "instructions"; text: string } |
  { kind: "skill"; archiveBase64: string; files?: string[] } |
  { kind: "mcp"; mcp: LocalMCP } |
  { kind: "session"; session: LocalSession }
);
export type LocalImportPackage = { items: LocalImportItem[]; warnings?: string[] };

export function importItemScope(item: Pick<LocalImportItem, "scope">): ImportScope {
  return item.scope === "project" ? "project" : "global";
}

const manifestSize = 32 * 1024 * 1024;
const fileName = "manifest.json";
const archiveOverhead = 1024;

export async function readLocalImportFile(file: File): Promise<LocalImportPackage> {
  if (file.size > manifestSize + archiveOverhead) throw new LocalizedError("skybot.import.packageTooLarge");
  try {
    const data = new DataView(await file.arrayBuffer());
    const manifest = storedManifest(data);
    const decoded: unknown = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(manifest));
    return parseLocalImportManifest(decoded);
  } catch {
    throw new LocalizedError("skybot.import.invalidPackage");
  }
}

// The scanner writes one stored entry. The ZIP directory is the size authority because
// archive/zip emits a data descriptor. Restricting the entry to STORE bounds the read.
function storedManifest(data: DataView): Uint8Array {
  const end = data.byteLength - 22;
  if (end < 0 || data.getUint32(end, true) !== 0x06054b50 || data.getUint32(end + 4, true) !== 0 || data.getUint32(end + 8, true) !== 0x00010001 || data.getUint16(end + 20, true) !== 0) throw new Error();
  const entry = data.getUint32(end + 16, true);
  if (entry + data.getUint32(end + 12, true) !== end || entry + 46 > end || data.getUint32(entry, true) !== 0x02014b50) throw new Error();
  const size = data.getUint32(entry + 24, true);
  if (data.getUint16(entry + 10, true) !== 0 || data.getUint16(entry + 8, true) & 1 || size > manifestSize || size !== data.getUint32(entry + 20, true) || data.getUint32(entry + 42, true) !== 0) throw new Error();
  if (data.getUint32(0, true) !== 0x04034b50 || data.getUint16(8, true) !== 0 || data.getUint16(6, true) & 1) throw new Error();
  requireManifestName(data, 30, data.getUint16(26, true));
  requireManifestName(data, entry + 46, data.getUint16(entry + 28, true));
  const start = 30 + fileName.length + data.getUint16(28, true);
  if (start + size > entry) throw new Error();
  return new Uint8Array(data.buffer, start, size);
}

function requireManifestName(data: DataView, offset: number, size: number) {
  if (size !== fileName.length || offset + size > data.byteLength) throw new Error();
  if (new TextDecoder().decode(new Uint8Array(data.buffer, offset, size)) !== fileName) throw new Error();
}

function record(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function strings(value: unknown, maxLength: number, maxEntries = 256) {
  if (value === undefined) return undefined;
  if (!Array.isArray(value) || value.length > maxEntries || value.some(entry => typeof entry !== "string" || entry.length > maxLength)) throw new Error();
  return value as string[];
}

function optionalString(value: unknown, maxLength = 1024) {
  if (value === undefined) return value;
  if (typeof value !== "string" || value.length > maxLength) throw new Error();
  return value;
}

function optionalScope(value: unknown): ImportScope | undefined {
  if (value === undefined) return undefined;
  if (value !== "global" && value !== "project") throw new Error();
  return value;
}

function parseMCP(value: unknown): LocalMCP {
  if (!record(value) || (value.transport !== "http" && value.transport !== "sse" && value.transport !== "stdio")) throw new Error();
  return {
    transport: value.transport, url: optionalString(value.url), command: optionalString(value.command), issue: optionalString(value.issue),
    headerNames: strings(value.headerNames, 128), bearerHeaderNames: strings(value.bearerHeaderNames, 128),
    queryNames: strings(value.queryNames, 128), envNames: strings(value.envNames, 128), args: strings(value.args, 1024),
  };
}

function parseSessionMessage(value: unknown): LocalSessionMessage {
  if (!record(value) || (value.role !== "user" && value.role !== "assistant") || typeof value.text !== "string" || !value.text.trim()) throw new Error();
  return {
    role: value.role,
    text: value.text,
    createdAt: optionalString(value.createdAt, 128),
  };
}

function parseSession(value: unknown): LocalSession {
  if (!record(value) || typeof value.messageCount !== "number" || !Number.isInteger(value.messageCount) || value.messageCount < 1) throw new Error();
  if (!Array.isArray(value.messages) || value.messages.length < 1 || value.messages.length > 200) throw new Error();
  if (value.truncated !== undefined && typeof value.truncated !== "boolean") throw new Error();
  return {
    sessionId: optionalString(value.sessionId, 512),
    title: optionalString(value.title, 512),
    cwd: optionalString(value.cwd, 4096),
    updatedAt: optionalString(value.updatedAt, 128),
    messageCount: value.messageCount,
    truncated: value.truncated,
    messages: value.messages.map(parseSessionMessage),
  };
}

function parseItem(value: unknown): LocalImportItem {
  if (!record(value) || typeof value.id !== "string" || !/^[a-f0-9]{64}$/.test(value.id) || typeof value.name !== "string" || !value.name.trim() || value.name.length > 256 || (value.source !== "codex" && value.source !== "claude")) throw new Error();
  const identity: ItemIdentity = {
    id: value.id,
    source: value.source,
    name: value.name,
    sources: parseSources(value.sources, value.source),
    scope: optionalScope(value.scope),
    projectName: optionalString(value.projectName, 512),
    projectPath: optionalString(value.projectPath, 4096),
  };
  if (value.kind === "instructions" && typeof value.text === "string" && value.text.trim()) return { ...identity, kind: value.kind, text: value.text };
  if (value.kind === "skill" && typeof value.archiveBase64 === "string" && /^[A-Za-z0-9+/]+={0,2}$/.test(value.archiveBase64)) return { ...identity, kind: value.kind, archiveBase64: value.archiveBase64, files: strings(value.files, 1024, 512) };
  if (value.kind === "mcp") return { ...identity, kind: value.kind, mcp: parseMCP(value.mcp) };
  if (value.kind === "session") return { ...identity, kind: value.kind, session: parseSession(value.session) };
  throw new Error();
}

function parseSources(value: unknown, source: ImportSource): ImportSource[] | undefined {
  if (value === undefined) return undefined;
  if (!Array.isArray(value) || !value.length || value.length > 2 || value[0] !== source || new Set(value).size !== value.length || value.some(origin => origin !== "codex" && origin !== "claude")) throw new Error();
  return value as ImportSource[];
}

/** 解析并校验导入清单（供客户端 staging JSON 与 .zip 共用）。 */
export function parseLocalImportManifest(value: unknown): LocalImportPackage {
  if (!record(value) || value.schemaVersion !== 1 || !Array.isArray(value.items) || value.items.length > 256) throw new Error();
  const items = value.items.map(parseItem);
  if (new Set(items.map(item => item.id)).size !== items.length) throw new Error();
  return { items, warnings: strings(value.warnings, 1024) };
}
