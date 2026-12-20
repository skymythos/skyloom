const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const { install, installOverlay, pruneBundledExclusions, verify, verifyOverlay, packageVersion } = require("./install.cjs");

test("bundled installation supplies pi, codex, and dsh while excluding claude, qwen, and libreoffice-kit", (t) => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-harness-install-"));
  t.after(() => fs.rmSync(directory, { recursive: true, force: true }));
  const prefix = path.join(directory, "prefix");
  const pi = path.join(directory, "pi-acp");
  install(__dirname, prefix, pi);
  install(__dirname, prefix, pi);
  verify(__dirname);
  assert.equal(fs.realpathSync(pi), path.join(__dirname, "pi-acp"));
  for (const name of ["codex-acp", "codex", "pi", "dsh", "fusion-pi-acp"]) {
    fs.accessSync(path.join(prefix, "bin", name), fs.constants.X_OK);
  }
  for (const optional of ["claude-agent-acp", "claude", "claude-code", "qwen", "dsoffice"]) {
    assert.equal(fs.existsSync(path.join(prefix, "bin", optional)), false);
  }
  const command = path.join(prefix, "bin/codex");
  fs.unlinkSync(command);
  fs.writeFileSync(command, "owned-by-another-install");
  assert.throws(() => install(__dirname, prefix, pi), /Refusing to replace/);
  assert.equal(fs.readFileSync(command, "utf8"), "owned-by-another-install");
});

test("pruneBundledExclusions removes libreoffice-kit packages and verify rejects lingering copies", (t) => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-harness-prune-"));
  t.after(() => fs.rmSync(directory, { recursive: true, force: true }));
  const kitDir = path.join(directory, "node_modules/@deepseek-ai/libreoffice-kit");
  const wasmDir = path.join(directory, "node_modules/@deepseek-ai/libreoffice-kit-wasm");
  const binLink = path.join(directory, "node_modules/.bin/dsoffice");
  fs.mkdirSync(kitDir, { recursive: true });
  fs.mkdirSync(wasmDir, { recursive: true });
  fs.mkdirSync(path.dirname(binLink), { recursive: true });
  fs.writeFileSync(path.join(kitDir, "package.json"), "{}");
  fs.writeFileSync(binLink, "");
  assert.throws(() => verify(directory), /Excluded LibreOffice Kit/);
  pruneBundledExclusions(directory);
  assert.equal(fs.existsSync(kitDir), false);
  assert.equal(fs.existsSync(wasmDir), false);
  assert.equal(fs.existsSync(binLink), false);
});

test("optional overlays install and verify locked claude and qwen versions", (t) => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-harness-overlay-"));
  t.after(() => fs.rmSync(directory, { recursive: true, force: true }));
  const prefix = path.join(directory, "prefix");

  const claudeOverlay = path.join(directory, "claude-overlay");
  const claudeAcp = path.join(claudeOverlay, "node_modules/@agentclientprotocol/claude-agent-acp");
  const claudeSdk = path.join(claudeOverlay, "node_modules/@anthropic-ai/claude-agent-sdk");
  const claudeSdkBin = path.join(claudeOverlay, `node_modules/@anthropic-ai/claude-agent-sdk-${process.platform}-${process.arch}`);
  const claudeCodeBin = path.join(claudeOverlay, `node_modules/@anthropic-ai/claude-code-${process.platform}-${process.arch}`);
  fs.mkdirSync(path.join(claudeAcp, "dist"), { recursive: true });
  fs.mkdirSync(claudeSdk, { recursive: true });
  fs.mkdirSync(claudeSdkBin, { recursive: true });
  fs.mkdirSync(claudeCodeBin, { recursive: true });
  fs.writeFileSync(path.join(claudeAcp, "package.json"), JSON.stringify({ version: packageVersion("@agentclientprotocol/claude-agent-acp") }));
  fs.writeFileSync(path.join(claudeAcp, "dist/index.js"), "#!/usr/bin/env node\n");
  fs.writeFileSync(path.join(claudeSdk, "package.json"), JSON.stringify({ version: packageVersion("@anthropic-ai/claude-agent-sdk") }));
  fs.writeFileSync(path.join(claudeSdkBin, "claude"), "#!/bin/sh\nexit 0\n");
  fs.writeFileSync(path.join(claudeCodeBin, "claude"), `#!/bin/sh\nprintf '%s\\n' '${packageVersion("@anthropic-ai/claude-code")} (Claude Code)'\n`);
  fs.chmodSync(path.join(claudeSdkBin, "claude"), 0o755);
  fs.chmodSync(path.join(claudeCodeBin, "claude"), 0o755);

  installOverlay("claude", claudeOverlay, prefix);
  verifyOverlay("claude", claudeOverlay);
  for (const bin of ["claude-agent-acp", "claude", "claude-code"]) {
    fs.accessSync(path.join(prefix, "bin", bin), fs.constants.X_OK);
  }
  assert.notEqual(fs.realpathSync(path.join(prefix, "bin/claude")), fs.realpathSync(path.join(prefix, "bin/claude-code")));

  const qwenOverlay = path.join(directory, "qwen-overlay");
  const qwenDir = path.join(qwenOverlay, "node_modules/@qwen-code/qwen-code");
  fs.mkdirSync(qwenDir, { recursive: true });
  fs.writeFileSync(path.join(qwenDir, "package.json"), JSON.stringify({ version: packageVersion("@qwen-code/qwen-code") }));
  fs.writeFileSync(path.join(qwenDir, "cli-entry.js"), `console.log(${JSON.stringify(packageVersion("@qwen-code/qwen-code"))});\n`);
  installOverlay("qwen", qwenOverlay, prefix);
  verifyOverlay("qwen", qwenOverlay);
  fs.accessSync(path.join(prefix, "bin/qwen"), fs.constants.X_OK);
});

test("missing lock entries and mismatched installed versions cannot report success", (t) => {
  assert.throws(() => packageVersion("not-a-harness"), /missing from lock/);
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-harness-version-"));
  t.after(() => fs.rmSync(directory, { recursive: true, force: true }));
  const target = path.join(directory, "node_modules/@agentclientprotocol/codex-acp");
  fs.mkdirSync(target, { recursive: true });
  fs.writeFileSync(path.join(target, "package.json"), JSON.stringify({ version: "0.0.0" }));
  assert.throws(() => verify(directory), /version mismatch/);
  assert.throws(() => verifyOverlay("claude", directory), /ENOENT|version mismatch/);
});
