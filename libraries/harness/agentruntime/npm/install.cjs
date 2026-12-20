const fs = require("node:fs");
const path = require("node:path");
const { execFileSync } = require("node:child_process");

const lockFiles = [
  "./package-lock.json",
  "./overlays/claude/package-lock.json",
  "./overlays/qwen/package-lock.json",
];

function loadPackages() {
  const merged = {};
  for (const rel of lockFiles) {
    const lock = require(rel);
    for (const [key, value] of Object.entries(lock.packages ?? {})) {
      if (key === "") continue;
      if (value?.link && value.resolved && lock.packages[value.resolved]?.version) {
        merged[key] = { ...value, version: lock.packages[value.resolved].version };
      } else {
        merged[key] = value;
      }
    }
  }
  return merged;
}

const lockedPackages = loadPackages();

// 与 npm ci、Go embed 读取同一组安装锁，版本不从镜像脚本再次声明。
function packageVersion(name) {
  const entry = lockedPackages[`node_modules/${name}`];
  if (!entry?.version) throw new Error(`Harness package missing from lock: ${name}`);
  return entry.version;
}

function link(target, destination) {
  fs.mkdirSync(path.dirname(destination), { recursive: true });
  try {
    const current = fs.lstatSync(destination);
    if (!current.isSymbolicLink()) throw new Error(`Refusing to replace installed file: ${destination}`);
    if (fs.readlinkSync(destination) === target) return;
    fs.unlinkSync(destination);
  } catch (error) {
    if (error.code !== "ENOENT") throw error;
  }
  fs.symlinkSync(target, destination);
}

function claudeCodeBinary(modules) {
  return path.join(modules, `@anthropic-ai/claude-code-${process.platform}-${process.arch}/claude`);
}

function pruneBundledExclusions(root) {
  const deepseekScope = path.join(root, "node_modules/@deepseek-ai");
  if (fs.existsSync(deepseekScope)) {
    for (const entry of fs.readdirSync(deepseekScope)) {
      if (entry === "libreoffice-kit" || entry.startsWith("libreoffice-kit-")) {
        fs.rmSync(path.join(deepseekScope, entry), { recursive: true, force: true });
      }
    }
  }
  fs.rmSync(path.join(root, "node_modules/.bin/dsoffice"), { force: true });
}

// 本地测试与镜像使用同一份受管 SDK 和非 bundle CLI。
function prepare(root) {
  pruneBundledExclusions(root);
  require("./patches/patch-pi-protocol-effort.cjs").patchPiProtocolEffort(root);
  require("./patches/patch-dsh-effort.cjs").patchDeepSeekEffort(root);
  require("./patches/patch-dsh-subprocess-env.cjs").patchDeepSeekSubprocessEnv(root);
}

// 仅用于镜像安装；保留现有绝对路径，实际内置依赖只存于这一个 npm 安装根。
function install(root, prefix, piHome) {
  prepare(root);
  const modules = path.join(root, "node_modules");
  const packages = [
    "@agentclientprotocol/codex-acp",
    "@deepseek-ai/dsh",
  ];
  for (const name of packages) {
    const target = path.join(modules, name);
    if (!fs.existsSync(path.join(target, "package.json"))) throw new Error(`Harness not installed: ${name}`);
    link(target, path.join(prefix, "lib/node_modules", name));
  }
  for (const [parent, child] of [
    [packages[0], "@openai/codex"],
    [packages[1], "@deepseek-ai/dsh-acp"],
  ]) {
    const destination = path.join(modules, parent, "node_modules", child);
    if (!fs.existsSync(destination)) link(path.join(modules, child), destination);
  }
  const pi = path.join(root, "pi-acp");
  link(pi, piHome);
  // 兼容旧脚本的直接文件路径；Node 本身仍使用正常的祖先目录解析。
  const piModules = path.join(pi, "node_modules");
  fs.mkdirSync(piModules, { recursive: true });
  for (const name of ["@earendil-works", "jiti"]) {
    if (!fs.existsSync(path.join(piModules, name))) link(path.join(modules, name), path.join(piModules, name));
  }
  const executables = {
    "codex-acp": path.join(modules, packages[0], "dist/index.js"),
    codex: path.join(modules, "@openai/codex/bin/codex.js"),
    dsh: path.join(modules, packages[1], "lib/bin.js"),
    pi: path.join(modules, "@earendil-works/pi-coding-agent/dist/cli.js"),
    "fusion-pi-acp": path.join(pi, "dist/src/cli.js"),
  };
  for (const [name, target] of Object.entries(executables)) {
    if (!fs.existsSync(target)) throw new Error(`Harness executable missing: ${target}`);
    fs.chmodSync(target, 0o755);
    link(target, path.join(prefix, "bin", name));
  }
  for (const name of ["patch-acp-usage-metadata.cjs", "patch-dsh-acp.cjs", "claude-context.cjs"]) {
    link(path.join(root, "patches", name), path.join(prefix, "lib/fusion", name));
  }
}

function installOverlay(name, overlayRoot, prefix) {
  const modules = path.join(overlayRoot, "node_modules");
  if (name === "claude") {
    const acpPkg = "@agentclientprotocol/claude-agent-acp";
    const acpTarget = path.join(modules, acpPkg);
    if (!fs.existsSync(path.join(acpTarget, "package.json"))) throw new Error(`Harness not installed: ${acpPkg}`);
    link(acpTarget, path.join(prefix, "lib/node_modules", acpPkg));
    const sdkDest = path.join(acpTarget, "node_modules/@anthropic-ai/claude-agent-sdk");
    if (!fs.existsSync(sdkDest)) link(path.join(modules, "@anthropic-ai/claude-agent-sdk"), sdkDest);
    const executables = {
      "claude-agent-acp": path.join(acpTarget, "dist/index.js"),
      claude: path.join(modules, `@anthropic-ai/claude-agent-sdk-${process.platform}-${process.arch}/claude`),
      "claude-code": claudeCodeBinary(modules),
    };
    for (const [binName, target] of Object.entries(executables)) {
      if (!fs.existsSync(target)) throw new Error(`Harness executable missing: ${target}`);
      fs.chmodSync(target, 0o755);
      link(target, path.join(prefix, "bin", binName));
    }
    return;
  }
  if (name === "qwen") {
    const qwenEntry = path.join(modules, "@qwen-code/qwen-code/cli-entry.js");
    if (!fs.existsSync(qwenEntry)) throw new Error(`Harness executable missing: ${qwenEntry}`);
    fs.chmodSync(qwenEntry, 0o755);
    link(qwenEntry, path.join(prefix, "bin/qwen"));
    return;
  }
  throw new Error(`Unsupported optional harness overlay: ${name}`);
}

function verifyNoLibreOfficeKit(modules) {
  const deepseekScope = path.join(modules, "@deepseek-ai");
  if (fs.existsSync(deepseekScope)) {
    const lingering = fs.readdirSync(deepseekScope).filter((entry) => entry === "libreoffice-kit" || entry.startsWith("libreoffice-kit-"));
    if (lingering.length > 0) {
      throw new Error(`Excluded LibreOffice Kit packages still present: ${lingering.join(", ")}`);
    }
  }
  if (fs.existsSync(path.join(modules, ".bin/dsoffice"))) {
    throw new Error("Excluded dsoffice binary link still present");
  }
}

// 验证最终安装内容和实际二进制；进程退出 0 但版本未更新也必须失败。
function verify(root) {
  const modules = path.join(root, "node_modules");
  verifyNoLibreOfficeKit(modules);
  for (const name of ["@agentclientprotocol/codex-acp", "@deepseek-ai/dsh-acp"]) {
    const actual = JSON.parse(fs.readFileSync(path.join(modules, name, "package.json"))).version;
    if (actual !== packageVersion(name)) throw new Error(`Harness version mismatch: ${name} ${actual}`);
  }
  for (const [name, entry, prefix] of [
    ["@openai/codex", "@openai/codex/bin/codex.js", "codex-cli "],
    ["@earendil-works/pi-coding-agent", "@earendil-works/pi-coding-agent/dist/cli.js", ""],
    ["@deepseek-ai/dsh", "@deepseek-ai/dsh/lib/bin.js", ""],
  ]) {
    const actual = execFileSync(process.execPath, [path.join(modules, entry), "--version"], { encoding: "utf8" }).trim();
    if (actual !== prefix + packageVersion(name)) throw new Error(`Harness binary version mismatch: ${name} ${actual}`);
  }
}

function verifyOverlay(name, overlayRoot) {
  const modules = path.join(overlayRoot, "node_modules");
  if (name === "claude") {
    for (const pkg of ["@agentclientprotocol/claude-agent-acp", "@anthropic-ai/claude-agent-sdk"]) {
      const actual = JSON.parse(fs.readFileSync(path.join(modules, pkg, "package.json"), "utf8")).version;
      if (actual !== packageVersion(pkg)) throw new Error(`Harness version mismatch: ${pkg} ${actual}`);
    }
    const claudeVersion = execFileSync(claudeCodeBinary(modules), ["--version"], { encoding: "utf8" }).trim();
    if (claudeVersion !== `${packageVersion("@anthropic-ai/claude-code")} (Claude Code)`) {
      throw new Error(`Claude Code binary version mismatch: ${claudeVersion}`);
    }
    return;
  }
  if (name === "qwen") {
    const pkg = "@qwen-code/qwen-code";
    const actualPkg = JSON.parse(fs.readFileSync(path.join(modules, pkg, "package.json"), "utf8")).version;
    if (actualPkg !== packageVersion(pkg)) throw new Error(`Harness version mismatch: ${pkg} ${actualPkg}`);
    const actualBin = execFileSync(process.execPath, [path.join(modules, "@qwen-code/qwen-code/cli-entry.js"), "--version"], { encoding: "utf8" }).trim();
    if (actualBin !== packageVersion(pkg)) throw new Error(`Harness binary version mismatch: ${pkg} ${actualBin}`);
    return;
  }
  throw new Error(`Unsupported optional harness overlay: ${name}`);
}

module.exports = { install, installOverlay, prepare, pruneBundledExclusions, verify, verifyOverlay, packageVersion };
if (require.main === module) {
  const cmd = process.argv[2];
  if (cmd === "verify") verify(__dirname);
  else if (cmd === "prepare") prepare(__dirname);
  else if (cmd === "install-overlay") installOverlay(process.argv[3], path.resolve(process.argv[4]), process.argv[5] ?? "/usr/local");
  else if (cmd === "verify-overlay") verifyOverlay(process.argv[3], path.resolve(process.argv[4]));
  else install(__dirname, "/usr/local", "/opt/fusion/pi-acp");
}
