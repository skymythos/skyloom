type DiffLineKind = "context" | "addition" | "deletion" | "note";

export interface DiffLine {
  kind: DiffLineKind;
  text: string;
  oldLine?: number;
  newLine?: number;
}

export interface DiffHunk {
  header: string;
  oldStart: number;
  newStart: number;
  lines: DiffLine[];
}

export interface DiffFile {
  path: string;
  oldPath: string;
  status: "modified" | "added" | "deleted" | "renamed";
  additions: number;
  deletions: number;
  binary: boolean;
  metadata: string[];
  hunks: DiffHunk[];
}

/** 解析 Git unified diff；行号仅来自 hunk，路径保留空格并解码 Git 的 UTF-8 八进制转义。 */
export function parseUnifiedDiff(content: string): DiffFile[] {
  const files: DiffFile[] = [];
  let file: DiffFile | undefined;
  let hunk: DiffHunk | undefined;
  let cursor = { oldLine: 0, newLine: 0 };
  for (const line of content.split("\n")) {
    if (line.startsWith("diff --git ")) {
      file = createFile(line);
      files.push(file);
      hunk = undefined;
    } else if (file && line.startsWith("@@ ")) {
      hunk = createHunk(line);
      if (hunk) { file.hunks.push(hunk); cursor = { oldLine: hunk.oldStart, newLine: hunk.newStart }; }
      else file.metadata.push(line);
    } else if (file && hunk) {
      appendLine(file, hunk, cursor, line);
    } else if (file) {
      readMetadata(file, line);
    }
  }
  return files;
}

function createFile(header: string): DiffFile {
  const paths = header.slice(11).match(/^("(?:\\.|[^"\\])*"|a\/.+) ("(?:\\.|[^"\\])*"|b\/.+)$/);
  const oldPath = paths ? diffPath(paths[1]) : header.slice(11);
  const path = paths ? diffPath(paths[2]) : oldPath;
  return { path, oldPath, status: oldPath === path ? "modified" : "renamed", additions: 0, deletions: 0, binary: false, metadata: [], hunks: [] };
}

function createHunk(header: string): DiffHunk | undefined {
  const match = header.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/);
  return match ? { header, oldStart: Number(match[1]), newStart: Number(match[2]), lines: [] } : undefined;
}

function appendLine(file: DiffFile, hunk: DiffHunk, cursor: { oldLine: number; newLine: number }, raw: string) {
  const kind = ({ " ": "context", "+": "addition", "-": "deletion", "\\": "note" } as const)[raw[0] as " " | "+" | "-" | "\\"];
  if (!kind) return;
  hunk.lines.push({
    kind,
    text: kind === "note" ? raw : raw.slice(1),
    oldLine: kind === "context" || kind === "deletion" ? cursor.oldLine++ : undefined,
    newLine: kind === "context" || kind === "addition" ? cursor.newLine++ : undefined,
  });
  if (kind === "addition") file.additions++;
  if (kind === "deletion") file.deletions++;
}

function readMetadata(file: DiffFile, line: string) {
  if (line.startsWith("--- ")) {
    const path = diffPath(line.slice(4));
    if (path === "/dev/null") file.status = "added";
    else file.oldPath = path;
  } else if (line.startsWith("+++ ")) {
    const path = diffPath(line.slice(4));
    if (path === "/dev/null") file.status = "deleted";
    else file.path = path;
  } else if (line.startsWith("rename from ")) {
    file.oldPath = decodeGitPath(line.slice(12));
    file.status = "renamed";
  } else if (line.startsWith("rename to ")) {
    file.path = decodeGitPath(line.slice(10));
  } else {
    readFileProperties(file, line);
  }
}

function readFileProperties(file: DiffFile, line: string) {
  if (!line.trim() || line.startsWith("index ")) return;
  file.binary ||= line.startsWith("Binary files ") || line === "GIT binary patch";
  if (line.startsWith("new file mode ")) file.status = "added";
  if (line.startsWith("deleted file mode ")) file.status = "deleted";
  file.metadata.push(line);
}

function diffPath(value: string) {
  return decodeGitPath(value).replace(/^[ab]\//, "");
}

function decodeGitPath(value: string): string {
  if (!value.startsWith('"') || !value.endsWith('"')) return value;
  const bytes: number[] = [];
  const encoder = new TextEncoder();
  for (const token of value.slice(1, -1).match(/\\[0-7]{3}|\\.|[^\\]+/g) ?? []) {
    if (/^\\[0-7]{3}$/.test(token)) bytes.push(parseInt(token.slice(1), 8));
    else if (token.startsWith("\\")) bytes.push(...encoder.encode(({ n: "\n", t: "\t", r: "\r", b: "\b", f: "\f", v: "\v" } as Record<string, string>)[token[1]] ?? token.slice(1)));
    else bytes.push(...encoder.encode(token));
  }
  return new TextDecoder().decode(Uint8Array.from(bytes));
}
