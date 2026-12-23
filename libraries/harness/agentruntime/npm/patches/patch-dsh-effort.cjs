const fs = require("node:fs");
const path = require("node:path");
const { packageVersion } = require("../install.cjs");

function replaceSection(source, before, after) {
  if (source.includes(after)) {
    if (source.split(after).length !== 2) throw new Error("DSH effort patched fingerprint changed");
    return source;
  }
  if (source.split(before).length !== 2) throw new Error("DSH effort source fingerprint changed");
  return source.replace(before, after);
}

// DSH 自身也定义了档位与 off 转换；受管协议标记须完整传到共用 pi-ai。
function patchDeepSeekEffort(root) {
  const directory = path.join(root, "node_modules/@deepseek-ai/dsh-llm-pi-ai");
  const actual = JSON.parse(fs.readFileSync(path.join(directory, "package.json"), "utf8")).version;
  if (actual !== packageVersion("@deepseek-ai/dsh-llm-pi-ai")) throw new Error(`Unsupported DSH pi-ai version: ${actual}`);
  const file = path.join(directory, "lib/index.js");
  let source = fs.readFileSync(file, "utf8");
  source = replaceSection(source, "const THINKING_LEVELS = Object.keys({\n\toff: true,", "const THINKING_LEVELS = Object.keys({\n\tdefault: true, // fusion/protocol-effort\n\toff: true,");
  source = replaceSection(source, `function getSupportedThinkingLevels(model) {
\tif (!model.reasoning) return ["off"];
\treturn THINKING_LEVELS.filter((level) => {
\t\tconst mapped = model.thinkingLevelMap?.[level];`, `function getSupportedThinkingLevels(model) {
\tif (!model.reasoning) return ["off"];
\tconst managed = model.thinkingLevelMap?.default === "default";
\treturn THINKING_LEVELS.filter((level) => {
\t\tconst mapped = model.thinkingLevelMap?.[level];
\t\tif (managed) return typeof mapped === "string";
\t\tif (level === "default") return false;`);
  source = replaceSection(source, `function profileOptions(profile, reasoning, apiKey) {
\tconst enabledReasoning = reasoning === "off" ? void 0 : reasoning;`, `function profileOptions(profile, reasoning, apiKey, model) {
\tconst enabledReasoning = reasoning === "off" && model.thinkingLevelMap?.default !== "default" ? void 0 : reasoning;`);
  source = replaceSection(source, "...profileOptions(profile, reasoning, apiKey),", "...profileOptions(profile, reasoning, apiKey, model),");
  if (fs.readFileSync(file, "utf8") !== source) fs.writeFileSync(file, source);
}

module.exports = { patchDeepSeekEffort };
if (require.main === module) patchDeepSeekEffort(process.argv[2] ?? path.resolve(__dirname, ".."));
