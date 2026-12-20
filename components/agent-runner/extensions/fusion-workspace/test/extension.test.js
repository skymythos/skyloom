"use strict";

const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const assert = require("node:assert/strict");
const { ProjectIDEControlClient } = require("../control-client");
const { FusionWorkspaceExtension, parseHandshake, relativeProjectPath, selectionEvent, validRelativePath } = require("../extension");

async function withTempDirectory(callback) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-workspace-test-"));
  try { return await callback(root); } finally { fs.rmSync(root, { recursive: true, force: true }); }
}

function handshakeDocument(root, workspaceId = "workspace-1") {
  const handshakeRoot = path.join(root, "clients");
  fs.mkdirSync(handshakeRoot, { recursive: true });
  const file = path.join(handshakeRoot, `${"a".repeat(32)}.json`);
  const text = JSON.stringify({ schemaVersion: "fusion.project-ide-client/v1", clientId: "a".repeat(32), workspaceId, conversationId: "conversation-1", scopeRoots: { project: path.join(root, "project"), repositories: path.join(root, "repositories") } });
  fs.writeFileSync(file, text);
  return { handshakeRoot, document: { uri: { scheme: "file", fsPath: file }, getText: () => text } };
}

test("只接受私有握手根内、当前工作区的 client 文件", async () => withTempDirectory(async (root) => {
  const fixture = handshakeDocument(root);
  assert.equal(parseHandshake(fixture.document, "workspace-1", fixture.handshakeRoot).clientId, "a".repeat(32));
  assert.equal(parseHandshake(fixture.document, "workspace-2", fixture.handshakeRoot), undefined);
  assert.equal(parseHandshake(fixture.document, "workspace-1", path.join(root, "other")), undefined);
  const ordinary = { uri: { scheme: "file", fsPath: path.join(root, "ordinary.json") }, getText: fixture.document.getText };
  fs.writeFileSync(ordinary.uri.fsPath, ordinary.getText());
  assert.equal(parseHandshake(ordinary, "workspace-1", fixture.handshakeRoot), undefined);
}));

test("相对路径、选区与热打开路径拒绝越界分量", () => {
  const vscode = { workspace: { getWorkspaceFolder: () => ({ uri: { fsPath: "/workspace" } }), asRelativePath: () => "src/a..b.js" } };
  assert.equal(relativeProjectPath("/workspace", { scheme: "file", fsPath: "/workspace/src/a..b.js" }), "src/a..b.js");
  assert.equal(validRelativePath("src/a..b.js"), true);
  assert.equal(validRelativePath("src/../secret"), false);
  const editor = { document: { uri: { scheme: "file", fsPath: "/workspace/src/a..b.js" }, isDirty: true, getText: () => "const value = 1;" }, selection: { start: { line: 2 }, end: { line: 3 } } };
  assert.deepEqual(selectionEvent(vscode, editor, { project: "/workspace", repositories: "/workspace/repos" }), { type: "selection", scope: "project", path: "src/a..b.js", startLine: 3, endLine: 4, content: "const value = 1;", unsaved: true, dirty: true });
});

test("冷启动仅首次绑定 clientId，命令只从该 client 拉取", async () => withTempDirectory(async (root) => {
  const fixture = handshakeDocument(root);
  const calls = [];
  const vscode = { window: { activeTextEditor: { document: fixture.document } }, commands: { executeCommand: async (command) => calls.push(command) } };
  const control = { configured: () => true, commands: async (clientId, after) => { calls.push([clientId, after]); return { commands: [] }; } };
  const extension = new FusionWorkspaceExtension(vscode, control, "workspace-1", fixture.handshakeRoot);
  await extension.bindHandshake(fixture.document);
  assert.equal(extension.clientId, "a".repeat(32));
  assert.deepEqual(calls.slice(0, 2), ["workbench.action.closeActiveEditor", ["a".repeat(32), 0]]);
  assert.equal(await extension.bindHandshake(fixture.document), false);
  extension.dispose();
}));

test("热文件命令用 scope root 选择 1-based 范围，允许文件名含 ..", async () => {
  const calls = [];
  class Position { constructor(line, character) { this.line = line; this.character = character; } }
  class Selection { constructor(start, end) { this.start = start; this.end = end; } }
  class Range { constructor(start, end) { this.start = start; this.end = end; } }
  const target = { scheme: "file", fsPath: "/project/src/a..b.js" };
  const editor = { revealRange: (range) => calls.push(["reveal", range.start.line, range.end.line]) };
  const vscode = { Uri: { file: (value) => ({ scheme: "file", fsPath: value }), joinPath: () => target }, Position, Selection, Range, TextEditorRevealType: { InCenter: "center" }, workspace: { openTextDocument: async () => ({ lineCount: 8, lineAt: () => ({ range: { end: { character: 9 } } }) }) }, window: { showTextDocument: async () => editor } };
  const extension = new FusionWorkspaceExtension(vscode, { configured: () => false }, "workspace-1", "/private/clients");
  extension.scopeRoots = { project: "/project", repositories: "/repositories" };
  await extension.applyCommand({ type: "openFile", scope: "project", path: "src/a..b.js", line: 4, endLine: 6 });
  assert.equal(editor.selection.start.line, 3);
  assert.equal(editor.selection.end.line, 5);
  assert.deepEqual(calls, [["reveal", 3, 5]]);
});

test("脏状态汇总所有项目文档，不自动将选区提交到对话", async () => {
  const events = [];
  const vscode = { workspace: { textDocuments: [{ isDirty: true, uri: { scheme: "file", fsPath: "/workspace/a.js" } }, { isDirty: false, uri: { scheme: "file", fsPath: "/workspace/b.js" } }], getWorkspaceFolder: () => ({ uri: { fsPath: "/workspace" } }), asRelativePath: (uri) => path.basename(uri.fsPath) } };
  const extension = new FusionWorkspaceExtension(vscode, { event: async (...args) => events.push(args) }, "workspace-1", "/private/clients", "/workspace");
  extension.clientId = "c".repeat(32);
  await extension.publishState(vscode.workspace.textDocuments[1]);
  assert.deepEqual(events[0], ["c".repeat(32), { type: "state", path: "b.js", unsaved: true, dirty: true }]);
});

test("多根状态事件保留仓库前缀，项目外文件只报告 dirty", async () => {
  const events = [];
  const repo = { uri: { scheme: "file", fsPath: "/project/repositories/api/src/main.go" }, isDirty: true };
  const outside = { uri: { scheme: "file", fsPath: "/outside/main.go" }, isDirty: false };
  const vscode = { workspace: { textDocuments: [repo, outside], asRelativePath: () => "src/main.go" } };
  const extension = new FusionWorkspaceExtension(vscode, { event: async (_id, event) => events.push(event) }, "workspace-1", "/private/clients", "/project");
  extension.clientId = "c".repeat(32);
  await extension.publishState(repo);
  await extension.publishState(outside);
  assert.deepEqual(events, [
    { type: "state", path: "repositories/api/src/main.go", unsaved: true, dirty: true },
    { type: "state", unsaved: true, dirty: true },
  ]);
  extension.dispose();
});

test("释放扩展会中止在途命令轮询且不再安排定时器", async () => {
  let aborted = false;
  const control = { configured: () => true, commands: (_clientId, _after, { signal }) => new Promise((_resolve, reject) => signal.addEventListener("abort", () => { aborted = true; reject(new Error("aborted")); }, { once: true })) };
  const extension = new FusionWorkspaceExtension({ window: {} }, control, "workspace-1", "/private/clients");
  extension.clientId = "d".repeat(32);
  void extension.poll();
  await new Promise((resolve) => setImmediate(resolve));
  extension.dispose();
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(aborted, true);
  assert.equal(extension.pollTimer, undefined);
});

test("Unix HTTP 客户端支持真实 chunked 响应、token、上限与超时", async () => withTempDirectory(async (root) => {
  const socketPath = path.join(root, "control.sock");
  const server = http.createServer((request, response) => {
    assert.equal(request.headers["x-fusion-ide-control-token"], "secret-token");
    if (request.url === "/large") return response.end(JSON.stringify({ payload: "a".repeat(512) }));
    if (request.url === "/slow") return undefined;
    response.writeHead(200, { "Content-Type": "application/json" });
    response.write('{"commands":'); response.end("[]}");
  });
  await new Promise((resolve) => server.listen(socketPath, resolve));
  try {
    const client = new ProjectIDEControlClient({ socketPath, token: "secret-token" });
    assert.deepEqual(await client.commands("c".repeat(32), 4), { commands: [] });
    const boundedClient = new ProjectIDEControlClient({ socketPath, token: "secret-token", maxResponseBytes: 64 });
    await assert.rejects(boundedClient.request("GET", "/large", undefined), /exceeds the limit/);
    const shortClient = new ProjectIDEControlClient({ socketPath, token: "secret-token", timeoutMs: 10 });
    await assert.rejects(shortClient.request("GET", "/slow", undefined), /timed out/);
  } finally { await new Promise((resolve) => server.close(resolve)); }
}));


test("引用已保存文件不清除其他文档的未保存保护", async () => {
 const events = [];
 const clean = {isDirty:false,uri:{scheme:"file",fsPath:"/workspace/clean.js"},getText:()=>"saved"};
 const vscode={workspace:{textDocuments:[{isDirty:true,uri:{scheme:"file",fsPath:"/outside/dirty.js"}},clean]},window:{activeTextEditor:{document:clean,selection:{start:{line:0},end:{line:0}}}}};
 const extension=new FusionWorkspaceExtension(vscode,{event:async (_client,event)=>events.push(event)},"w","/private/clients");
 extension.clientId="a".repeat(32);extension.scopeRoots={project:"/workspace",repositories:"/workspace/repositories"};
 await extension.addToConversation();
 assert.equal(events[0].unsaved,false);assert.equal(events[0].dirty,true);
});
