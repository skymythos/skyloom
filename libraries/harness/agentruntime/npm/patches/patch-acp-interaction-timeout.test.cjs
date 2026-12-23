const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const { packageVersion } = require("../install.cjs");
const { APACHE_MODIFICATION_NOTICE } = require("./patch-acp-usage-metadata.cjs");

const npmRoot = path.resolve(__dirname, "..");
const patchScript = path.join(__dirname, "patch-acp-usage-metadata.cjs");

const CLAUDE_MCP_SERVERS_FIXTURE = `export function buildMcpServers(servers) {
    const configs = {};
    for (const server of servers) {
        if (server.type === "http") {
            configs[server.name] = {
                type: server.type,
                url: server.url,
                headers: server.headers
                    ? Object.fromEntries(server.headers.map((e) => [e.name, e.value]))
                    : undefined,
            };
        }
    }
    return configs;
}
`;

const CLAUDE_ACP_AGENT_FIXTURE = `import { agent as acpAgent, helper } from "./sdk.js";
class Agent {
    async prompt(params, session) {
        const attachUsageModel = (update) => {
            return update;
        };
        const sendUpdate = async (notification) => {
            const { update } = notification;
            return update;
        };
        session.consumer = this.runConsumer(session, { sessionId });
    }
    async consume(message, prev, usage, session, params, sendUpdate, attachUsageModel, lastAssistantTotalUsage) {
                                lastAssistantUsage = {
                                    input_tokens: usage.input_tokens ?? prev.input_tokens,
                                    output_tokens: usage.output_tokens,
                                    cache_read_input_tokens: usage.cache_read_input_tokens ?? prev.cache_read_input_tokens,
                                    cache_creation_input_tokens: usage.cache_creation_input_tokens ?? prev.cache_creation_input_tokens,
                                };
                            if (lastAssistantTotalUsage !== null) {
                                await sendUpdate({
                                    sessionId: params.sessionId,
                                    update: attachUsageModel({
                                        sessionUpdate: "usage_update",
                                        used: lastAssistantTotalUsage,
                                        size: session.contextWindowSize,
                                        cost: { amount: message.total_cost_usd, currency: "USD", },
                                    }),
                                });
                            }
                            if (session.cancelled)
                                return;
                                const compactMetadata = message.compact_metadata;
                    switch (message.subtype) {
                    case "conversation_reset": {
                        break;
                    }
                    }
    }
}
`;

const QWEN_ACP_CHUNK_FIXTURE = `function registerHttpServer(sessionMcpServers, httpServer, headers) {
sessionMcpServers[httpServer.name]=new MCPServerConfig(void 0,void 0,void 0,void 0,void 0,httpServer.url,Object.keys(headers).length>0?headers:void 0);
}
`;

function stagePackage(item, target) {
  const candidates = [
    path.join(npmRoot, "node_modules", item.pkg),
    path.join(npmRoot, "overlays", item.overlay ?? "", "node_modules", item.pkg),
  ];
  const installed = candidates.find((dir) => fs.existsSync(path.join(dir, "package.json")));
  if (installed) {
    let relFile = item.file;
    if (item.name === "qwen-code") {
      const chunk = fs.readdirSync(path.join(installed, "chunks")).find((name) => /^acpAgent-.*\.js$/.test(name));
      assert.ok(chunk, "qwen-code acpAgent chunk must exist");
      relFile = `chunks/${chunk}`;
    }
    fs.mkdirSync(path.dirname(path.join(target, relFile)), { recursive: true });
    fs.copyFileSync(path.join(installed, "package.json"), path.join(target, "package.json"));
    fs.copyFileSync(path.join(installed, relFile), path.join(target, relFile));
    if (item.name === "claude-agent-acp") {
      fs.mkdirSync(path.join(target, "dist/v1"), { recursive: true });
      fs.copyFileSync(path.join(installed, "dist/v1/acp-agent.js"), path.join(target, "dist/v1/acp-agent.js"));
    }
    return relFile;
  }
  if (item.name === "claude-agent-acp") {
    fs.mkdirSync(path.join(target, "dist/v1"), { recursive: true });
    fs.writeFileSync(path.join(target, "package.json"), JSON.stringify({ name: item.pkg, version: packageVersion(item.pkg) }));
    fs.writeFileSync(path.join(target, item.file), CLAUDE_MCP_SERVERS_FIXTURE);
    fs.writeFileSync(path.join(target, "dist/v1/acp-agent.js"), CLAUDE_ACP_AGENT_FIXTURE);
    return item.file;
  }
  if (item.name === "qwen-code") {
    fs.mkdirSync(path.join(target, "chunks"), { recursive: true });
    fs.writeFileSync(path.join(target, "package.json"), JSON.stringify({ name: item.pkg, version: packageVersion(item.pkg) }));
    fs.writeFileSync(path.join(target, item.file), QWEN_ACP_CHUNK_FIXTURE);
    return item.file;
  }
  throw new Error(`Bundled package missing for timeout test: ${item.pkg}`);
}

const packages = [
  { name: "codex-acp", pkg: "@agentclientprotocol/codex-acp", envKey: "FUSION_CODEX_ACP_ROOT", file: "dist/index.js", variable: "server", key: "tool_timeout_sec", timeout: 3605 },
  { name: "claude-agent-acp", overlay: "claude", pkg: "@agentclientprotocol/claude-agent-acp", envKey: "FUSION_CLAUDE_ACP_ROOT", file: "dist/mcp-servers.js", variable: "server", key: "timeout", timeout: 3605000 },
  { name: "qwen-code", overlay: "qwen", pkg: "@qwen-code/qwen-code", envKey: "FUSION_QWEN_ROOT", file: "chunks/acpAgent-fixture.js", timeout: 3605000 },
];

function timeoutSpread(source, item) {
  if (item.name === "qwen-code") {
    const match = source.match(/sessionMcpServers\[httpServer\.name\]=new MCPServerConfig\([^\n;]+\)/);
    assert.ok(match, "qwen-code must contain httpServer MCPServerConfig assignment");
    return match[0];
  }
  const pattern = new RegExp(`\\.\\.\\.\\(([^\\n]+?\\?\\s*\\{\\s*"?${item.key}"?\\s*:\\s*${item.timeout}\\s*\\}\\s*:\\s*\\{\\s*\\})\\)`, "g");
  const matches = [...source.matchAll(pattern)];
  assert.equal(matches.length, 1, `${item.name} must contain one timeout spread`);
  return matches[0][0];
}

function verifyTimeouts(source, item) {
  assert.ok(source.includes(APACHE_MODIFICATION_NOTICE), `${item.name} must carry Apache-2.0 modification notice`);
  if (source.includes("#!")) {
    assert.ok(source.startsWith("#!"), `${item.name} must preserve leading shebang`);
  }
  const spread = timeoutSpread(source, item);
  if (item.name === "qwen-code") {
    class MCPServerConfig {
      constructor(...args) { this.args = args; }
    }
    const evaluate = (name) => {
      const sessionMcpServers = {};
      const httpServer = { name, url: "http://127.0.0.1:9/mcp" };
      const headers = {};
      new Function("MCPServerConfig", "sessionMcpServers", "httpServer", "headers", spread)(
        MCPServerConfig, sessionMcpServers, httpServer, headers,
      );
      return { timeout: sessionMcpServers[name].args[8] };
    };
    for (const name of ["skymythos-user-question", "skymythos-platform-interaction"]) {
      assert.deepEqual(evaluate(name), { timeout: item.timeout }, `${item.name}: ${name}`);
    }
    for (const name of ["skymythos-platform", "foreign", "skymythos-user-question-extra", "skymythos-platform-interaction-extra"]) {
      assert.deepEqual(evaluate(name), { timeout: undefined }, `${item.name}: ${name}`);
    }
    return spread;
  }
  const evaluate = new Function(item.variable, `return ({${spread}})`);
  for (const name of ["skymythos-user-question", "skymythos-platform-interaction"]) {
    assert.deepEqual(evaluate({ name }), { [item.key]: item.timeout }, `${item.name}: ${name}`);
  }
  for (const name of ["skymythos-platform", "foreign", "skymythos-user-question-extra", "skymythos-platform-interaction-extra"]) {
    assert.deepEqual(evaluate({ name }), {}, `${item.name}: ${name}`);
  }
  return spread;
}

// 改名不能缩短用户确认时间；真实安装包的新装、旧补丁升级和重复执行都必须保持此行为。
test("ACP interaction timeouts survive clean install, legacy upgrade and repeated patching", (t) => {
  const temp = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-acp-timeout-"));
  t.after(() => fs.rmSync(temp, { recursive: true, force: true }));
  const roots = {};
  const files = {};
  for (const item of packages) {
    const target = path.join(temp, item.name);
    files[item.name] = stagePackage(item, target);
    roots[item.name] = target;
  }
  const apply = () => execFileSync(process.execPath, [patchScript], { env: {
    ...process.env,
    ...Object.fromEntries(packages.map((item) => [item.envKey, roots[item.name]])),
  }, encoding: "utf8" });

  apply();
  for (const item of packages) {
    const file = path.join(roots[item.name], files[item.name]);
    const source = fs.readFileSync(file, "utf8");
    const spread = verifyTimeouts(source, item);
    if (item.name === "qwen-code") {
      const legacy = "sessionMcpServers[httpServer.name]=new MCPServerConfig(void 0,void 0,void 0,void 0,void 0,httpServer.url,Object.keys(headers).length>0?headers:void 0)";
      fs.writeFileSync(file, source.replace(spread, legacy));
    } else {
      const key = item.name === "codex-acp" ? JSON.stringify(item.key) : item.key;
      const legacy = `...(${item.variable}.name === "skymythos-user-question" ? { ${key}: ${item.timeout} } : {})`;
      fs.writeFileSync(file, source.replace(spread, legacy));
    }
  }
  apply();
  const upgraded = packages.map((item) => fs.readFileSync(path.join(roots[item.name], files[item.name]), "utf8"));
  upgraded.forEach((source, i) => verifyTimeouts(source, packages[i]));
  apply();
  packages.forEach((item, i) => assert.equal(fs.readFileSync(path.join(roots[item.name], files[item.name]), "utf8"), upgraded[i]));
});
