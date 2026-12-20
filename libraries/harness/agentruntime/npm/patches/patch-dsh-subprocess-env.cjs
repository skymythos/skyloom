const fs = require("node:fs");
const path = require("node:path");
const { packageVersion } = require("../install.cjs");

const beforeSnippet = `\tconst env = {};
\tfor (const [key, value] of Object.entries(process.env)) if (value !== void 0 && !SENSITIVE_ENV_PATTERN.test(key) && !key.toUpperCase().startsWith("DSH_")) env[key] = value;`;

const afterSnippet = `\tconst allow = new Set((process.env.FUSION_DSH_FORWARD_ENV ?? "").split(",").map((k) => k.trim()).filter(Boolean)); // fusion/dsh-forward-env
\tconst env = {};
\tfor (const [key, value] of Object.entries(process.env)) if (value !== void 0 && key !== "FUSION_DSH_FORWARD_ENV" && (!SENSITIVE_ENV_PATTERN.test(key) || allow.has(key)) && !key.toUpperCase().startsWith("DSH_")) env[key] = value;`;

function replaceSection(source, before, after) {
  if (source.includes(after)) {
    if (source.split(after).length !== 2) throw new Error("DSH subprocess env patched fingerprint changed");
    return source;
  }
  if (source.split(before).length !== 2) throw new Error("DSH subprocess env source fingerprint changed");
  return source.replace(before, after);
}

// 受管无头沙箱中按显式白名单透传用户/Vault 占位符环境变量，仍继续擦除 DSH_* 与未放行凭据。
function patchDeepSeekSubprocessEnv(root) {
  const directory = path.join(root, "node_modules/@deepseek-ai/dsh-subprocess");
  const actual = JSON.parse(fs.readFileSync(path.join(directory, "package.json"), "utf8")).version;
  if (actual !== packageVersion("@deepseek-ai/dsh-subprocess")) {
    throw new Error(`Unsupported DSH subprocess version: ${actual}`);
  }
  const file = path.join(directory, "lib/index.js");
  const original = fs.readFileSync(file, "utf8");
  const patched = replaceSection(original, beforeSnippet, afterSnippet);
  if (patched !== original) fs.writeFileSync(file, patched);
}

module.exports = { patchDeepSeekSubprocessEnv };
if (require.main === module) {
  patchDeepSeekSubprocessEnv(process.argv[2] ?? path.resolve(__dirname, ".."));
}
