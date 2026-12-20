"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const { WorkspaceFoldersSync } = require("../workspace-folders");

function folder(root, name) { return { uri: { scheme: "file", fsPath: root }, name }; }

async function fixture(run) {
  const base = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-folders-"));
  const project = path.join(base, "project");
  const repos = path.join(project, "repositories");
  const workspaceFile = path.join(base, "project.code-workspace");
  fs.mkdirSync(project);
  const writes = [];
  const listeners = new Set();
  let autoNotify = true;
  const workspace = {
    workspaceFile: { scheme: "file", fsPath: workspaceFile },
    workspaceFolders: [folder(project, "项目文件")],
    getConfiguration: () => ({ get: () => "kept" }),
    onDidChangeWorkspaceFolders(listener) { listeners.add(listener); return { dispose: () => listeners.delete(listener) }; },
    updateWorkspaceFolders(start, deleteCount, ...add) {
      writes.push({ start, deleteCount, add });
      this.workspaceFolders.splice(start, deleteCount, ...add.map(({ uri, name }) => folder(uri.fsPath, name)));
      if (autoNotify) queueMicrotask(() => { for (const listener of listeners) listener({}); });
      return true;
    },
  };
  const vscode = { workspace, Uri: { file: (fsPath) => ({ scheme: "file", fsPath }) } };
  try { await run({ base, project, repos, workspaceFile, vscode, writes, listeners, setAutoNotify: (value) => { autoNotify = value; }, notify: () => { for (const listener of listeners) listener({}); } }); }
  finally { fs.rmSync(base, { recursive: true, force: true }); }
}

test("新增、删除、有效空目录与排序仅改 repo roots，保留额外根和设置", async () => fixture(async ({ base, project, repos, workspaceFile, vscode, writes }) => {
  fs.mkdirSync(repos);
  fs.mkdirSync(path.join(repos, "zeta"));
  fs.mkdirSync(path.join(repos, "alpha"));
  fs.mkdirSync(path.join(repos, ".hidden"));
  fs.writeFileSync(path.join(repos, "note"), "x");
  fs.symlinkSync(path.join(repos, "alpha"), path.join(repos, "linked"));
  const extra = folder(path.join(base, "extra"), "额外目录");
  vscode.workspace.workspaceFolders.push(extra);
  const sync = new WorkspaceFoldersSync(vscode, project, workspaceFile);
  await sync.refresh();
  assert.deepEqual(vscode.workspace.workspaceFolders.map((item) => item.name), ["项目文件", "alpha", "zeta", "额外目录"]);
  assert.equal(vscode.workspace.workspaceFolders[0].uri.fsPath, project);
  assert.equal(vscode.workspace.getConfiguration().get(), "kept");
  const writeCount = writes.length;
  await sync.refresh();
  assert.equal(writes.length, writeCount);
  fs.rmSync(path.join(repos, "alpha"), { recursive: true });
  await sync.refresh();
  assert.deepEqual(vscode.workspace.workspaceFolders.map((item) => item.name), ["项目文件", "zeta", "额外目录"]);
  fs.rmSync(path.join(repos, "zeta"), { recursive: true });
  await sync.refresh();
  assert.deepEqual(vscode.workspace.workspaceFolders.map((item) => item.name), ["项目文件", "额外目录"]);
  sync.dispose();
}));

test("重启清理已保存但消失的 repo root，缺失 repositories 是有效空列表", async () => fixture(async ({ project, repos, workspaceFile, vscode }) => {
  vscode.workspace.workspaceFolders.push(folder(path.join(repos, "gone"), "gone"));
  const sync = new WorkspaceFoldersSync(vscode, project, workspaceFile);
  await sync.refresh();
  assert.deepEqual(vscode.workspace.workspaceFolders.map((item) => item.name), ["项目文件"]);
  sync.dispose();
}));

test("不同 workspace file、错误首 root 和符号链接容器均不写入", async () => fixture(async ({ base, project, repos, workspaceFile, vscode, writes }) => {
  fs.mkdirSync(repos);
  fs.mkdirSync(path.join(repos, "repo"));
  const wrongFile = new WorkspaceFoldersSync(vscode, project, path.join(base, "other.code-workspace"));
  await wrongFile.refresh();
  assert.equal(writes.length, 0);
  wrongFile.dispose();
  vscode.workspace.workspaceFolders[0] = folder(base, "其他根");
  const wrongRoot = new WorkspaceFoldersSync(vscode, project, workspaceFile, { onError: () => {} });
  await wrongRoot.refresh();
  assert.equal(writes.length, 0);
  wrongRoot.dispose();
  vscode.workspace.workspaceFolders[0] = folder(project, "项目文件");
  fs.rmSync(repos, { recursive: true });
  fs.symlinkSync(base, repos);
  const symlink = new WorkspaceFoldersSync(vscode, project, workspaceFile, { onError: () => {} });
  await symlink.refresh();
  assert.equal(writes.length, 0);
  symlink.dispose();
}));

test("扫描失败保留当前 roots；释放后未完成扫描不再写入", async () => fixture(async ({ project, repos, workspaceFile, vscode, writes }) => {
  fs.mkdirSync(repos);
  vscode.workspace.workspaceFolders.push(folder(path.join(repos, "old"), "old"));
  const failure = new Error("EACCES");
  const sync = new WorkspaceFoldersSync(vscode, project, workspaceFile, { scan: async () => { throw failure; }, onError: () => {} });
  await sync.refresh();
  assert.equal(writes.length, 0);
  assert.equal(sync.lastError, failure);
  sync.dispose();
  let finish;
  const pending = new WorkspaceFoldersSync(vscode, project, workspaceFile, { scan: () => new Promise((resolve) => { finish = resolve; }) });
  const first = pending.refresh();
  const second = pending.refresh();
  assert.equal(first, second);
  pending.dispose();
  finish(["new"]);
  await first;
  assert.equal(writes.length, 0);
}));

test("扫描期间切换 workspace 不写入；start 创建的定时器由 dispose 回收", async () => fixture(async ({ base, project, repos, workspaceFile, vscode, writes }) => {
  fs.mkdirSync(repos);
  let finish;
  const sync = new WorkspaceFoldersSync(vscode, project, workspaceFile, { scan: () => new Promise((resolve) => { finish = resolve; }) });
  sync.start();
  vscode.workspace.workspaceFile = { scheme: "file", fsPath: path.join(base, "other.code-workspace") };
  finish(["repo"]);
  await sync.inFlight;
  assert.equal(writes.length, 0);
  assert.ok(sync.timer);
  sync.dispose();
  assert.equal(sync.timer, undefined);
}));

test("异步 folder 回执前不重复写，dispose 清理 listener", async () => fixture(async ({ project, repos, workspaceFile, vscode, writes, listeners, setAutoNotify, notify }) => {
  fs.mkdirSync(repos);
  fs.mkdirSync(path.join(repos, "api"));
  setAutoNotify(false);
  const sync = new WorkspaceFoldersSync(vscode, project, workspaceFile);
  assert.equal(listeners.size, 1);
  await sync.refresh();
  assert.equal(sync.pendingUpdate, true);
  fs.mkdirSync(path.join(repos, "web"));
  await sync.refresh();
  assert.equal(writes.length, 1);
  notify();
  await sync.refresh();
  assert.equal(writes.length, 2);
  sync.dispose();
  assert.equal(listeners.size, 0);
}));

test("start 自动轮询跨慢回执继续，收到事件后下个周期应用新目录", async () => fixture(async ({ project, repos, workspaceFile, vscode, writes, setAutoNotify, notify }) => {
  fs.mkdirSync(repos);
  fs.mkdirSync(path.join(repos, "api"));
  setAutoNotify(false);
  const timers = new Map();
  let nextId = 0;
  const sync = new WorkspaceFoldersSync(vscode, project, workspaceFile, {
    setTimer: (callback) => { const id = ++nextId; timers.set(id, callback); return id; },
    clearTimer: (id) => timers.delete(id),
  });
  async function tick() {
    assert.equal(timers.size, 1);
    const [id, callback] = timers.entries().next().value;
    timers.delete(id);
    callback();
    await sync.inFlight;
  }
  sync.start();
  await sync.inFlight;
  assert.equal(writes.length, 1);
  fs.mkdirSync(path.join(repos, "web"));
  await tick();
  assert.equal(writes.length, 1);
  assert.equal(timers.size, 1);
  notify();
  await tick();
  assert.equal(writes.length, 2);
  assert.deepEqual(vscode.workspace.workspaceFolders.map((item) => item.name), ["项目文件", "api", "web"]);
  sync.dispose();
  assert.equal(timers.size, 0);
}));

test("用户重命名的 repo root 按 URI 保留且不重复添加", async () => fixture(async ({ project, repos, workspaceFile, vscode, writes }) => {
  fs.mkdirSync(repos);
  fs.mkdirSync(path.join(repos, "api"));
  vscode.workspace.workspaceFolders.push(folder(path.join(repos, "api"), "我的 API"));
  const sync = new WorkspaceFoldersSync(vscode, project, workspaceFile);
  await sync.refresh();
  assert.deepEqual(vscode.workspace.workspaceFolders.map((item) => item.name), ["项目文件", "我的 API"]);
  assert.equal(writes.length, 0);
  sync.dispose();
}));

test("扫描期间根列表变空时保留现状并记录错误", async () => fixture(async ({ project, repos, workspaceFile, vscode, writes }) => {
  fs.mkdirSync(repos);
  let finish;
  const sync = new WorkspaceFoldersSync(vscode, project, workspaceFile, { scan: () => new Promise((resolve) => { finish = resolve; }), onError: () => {} });
  const pending = sync.refresh();
  vscode.workspace.workspaceFolders = [];
  finish(["api"]);
  await pending;
  assert.equal(writes.length, 0);
  assert.match(sync.lastError.message, /扫描期间发生变化/);
  sync.dispose();
}));
