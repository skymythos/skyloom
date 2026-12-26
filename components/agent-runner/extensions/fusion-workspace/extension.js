"use strict";

const { ProjectIDEControlClient } = require("./control-client");
const { WorkspaceFoldersSync } = require("./workspace-folders");
const fs = require("node:fs");
const path = require("node:path");

const handshakeSchema = "fusion.project-ide-client/v1";
const maxSelectionBytes = 24 * 1024;

// 状态事件的 path 始终相对项目根；多根工作区的 asRelativePath 会省略 repo 前缀。
// 例如 project/repositories/api/a.go → repositories/api/a.go；项目外文件 → undefined。
function relativeProjectPath(projectRoot, uri) {
  if (!projectRoot || !uri || uri.scheme !== "file") return undefined;
  const relative = path.relative(projectRoot, uri.fsPath);
  if (!relative || path.isAbsolute(relative) || relative.split(path.sep).includes("..")) return undefined;
  return relative.replaceAll(path.sep, "/");
}

function isPrivateHandshakeDocument(document, handshakeRoot, realpath = fs.realpathSync.native) {
  if (!handshakeRoot || !document.uri || document.uri.scheme !== "file") return false;
  try {
    const root = realpath(handshakeRoot);
    const file = realpath(document.uri.fsPath);
    return path.dirname(file) === root && path.extname(file) === ".json";
  } catch { return false; }
}

function parseHandshake(document, workspaceId, handshakeRoot, realpath) {
  if (!isPrivateHandshakeDocument(document, handshakeRoot, realpath)) return undefined;
  let value;
  try { value = JSON.parse(document.getText()); } catch { return undefined; }
  if (!value || value.schemaVersion !== handshakeSchema || typeof value.clientId !== "string" || !/^[a-f0-9]{32,128}$/i.test(value.clientId)) return undefined;
  if (typeof value.workspaceId !== "string" || value.workspaceId !== workspaceId) return undefined;
  if (typeof value.conversationId !== "string" || !value.conversationId || !value.scopeRoots || typeof value.scopeRoots !== "object") return undefined;
  for (const scope of ["project", "repositories"]) if (typeof value.scopeRoots[scope] !== "string" || !path.isAbsolute(value.scopeRoots[scope])) return undefined;
  return value;
}

function validRelativePath(value) {
  return typeof value === "string" && value.length > 0 && !path.isAbsolute(value) && value.split("/").every((part) => part && part !== "." && part !== "..");
}

function scopedRelativePath(uri, scopeRoots) {
  if (!uri || uri.scheme !== "file" || !scopeRoots) return undefined;
  const candidates = Object.entries(scopeRoots)
    .filter(([scope, root]) => (scope === "project" || scope === "repositories") && typeof root === "string" && path.isAbsolute(root))
    .map(([scope, root]) => ({ scope, root, relative: path.relative(root, uri.fsPath) }))
    .filter(({ relative }) => relative && !path.isAbsolute(relative) && !relative.split(path.sep).includes(".."))
    .sort((left, right) => right.root.length - left.root.length);
  if (!candidates[0]) return undefined;
  return { scope: candidates[0].scope, path: candidates[0].relative.replaceAll(path.sep, "/") };
}

function selectionEvent(vscode, editor, scopeRoots) {
  const scoped = scopedRelativePath(editor.document.uri, scopeRoots);
  if (!scoped) return undefined;
  const selection = editor.selection;
  const content = editor.document.getText(selection);
  if (Buffer.byteLength(content, "utf8") > maxSelectionBytes) return undefined;
  return { type: "selection", scope: scoped.scope, path: scoped.path, startLine: selection.start.line + 1, endLine: selection.end.line + 1, content, unsaved: editor.document.isDirty, dirty: editor.document.isDirty };
}

class FusionWorkspaceExtension {
  constructor(vscode, control, workspaceId, handshakeRoot, projectRoot) {
    this.vscode = vscode;
    this.control = control;
    this.workspaceId = workspaceId;
    this.handshakeRoot = handshakeRoot;
    this.projectRoot = projectRoot;
    this.scopeRoots = undefined;
    this.clientId = undefined;
    this.after = 0;
    this.polling = false;
    this.disposed = false;
    this.pollTimer = undefined;
    this.pollAbort = undefined;
  }

  async bindHandshake(document) {
    if (!this.vscode.window.activeTextEditor || this.vscode.window.activeTextEditor.document !== document) return false;
    if (this.clientId) return false;
    const handshake = parseHandshake(document, this.workspaceId, this.handshakeRoot);
    if (!handshake) return false;
    this.clientId = handshake.clientId;
    this.scopeRoots = handshake.scopeRoots;
    this.after = 0;
    await this.vscode.commands.executeCommand("workbench.action.closeActiveEditor");
    void this.poll();
    return true;
  }

  async poll() {
    if (this.polling || this.disposed || !this.clientId || !this.control.configured()) return;
    this.polling = true;
    this.pollAbort = new AbortController();
    try {
      const response = await this.control.commands(this.clientId, this.after, { signal: this.pollAbort.signal });
      for (const command of response.commands || []) {
        this.after = Math.max(this.after, Number(command.id) || 0);
        await this.applyCommand(command);
      }
    } catch (error) {
      if (!this.disposed) console.warn("Fusion Workspace command poll failed", error.message);
    } finally {
      this.polling = false;
      this.pollAbort = undefined;
      if (!this.disposed && this.clientId) this.pollTimer = setTimeout(() => void this.poll(), 250);
    }
  }

  async applyCommand(command) {
    if (command.type === "openFile" && validRelativePath(command.path) && this.scopeRoots && (command.scope === "project" || command.scope === "repositories")) {
      const root = this.scopeRoots[command.scope];
      const target = this.vscode.Uri.joinPath(this.vscode.Uri.file(root), ...command.path.split("/"));
      if (path.relative(root, target.fsPath).split(path.sep).includes("..")) return;
      const document = await this.vscode.workspace.openTextDocument(target);
      const editor = await this.vscode.window.showTextDocument(document, { preview: false });
      const line = Math.max(0, (Number(command.line) || 1) - 1);
      const column = Math.max(0, Number(command.column) || 0);
      const start = new this.vscode.Position(Math.min(line, document.lineCount - 1), column);
      const endLine = Math.max(line, (Number(command.endLine) || line + 1) - 1);
      const end = new this.vscode.Position(Math.min(endLine, document.lineCount - 1), document.lineAt ? document.lineAt(Math.min(endLine, document.lineCount - 1)).range.end.character : column);
      editor.selection = new this.vscode.Selection(start, end);
      editor.revealRange(new this.vscode.Range(start, end), this.vscode.TextEditorRevealType.InCenter);
    }
    if (command.type === "captureSelection") await this.addToConversation();
  }

  async addToConversation() {
    if (!this.clientId) {
      await this.vscode.window.showWarningMessage("请先从 SkyMythos 对话打开文件，以绑定当前 IDE 窗口。");
      return;
    }
    const editor = this.vscode.window.activeTextEditor;
    const event = editor && selectionEvent(this.vscode, editor, this.scopeRoots);
    if (!event) {
      await this.vscode.window.showWarningMessage("当前文件不在 SkyMythos 项目目录内，或选区超过 24 KiB。");
      return;
    }
    await this.control.event(this.clientId, { ...event, dirty: this.vscode.workspace.textDocuments.some((document) => document.isDirty) });
  }

  async publishState(document) {
    if (!this.clientId) return;
    const path = relativeProjectPath(this.projectRoot || this.scopeRoots?.project, document.uri);
    const dirty = this.vscode.workspace.textDocuments.some((candidate) => candidate.isDirty);
    await this.control.event(this.clientId, { type: "state", ...(path ? { path } : {}), unsaved: dirty, dirty });
  }

  dispose() {
    this.disposed = true;
    if (this.pollTimer) clearTimeout(this.pollTimer);
    if (this.pollAbort) this.pollAbort.abort();
  }
}

function activate(context) {
  const vscode = require("vscode");
  const extension = new FusionWorkspaceExtension(
    vscode,
    new ProjectIDEControlClient({ socketPath: process.env.FUSION_PROJECT_IDE_CONTROL_SOCKET, token: process.env.FUSION_PROJECT_IDE_CONTROL_TOKEN }),
    process.env.FUSION_PROJECT_IDE_WORKSPACE_ID || "",
    process.env.FUSION_PROJECT_IDE_HANDSHAKE_ROOT || "",
    process.env.FUSION_PROJECT_IDE_ROOT || "",
  );
  const folders = new WorkspaceFoldersSync(vscode, process.env.FUSION_PROJECT_IDE_ROOT || "", process.env.FUSION_PROJECT_IDE_WORKSPACE_FILE || "");
  folders.start();
  context.subscriptions.push(
    vscode.commands.registerCommand("fusion.addToConversation", () => extension.addToConversation()),
    vscode.window.onDidChangeActiveTextEditor((editor) => { if (editor) void extension.bindHandshake(editor.document); }),
    vscode.workspace.onDidChangeTextDocument((event) => void extension.publishState(event.document).catch((error) => console.warn("Fusion Workspace state publish failed", error.message))),
    vscode.workspace.onDidSaveTextDocument((document) => void extension.publishState(document).catch((error) => console.warn("Fusion Workspace state publish failed", error.message))),
    vscode.workspace.onDidCloseTextDocument((document) => void extension.publishState(document).catch((error) => console.warn("Fusion Workspace state publish failed", error.message))),
    { dispose: () => extension.dispose() },
    { dispose: () => folders.dispose() },
  );
  if (vscode.window.activeTextEditor) void extension.bindHandshake(vscode.window.activeTextEditor.document);
}

module.exports = { activate, FusionWorkspaceExtension, isPrivateHandshakeDocument, parseHandshake, relativeProjectPath, scopedRelativePath, selectionEvent, validRelativePath };
