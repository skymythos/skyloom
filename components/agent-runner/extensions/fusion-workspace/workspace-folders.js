"use strict";

const fs = require("node:fs");
const path = require("node:path");

// 输入项目根，输出 repositories 下真实的直属目录名。缺失容器代表有效空列表；
// 其他读取失败保留现有 workspace roots，避免瞬时 I/O 故障被误判为仓库删除。
async function scanRepositories(projectRoot) {
  const repositoryRoot = path.join(projectRoot, "repositories");
  let container;
  try { container = await fs.promises.lstat(repositoryRoot); }
  catch (error) {
    if (error.code === "ENOENT") return [];
    throw error;
  }
  if (container.isSymbolicLink() || !container.isDirectory()) throw new Error(`repositories 不是普通目录: ${repositoryRoot}`);
  const entries = await fs.promises.readdir(repositoryRoot);
  const names = [];
  for (const name of entries) {
    if (name.startsWith(".")) continue;
    const entry = await fs.promises.lstat(path.join(repositoryRoot, name));
    if (entry.isDirectory() && !entry.isSymbolicLink()) names.push(name);
  }
  return names.sort();
}

function isManagedRepository(folder, repositoryRoot) {
  if (folder.uri.scheme !== "file") return false;
  const relative = path.relative(repositoryRoot, folder.uri.fsPath);
  return relative !== "" && relative !== "." && relative !== ".." && !relative.includes(path.sep) && folder.name === relative;
}

function sameFolder(left, right) {
  if (!left || !right) return false;
  return left.name === right.name && left.uri.scheme === right.uri.scheme && left.uri.fsPath === right.uri.fsPath;
}

// WorkspaceFoldersSync 仅管理当前 project.code-workspace 的 repo roots。
// 输入：workspaceFile 必须与环境变量中的文件一致，首 root 必须是项目根；
// 输出：成功扫描后增删并排序直属 repo roots，保留额外 roots/settings；失败或释放后不写入。
class WorkspaceFoldersSync {
  constructor(vscode, projectRoot, workspaceFile, options = {}) {
    this.vscode = vscode;
    this.projectRoot = projectRoot;
    this.workspaceFile = workspaceFile;
    this.scan = options.scan || scanRepositories;
    this.onError = options.onError || ((error) => console.warn("Fusion Workspace folders sync failed", error));
    this.intervalMs = options.intervalMs || 3000;
    this.setTimer = options.setTimer || setTimeout;
    this.clearTimer = options.clearTimer || clearTimeout;
    this.started = false;
    this.disposed = false;
    this.inFlight = undefined;
    this.timer = undefined;
    this.lastError = undefined;
    this.pendingUpdate = false;
    this.folderListener = this.vscode.workspace.onDidChangeWorkspaceFolders?.(() => { this.pendingUpdate = false; });
  }

  eligible() {
    const workspace = this.vscode.workspace;
    return Boolean(this.projectRoot && this.workspaceFile && workspace.workspaceFile?.fsPath === this.workspaceFile);
  }

  start() {
    if (this.started || this.disposed || !this.eligible()) return;
    this.started = true;
    void this.refresh();
  }

  refresh() {
    if (this.inFlight) return this.inFlight;
    if (this.disposed || !this.eligible()) return Promise.resolve();
    this.inFlight = this.refreshOnce().catch((error) => {
      this.lastError = error;
      this.onError(error);
    }).finally(() => {
      this.inFlight = undefined;
      if (this.started && !this.disposed) {
        if (this.timer) this.clearTimer(this.timer);
        this.timer = this.setTimer(() => { this.timer = undefined; void this.refresh(); }, this.intervalMs);
      }
    });
    return this.inFlight;
  }

  async refreshOnce() {
    // 回执很慢时仍让本次轮询走到 finally，以继续安排下一次检查。
    if (this.pendingUpdate) return;
    const workspace = this.vscode.workspace;
    const first = workspace.workspaceFolders?.[0];
    if (!first || first.uri.scheme !== "file" || first.uri.fsPath !== this.projectRoot || first.name !== "项目文件") {
      throw new Error("Fusion Workspace 首个 root 与项目根不一致，已跳过同步");
    }
    const names = await this.scan(this.projectRoot);
    if (this.disposed || !this.eligible()) return;
    const folders = workspace.workspaceFolders || [];
    if (!sameFolder(folders[0], first)) throw new Error("Fusion Workspace 首个 root 在扫描期间发生变化，已跳过同步");
    const repositoryRoot = path.join(this.projectRoot, "repositories");
    const extras = folders.slice(1).filter((folder) => !isManagedRepository(folder, repositoryRoot));
    const extraPaths = new Set(extras.filter((folder) => folder.uri.scheme === "file").map((folder) => folder.uri.fsPath));
    const managed = names.filter((name) => !extraPaths.has(path.join(repositoryRoot, name)))
      .map((name) => ({ uri: this.vscode.Uri.file(path.join(repositoryRoot, name)), name }));
    const desired = [first, ...managed, ...extras];
    let start = 0;
    while (start < folders.length && start < desired.length && sameFolder(folders[start], desired[start])) start++;
    if (start === folders.length && start === desired.length) {
      this.lastError = undefined;
      return;
    }
    let oldEnd = folders.length;
    let newEnd = desired.length;
    while (oldEnd > start && newEnd > start && sameFolder(folders[oldEnd - 1], desired[newEnd - 1])) { oldEnd--; newEnd--; }
    // VS Code 在 onDidChangeWorkspaceFolders 前拒绝第二次更新；pending 跨扫描周期保留。
    this.pendingUpdate = true;
    let accepted;
    try { accepted = workspace.updateWorkspaceFolders(start, oldEnd - start, ...desired.slice(start, newEnd)); }
    catch (error) {
      this.pendingUpdate = false;
      throw error;
    }
    if (!accepted) {
      this.pendingUpdate = false;
      throw new Error("VS Code 拒绝更新 workspace folders");
    }
    this.lastError = undefined;
  }

  dispose() {
    this.disposed = true;
    if (this.timer) this.clearTimer(this.timer);
    this.timer = undefined;
    this.folderListener?.dispose();
  }
}

module.exports = { WorkspaceFoldersSync, scanRepositories };
