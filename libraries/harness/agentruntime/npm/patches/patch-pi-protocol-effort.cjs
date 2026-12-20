const fs = require("node:fs");
const path = require("node:path");
const { packageVersion } = require("../install.cjs");

// 只适配 Fusion 标记的协议模型；未标记模型保留上游默认和能力推断。
function replace(source, before, after) {
  if (source.includes(after)) {
    if (source.split(after).length !== 2) throw new Error("Pi patched source fingerprint changed");
    return source;
  }
  if (source.split(before).length !== 2) throw new Error(`Pi source fingerprint changed: ${before.slice(0, 90)}`);
  return source.replace(before, after);
}

function patchPiProtocolEffort(root) {
  const modules = path.join(root, "node_modules/@earendil-works");
  for (const name of ["pi-ai", "pi-agent-core", "pi-coding-agent"]) {
    const actual = JSON.parse(fs.readFileSync(path.join(modules, name, "package.json"), "utf8")).version;
    if (actual !== packageVersion(`@earendil-works/${name}`)) throw new Error(`Unsupported Pi version: ${name} ${actual}`);
  }
  const changes = new Map();
  function edit(file, before, after) {
    const target = path.join(modules, file);
    const source = changes.get(target) ?? fs.readFileSync(target, "utf8");
    changes.set(target, replace(source, before, after));
  }
  const models = "pi-ai/dist/models.js";
  edit(models, 'const EXTENDED_THINKING_LEVELS = ["off", "minimal", "low", "medium", "high", "xhigh", "max"];', `const EXTENDED_THINKING_LEVELS = ["off", "minimal", "low", "medium", "high", "xhigh", "max"];
export function isFusionProtocolEffort(model) {
    return model.thinkingLevelMap?.default === "default";
}
export function fusionProtocolEffort(model, level) {
    if (level === undefined || level === "default") return undefined;
    clampThinkingLevel(model, level);
    return level === "off" && model.api !== "anthropic-messages" ? "none" : level;
}`);
  edit(models, 'export function getSupportedThinkingLevels(model) {\n    if (!model.reasoning)', `export function getSupportedThinkingLevels(model) {
    if (isFusionProtocolEffort(model) && model.reasoning) {
        return ["default", ...EXTENDED_THINKING_LEVELS].filter((level) => typeof model.thinkingLevelMap[level] === "string");
    }
    if (!model.reasoning)`);
  edit(models, '    if (availableLevels.includes(level))\n        return level;\n    const requestedIndex', `    if (availableLevels.includes(level))
        return level;
    if (isFusionProtocolEffort(model)) throw new Error(\`Unsupported protocol thinking level: \${level}\`);
    const requestedIndex`);
  const schema = "pi-ai/dist/providers/model-schema.js";
  edit(
    schema,
    "export const ThinkingLevelMapSchema = object({\n    off: opt(ThinkingLevelMapValueSchema),",
    "export const ThinkingLevelMapSchema = object({\n    default: opt(ThinkingLevelMapValueSchema),\n    off: opt(ThinkingLevelMapValueSchema),",
  );

  const simple = "pi-ai/dist/api/simple-options.js";
  edit(simple, 'options?.reasoning ?? "off"', 'options?.reasoning ?? (model.thinkingLevelMap?.default === "default" ? "default" : "off")');
  const anthropic = "pi-ai/dist/api/anthropic-messages.js";
  edit(anthropic, 'import { calculateCost } from "../models.js";', 'import { calculateCost, isFusionProtocolEffort, fusionProtocolEffort } from "../models.js";');
  edit(anthropic, '    if (!options?.reasoning) {', `    if (isFusionProtocolEffort(model)) {
        const effort = fusionProtocolEffort(model, options?.reasoning);
        return stream(model, context, { ...base, effort, thinkingEnabled: effort === undefined ? undefined : true });
    }
    if (!options?.reasoning) {`);
  edit(anthropic, 'const effortMessages = model.compat?.supportsMidConvoEffort === true && !thinkingDisabled;', 'const effortMessages = !isFusionProtocolEffort(model) && model.compat?.supportsMidConvoEffort === true && !thinkingDisabled;');
  edit(anthropic, '    if (thinkingDisabled) {\n        // No effort is sent', `    if (isFusionProtocolEffort(model)) {
        const effort = fusionProtocolEffort(model, options?.effort);
        if (effort === "off") params.thinking = { type: "disabled" };
        else if (effort !== undefined) {
            params.thinking = { type: "adaptive", display: options?.thinkingDisplay ?? "summarized" };
            params.output_config = { effort };
        }
    }
    else if (thinkingDisabled) {
        // No effort is sent`);

  for (const api of ["openai-responses", "openai-completions"]) {
    const file = `pi-ai/dist/api/${api}.js`;
    const imports = api === "openai-completions" ? "calculateCost, clampThinkingLevel" : "clampThinkingLevel";
    edit(file, `import { ${imports} } from "../models.js";`, `import { ${imports}, isFusionProtocolEffort, fusionProtocolEffort } from "../models.js";`);
    edit(file, 'const reasoningEffort = clampedReasoning === "off" ? undefined : clampedReasoning;', 'const reasoningEffort = isFusionProtocolEffort(model) ? clampedReasoning : clampedReasoning === "off" ? undefined : clampedReasoning;');
    // Provider APIs also accept direct stream/complete calls, bypassing streamSimple.
    const samplingLevel = api === "openai-completions" ? "options?.reasoningEffort" : "reasoningEffort";
    edit(file, `resolveSamplingParams(model, ${samplingLevel} ?? "off", options?.samplingParams)`, `resolveSamplingParams(model, ${samplingLevel} ?? (isFusionProtocolEffort(model) ? "default" : "off"), options?.samplingParams)`);
  }
  const responses = "pi-ai/dist/api/openai-responses.js";
  edit(responses, '    if (!compat.supportsMidConvoEffort ||', '    if (isFusionProtocolEffort(model) || !compat.supportsMidConvoEffort ||');
  edit(responses, '    if (model.reasoning) {\n        if (reasoningEffort) {', `    if (isFusionProtocolEffort(model)) {
        const effort = fusionProtocolEffort(model, options?.reasoningEffort);
        if (effort !== undefined) {
            params.reasoning = { effort };
            params.include = ["reasoning.encrypted_content"];
        }
    }
    else if (model.reasoning) {
        if (reasoningEffort) {`);
  const completions = "pi-ai/dist/api/openai-completions.js";
  edit(completions, '    if (compat.thinkingFormat === "zai" && model.reasoning) {', `    if (isFusionProtocolEffort(model)) {
        const effort = fusionProtocolEffort(model, options?.reasoningEffort);
        if (effort !== undefined) params.reasoning_effort = effort;
    }
    else if (compat.thinkingFormat === "zai" && model.reasoning) {`);

  const agent = "pi-agent-core/dist/agent.js";
  edit(agent, 'this._state.thinkingLevel === "off" ? undefined : this._state.thinkingLevel', 'this._state.thinkingLevel === "off" && this._state.model.thinkingLevelMap?.default !== "default" ? undefined : this._state.thinkingLevel');
  const loop = "pi-agent-core/dist/agent-loop.js";
  for (const update of ["nextTurnSnapshot", "requestUpdate"]) {
    edit(loop, `${update}.thinkingLevel === "off"`, `${update}.thinkingLevel === "off" && (${update}.model ?? config.model).thinkingLevelMap?.default !== "default"`);
  }
  const runtime = "pi-coding-agent/dist/core/model-runtime.js";
  edit(runtime, 'options?.reasoning ?? "off",', 'options?.reasoning ?? (model.thinkingLevelMap?.default === "default" ? "default" : "off"),');
  edit(runtime, 'route.thinkingLevel === "off" ? undefined : route.thinkingLevel', 'route.thinkingLevel === "off" && route.model.thinkingLevelMap?.default !== "default" ? undefined : route.thinkingLevel');

  // 所有指纹通过后一次写入；重复调用不追加代码。
  for (const [file, source] of changes) {
    if (fs.readFileSync(file, "utf8") !== source) fs.writeFileSync(file, source);
  }
  const command = path.join(root, "node_modules/.bin/pi");
  const target = "../@earendil-works/pi-coding-agent/dist/cli.js";
  const current = fs.lstatSync(command);
  if (!current.isSymbolicLink()) throw new Error(`Refusing to replace installed file: ${command}`);
  if (fs.readlinkSync(command) !== target) {
    fs.unlinkSync(command);
    fs.symlinkSync(target, command);
  }
  fs.chmodSync(path.join(modules, "pi-coding-agent/dist/cli.js"), 0o755);
}

module.exports = { patchPiProtocolEffort };
if (require.main === module) patchPiProtocolEffort(path.resolve(__dirname, ".."));
