const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { test } = require("node:test");
const { pathToFileURL } = require("node:url");
const { packageVersion } = require("../install.cjs");
const { patchDeepSeekSubprocessEnv } = require("./patch-dsh-subprocess-env.cjs");

const expectedVersion = packageVersion("@deepseek-ai/dsh-subprocess");

const fixtureSource = `const SENSITIVE_ENV_PATTERN = /KEY|PASSWORD|SECRET|TOKEN/i;
function proxyEnvironmentForChild() { return {}; }
export function scrubbedParentEnv() {
\tconst env = {};
\tfor (const [key, value] of Object.entries(process.env)) if (value !== void 0 && !SENSITIVE_ENV_PATTERN.test(key) && !key.toUpperCase().startsWith("DSH_")) env[key] = value;
\tfor (const [name, value] of Object.entries(proxyEnvironmentForChild())) if (value === void 0) Reflect.deleteProperty(env, name);
\telse env[name] = value;
\treturn env;
}
`;

function createFixtureRoot(t, source = fixtureSource, version = expectedVersion) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-dsh-subproc-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const pkgDir = path.join(dir, "node_modules/@deepseek-ai/dsh-subprocess");
  fs.mkdirSync(path.join(pkgDir, "lib"), { recursive: true });
  fs.writeFileSync(path.join(pkgDir, "package.json"), JSON.stringify({ name: "@deepseek-ai/dsh-subprocess", version, type: "module" }));
  fs.writeFileSync(path.join(pkgDir, "lib/index.js"), source);
  return { dir, file: path.join(pkgDir, "lib/index.js") };
}

test("DSH subprocess patch preserves only allowlisted sensitive env keys and keeps DSH_* and model key scrubbed", async (t) => {
  const { dir, file } = createFixtureRoot(t);
  patchDeepSeekSubprocessEnv(dir);
  const { scrubbedParentEnv } = await import(`${pathToFileURL(file).href}?v=${Date.now()}`);

  const saved = {
    PARTNER_API_KEY: process.env.PARTNER_API_KEY,
    GITHUB_TOKEN: process.env.GITHUB_TOKEN,
    FUSION_MODEL_API_KEY: process.env.FUSION_MODEL_API_KEY,
    DSH_HOME: process.env.DSH_HOME,
    DSH_SECRET_TOKEN: process.env.DSH_SECRET_TOKEN,
    FUSION_DSH_FORWARD_ENV: process.env.FUSION_DSH_FORWARD_ENV,
    ORDINARY_VAR: process.env.ORDINARY_VAR,
  };
  t.after(() => {
    for (const [k, v] of Object.entries(saved)) {
      if (v === undefined) delete process.env[k];
      else process.env[k] = v;
    }
  });

  process.env.PARTNER_API_KEY = "fph_partner_123";
  process.env.GITHUB_TOKEN = "fph_github_456";
  process.env.FUSION_MODEL_API_KEY = "lease_secret";
  process.env.DSH_HOME = "/tmp/dsh";
  process.env.DSH_SECRET_TOKEN = "dsh_internal";
  process.env.ORDINARY_VAR = "ok";

  delete process.env.FUSION_DSH_FORWARD_ENV;
  const defaultEnv = scrubbedParentEnv();
  assert.equal(defaultEnv.ORDINARY_VAR, "ok");
  assert.equal(defaultEnv.PARTNER_API_KEY, undefined);
  assert.equal(defaultEnv.GITHUB_TOKEN, undefined);
  assert.equal(defaultEnv.FUSION_MODEL_API_KEY, undefined);
  assert.equal(defaultEnv.DSH_HOME, undefined);

  process.env.FUSION_DSH_FORWARD_ENV = "PARTNER_API_KEY, GITHUB_TOKEN, DSH_SECRET_TOKEN";
  const allowlistedEnv = scrubbedParentEnv();
  assert.equal(allowlistedEnv.ORDINARY_VAR, "ok");
  assert.equal(allowlistedEnv.PARTNER_API_KEY, "fph_partner_123");
  assert.equal(allowlistedEnv.GITHUB_TOKEN, "fph_github_456");
  assert.equal(allowlistedEnv.FUSION_MODEL_API_KEY, undefined);
  assert.equal(allowlistedEnv.DSH_HOME, undefined);
  assert.equal(allowlistedEnv.DSH_SECRET_TOKEN, undefined);
  assert.equal(allowlistedEnv.FUSION_DSH_FORWARD_ENV, undefined);
});

test("DSH subprocess patch rejects unknown version and changed source without writing", (t) => {
  const { dir: badVerDir, file: badVerFile } = createFixtureRoot(t, fixtureSource, "0.0.0");
  assert.throws(() => patchDeepSeekSubprocessEnv(badVerDir), /Unsupported DSH subprocess version/);
  assert.equal(fs.readFileSync(badVerFile, "utf8"), fixtureSource);

  const altered = fixtureSource.replaceAll("SENSITIVE_ENV_PATTERN", "OTHER_ENV_PATTERN");
  const { dir: badSrcDir, file: badSrcFile } = createFixtureRoot(t, altered);
  assert.throws(() => patchDeepSeekSubprocessEnv(badSrcDir), /source fingerprint changed/);
  assert.equal(fs.readFileSync(badSrcFile, "utf8"), altered);
});

test("DSH subprocess patch is idempotent and applies cleanly to installed package when present", (t) => {
  const { dir, file } = createFixtureRoot(t);
  patchDeepSeekSubprocessEnv(dir);
  const patched = fs.readFileSync(file, "utf8");
  const origWrite = fs.writeFileSync;
  fs.writeFileSync = () => { throw new Error("idempotent patch must not rewrite"); };
  try {
    patchDeepSeekSubprocessEnv(dir);
  } finally {
    fs.writeFileSync = origWrite;
  }
  assert.equal(fs.readFileSync(file, "utf8"), patched);

  const repoRoot = process.env.FUSION_HARNESSES_NPM_ROOT ?? path.resolve(__dirname, "..");
  const installed = path.join(repoRoot, "node_modules/@deepseek-ai/dsh-subprocess/lib/index.js");
  if (fs.existsSync(installed)) {
    patchDeepSeekSubprocessEnv(repoRoot);
    assert.match(fs.readFileSync(installed, "utf8"), /fusion\/dsh-forward-env/);
  }
});
