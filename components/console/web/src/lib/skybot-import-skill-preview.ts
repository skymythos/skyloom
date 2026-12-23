import { LocalizedError } from "./i18n-errors";

export type LocalSkillPreviewFile = { path: string; size: number };
export type LocalSkillPreviewContent = { status: "text"; text: string } | { status: "binary" } | { status: "too-large" };

type Entry = LocalSkillPreviewFile & { compressed: number; crc: number; method: number; start: number; end: number; local: number; directory: boolean };
const archiveLimit = 8 * 1024 * 1024;
const totalLimit = 4 * 1024 * 1024;
const previewLimit = 512 * 1024;
const invalid = () => new LocalizedError("skybot.import.invalidPackage");
const u16 = (data: DataView, at: number) => data.getUint16(at, true);
const u32 = (data: DataView, at: number) => data.getUint32(at, true);

function decodeArchive(base64: string): Uint8Array {
  if (base64.length > Math.ceil(archiveLimit / 3) * 4) throw invalid();
  try {
    const binary = atob(base64);
    if (binary.length > archiveLimit) throw invalid();
    return Uint8Array.from(binary, char => char.charCodeAt(0));
  } catch { throw invalid(); }
}

function endRecord(data: DataView): { offset: number; count: number; directory: number } {
  for (let offset = data.byteLength - 22; offset >= Math.max(0, data.byteLength - 65557); offset--) {
    if (u32(data, offset) !== 0x06054b50 || offset + 22 + u16(data, offset + 20) !== data.byteLength) continue;
    const count = u16(data, offset + 10), directory = u32(data, offset + 16), length = u32(data, offset + 12);
    if (u16(data, offset + 4) || u16(data, offset + 6) || u16(data, offset + 8) !== count || count === 0xffff || count > 512 || directory + length !== offset) throw invalid();
    return { offset, count, directory };
  }
  throw invalid();
}

function safePath(bytes: Uint8Array): { path: string; directory: boolean } {
  let path: string;
  try { path = new TextDecoder("utf-8", { fatal: true }).decode(bytes); } catch { throw invalid(); }
  const directory = path.endsWith("/");
  const parts = (directory ? path.slice(0, -1) : path).split("/");
  if (!path || path.length > 1024 || path.includes("\\") || path.includes("\0") || path.startsWith("/") || /^[a-z]:/i.test(path) || parts.some(part => !part || part === "." || part === "..")) throw invalid();
  return { path, directory };
}

function entryKind(data: DataView, offset: number, directory: boolean) {
  const platform = u16(data, offset + 4) >> 8;
  const mode = platform === 3 ? u32(data, offset + 38) >>> 16 : 0;
  const type = mode & 0xf000;
  if (type && type !== (directory ? 0x4000 : 0x8000)) throw invalid();
}

function checkExtra(data: DataView, start: number, length: number) {
  const end = start + length;
  for (let cursor = start; cursor < end;) {
    if (cursor + 4 > end) throw invalid();
    const kind = u16(data, cursor), size = u16(data, cursor + 2);
    cursor += 4;
    if (kind === 1 || cursor + size > end) throw invalid();
    cursor += size;
  }
}

function centralEntry(data: DataView, bytes: Uint8Array, offset: number, end: number, directoryStart: number): { entry: Entry; next: number } {
  if (offset + 46 > end || u32(data, offset) !== 0x02014b50) throw invalid();
  const flags = u16(data, offset + 8), method = u16(data, offset + 10);
  const compressed = u32(data, offset + 20), size = u32(data, offset + 24), local = u32(data, offset + 42);
  const nameLength = u16(data, offset + 28), extraLength = u16(data, offset + 30), commentLength = u16(data, offset + 32);
  const next = offset + 46 + nameLength + extraLength + commentLength;
  if (next > end || flags & ~0x0808 || (method !== 0 && method !== 8) || [compressed, size, local].includes(0xffffffff) || u16(data, offset + 34)) throw invalid();
  checkExtra(data, offset + 46 + nameLength, extraLength);
  const nameBytes = bytes.subarray(offset + 46, offset + 46 + nameLength);
  const { path, directory } = safePath(nameBytes);
  entryKind(data, offset, directory);
  const crc = u32(data, offset + 16);
  const range = localRange(data, bytes, local, directoryStart, { flags, method, crc, compressed, size, nameBytes });
  if (directory && (size || compressed)) throw invalid();
  return { entry: { path, directory, size, compressed, crc, method, local, ...range }, next };
}

type Header = { flags: number; method: number; crc: number; compressed: number; size: number; nameBytes: Uint8Array };
function localRange(data: DataView, bytes: Uint8Array, local: number, boundary: number, h: Header): { start: number; end: number } {
  if (local + 30 > boundary || u32(data, local) !== 0x04034b50 || u16(data, local + 6) !== h.flags || u16(data, local + 8) !== h.method) throw invalid();
  const nameLength = u16(data, local + 26), extra = u16(data, local + 28);
  const start = local + 30 + nameLength + extra, compressedEnd = start + h.compressed;
  if (compressedEnd > boundary || nameLength !== h.nameBytes.length || !h.nameBytes.every((v, i) => bytes[local + 30 + i] === v)) throw invalid();
  checkExtra(data, local + 30 + nameLength, extra);
  const localCRC = u32(data, local + 14), localCompressed = u32(data, local + 18), localSize = u32(data, local + 22);
  if (!(h.flags & 8)) {
    if (localCRC !== h.crc || localCompressed !== h.compressed || localSize !== h.size) throw invalid();
    return { start, end: compressedEnd };
  }
  if ((localCRC && localCRC !== h.crc) || (localCompressed && localCompressed !== h.compressed) || (localSize && localSize !== h.size)) throw invalid();
  const signature = compressedEnd + 4 <= boundary && u32(data, compressedEnd) === 0x08074b50 ? 4 : 0;
  const descriptor = compressedEnd + signature;
  if (descriptor + 12 > boundary || u32(data, descriptor) !== h.crc || u32(data, descriptor + 4) !== h.compressed || u32(data, descriptor + 8) !== h.size) throw invalid();
  return { start, end: descriptor + 12 };
}

function parseEntries(bytes: Uint8Array): Entry[] {
  const data = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength), end = endRecord(data);
  const entries: Entry[] = [], names = new Set<string>();
  let cursor = end.directory, total = 0;
  for (let i = 0; i < end.count; i++) {
    const parsed = centralEntry(data, bytes, cursor, end.offset, end.directory);
    cursor = parsed.next;
    const entry = parsed.entry, canonical = entry.directory ? entry.path.slice(0, -1) : entry.path;
    if (names.has(canonical)) throw invalid();
    names.add(canonical); total += entry.size;
    if (total > totalLimit) throw invalid();
    entries.push(entry);
  }
  if (cursor !== end.offset) throw invalid();
  const fileNames = new Set(entries.filter(entry => !entry.directory).map(entry => entry.path));
  for (const entry of entries) {
    const parts = entry.path.split("/");
    for (let i = 1; i < parts.length; i++) if (fileNames.has(parts.slice(0, i).join("/"))) throw invalid();
  }
  const ranges = entries.map(entry => ({ start: entry.local, end: entry.end })).sort((a, b) => a.start - b.start);
  for (let i = 1; i < ranges.length; i++) if (ranges[i].start < ranges[i - 1].end) throw invalid();
  return entries;
}

function crc32(bytes: Uint8Array): number {
  let crc = 0xffffffff;
  for (const byte of bytes) {
    crc ^= byte;
    for (let bit = 0; bit < 8; bit++) crc = (crc >>> 1) ^ (0xedb88320 & -(crc & 1));
  }
  return (crc ^ 0xffffffff) >>> 0;
}

async function inflate(bytes: Uint8Array, size: number): Promise<Uint8Array> {
  let decoder: DecompressionStream;
  try { decoder = new DecompressionStream("deflate-raw"); }
  catch { throw new LocalizedError("skybot.import.previewDecompressionUnsupported"); }
  const reader = new Blob([bytes.slice().buffer]).stream().pipeThrough(decoder).getReader();
  const chunks: Uint8Array[] = [];
  let length = 0;
  try {
    while (true) {
      const result = await reader.read();
      if (result.done) break;
      length += result.value.length;
      if (length > size || length > previewLimit) { await reader.cancel(); throw invalid(); }
      chunks.push(result.value);
    }
  } catch (error) {
    try { await reader.cancel(); } catch { /* The stream may already be errored. */ }
    if (error instanceof LocalizedError) throw error;
    throw invalid();
  } finally { reader.releaseLock(); }
  const output = new Uint8Array(length);
  let offset = 0;
  for (const chunk of chunks) { output.set(chunk, offset); offset += chunk.length; }
  return output;
}

async function readEntry(archive: Uint8Array, entry: Entry): Promise<LocalSkillPreviewContent> {
  if (entry.size > previewLimit) return { status: "too-large" };
  const compressed = archive.subarray(entry.start, entry.start + entry.compressed);
  const bytes = entry.method === 0 ? compressed : await inflate(compressed, entry.size);
  if (bytes.length !== entry.size || crc32(bytes) !== entry.crc) throw invalid();
  try {
    const text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
    if (/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f-\x9f]/.test(text)) return { status: "binary" };
    return { status: "text", text };
  } catch { return { status: "binary" }; }
}

export function openLocalSkillArchive(archiveBase64: string): { files: LocalSkillPreviewFile[]; readText(path: string): Promise<LocalSkillPreviewContent> } {
  const archive = decodeArchive(archiveBase64);
  let entries: Entry[];
  try { entries = parseEntries(archive); } catch { throw invalid(); }
  const files = entries.filter(entry => !entry.directory);
  return {
    files: files.map(({ path, size }) => ({ path, size })),
    async readText(path) {
      const entry = files.find(file => file.path === path);
      if (!entry) throw invalid();
      return readEntry(archive, entry);
    },
  };
}
