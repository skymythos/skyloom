import { parse } from "@babel/parser";
import { parse as parseYaml } from "yaml";
import { execFileSync } from "node:child_process";
import { readFileSync, readdirSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const web = "components/console/web/src";
const aliasFunctions = new Set(["requestHTTP", "requestHTTPEnvelope", "listAllPages"]);

export function walk(node, visit, owner = "") {
  if (!node || typeof node !== "object") return;
  if (node.type === "FunctionDeclaration") owner = node.id?.name ?? owner;
  if (node.type === "VariableDeclarator" && /FunctionExpression$/.test(node.init?.type ?? "")) owner = node.id.name;
  visit(node, owner);
  for (const [key, value] of Object.entries(node)) {
    if (["loc", "comments", "tokens", "extra"].includes(key)) continue;
    if (Array.isArray(value)) value.forEach(child => walk(child, visit, owner));
    else if (value?.type) walk(value, visit, owner);
  }
}

function syntax(source, file) {
  return parse(source, { sourceType: "module", plugins: ["typescript", "jsx"], sourceFilename: file });
}

function text(node) {
  if (node?.type === "StringLiteral") return node.value;
  if (node?.type === "TemplateLiteral" && node.expressions.length === 0) return node.quasis[0].value.cooked;
  return null;
}

function files(directory) {
  return readdirSync(directory, { withFileTypes: true }).flatMap(entry => {
    const path = join(directory, entry.name);
    return entry.isDirectory() ? files(path) : /\.[cm]?[jt]sx?$/.test(path) ? [path] : [];
  });
}

function imports(ast, file) {
  const result = new Map();
  walk(ast, node => {
    if (node.type !== "ImportDeclaration" || node.importKind === "type") return;
    for (const specifier of node.specifiers) {
      if (specifier.importKind === "type") continue;
      result.set(specifier.local.name, { source: node.source.value,
        imported: specifier.imported?.name ?? "*", path: resolve(dirname(file), node.source.value) });
    }
  });
  return result;
}

export function frontendReferences(source, file, generated = new Map()) {
  const ast = syntax(source, file);
  const bindings = imports(ast, file);
  const refs = [];
  walk(ast, (node, owner) => {
    if (node.type !== "CallExpression" && node.type !== "NewExpression") return;
    const callee = node.callee;
    const local = callee.type === "Identifier" ? callee.name : callee.object?.name;
    const binding = bindings.get(local);
    const name = binding?.imported === "*" ? callee.property?.name : binding?.imported ?? local;
    const evidence = { file, line: node.loc.start.line, owner };
    if (aliasFunctions.has(name) && (binding?.source.endsWith("http-api") || (!binding && file.endsWith("/lib/http-api.ts")))) {
      refs.push({ ...evidence, kind: "alias", value: text(node.arguments[0]), expression: source.slice(node.start, node.end).slice(0, 160) });
    } else if (binding?.source.includes("/generated/")) {
      const operation = generated.get(`${binding.path}:${name}`);
      if (operation) refs.push({ ...evidence, kind: "generated", ...operation });
      else refs.push({ ...evidence, kind: "dynamic-generated", value: `${binding.source}:${name}` });
    } else if (["fetch", "EventSource", "WebSocket"].includes(local)) {
      const value = text(node.arguments[0]);
      const method = node.arguments[1]?.properties?.find(item => item.key?.name === "method" || item.key?.value === "method");
      refs.push({ ...evidence, kind: local, value, method: text(method?.value) ?? "GET" });
    }
  });
  return refs;
}

export function generatedDeclarations(source, file) {
  const result = new Map();
  const ast = syntax(source, file);
  const urls = new Map();
  walk(ast, (node, owner) => {
    if (node.type !== "TemplateLiteral" && node.type !== "StringLiteral") return;
    const prefix = node.type === "TemplateLiteral" ? node.quasis[0].value.cooked : node.value;
    if (prefix?.startsWith("/api/") && (node.type !== "TemplateLiteral" || node.expressions.length === 0 || prefix.includes("?"))) {
      urls.set(owner, prefix.split("?")[0]);
    }
  });
  walk(ast, (node, owner) => {
    if (node.type !== "CallExpression" || node.callee.name !== "httpClient") return;
    const path = urls.get(node.arguments[0]?.callee?.name);
    const method = node.arguments[1]?.properties?.find(item => item.key?.name === "method");
    if (path && text(method?.value)) result.set(`${file.replace(/\.ts$/, "")}:${owner}`, { path, method: text(method.value) });
  });
  return result;
}

function generatedOperations() {
  return new Map(files(join(root, web, "api/generated"))
    .filter(file => !file.includes("/models/") && !file.endsWith("/client.schemas.ts") && !file.endsWith("/models.ts"))
    .flatMap(file => [...generatedDeclarations(readFileSync(file, "utf8"), file)]));
}

function operationAliases() {
  const ast = syntax(readFileSync(join(root, web, "api/operation-map.ts"), "utf8"), "operation-map.ts");
  const aliases = new Map();
  walk(ast, node => {
    if (node.type !== "VariableDeclarator" || node.id.name !== "operationMap") return;
    const object = node.init.type === "TSAsExpression" ? node.init.expression : node.init;
    for (const property of object.properties) {
      const fields = Object.fromEntries(property.value.properties.map(field => [text(field.key) ?? field.key.name, text(field.value)]));
      aliases.set(text(property.key), { path: fields.path, method: fields.method });
    }
  });
  if (!aliases.size) throw new Error("operation-map 为空或格式无法识别");
  return aliases;
}

function goOperationIDs() {
  const source = readFileSync(join(root, "components/control-plane/internal/transport/httpapi/operation/operation_ids.gen.go"), "utf8");
  return new Map([...source.matchAll(/"([A-Z]+ [^"]+)":\s*"([^"]+)"/g)].map(match => [match[1], match[2]]));
}

export function contractOperations(document) {
  const methods = new Set(["get", "post", "put", "patch", "delete", "head", "options", "trace"]);
  const operations = Object.entries(document.paths).flatMap(([path, entry]) =>
    Object.entries(entry).filter(([method]) => methods.has(method))
      .map(([method, operation]) => [method.toUpperCase(), path, operation.operationId]));
  if (!operations.length || operations.some(([, , id]) => typeof id !== "string" || !id)) throw new Error("OpenAPI 操作为空或缺少 operationId");
  if (new Set(operations.map(([, , id]) => id)).size !== operations.length) throw new Error("OpenAPI operationId 重复");
  return operations;
}

export function reconcile(operations, aliases, backend, refs, ids, declarations = []) {
  const findings = [];
  const add = (id, blocking, detail) => findings.push({ id: `api:${id}`, blocking, ...detail });
  const contracts = new Map(operations.map(([method, path, operationId]) => [`${method} ${path}`, { method, path, operationId, consumers: [], registrations: [] }]));
  for (const [key, item] of contracts) {
    item.registrations = backend.filter(entry => entry.pattern === item.path || entry.pattern === key
      || (entry.pattern.startsWith("/api/") && entry.pattern.endsWith("/") && item.path.startsWith(entry.pattern)));
    item.declarations = declarations.filter(entry => entry.pattern === key);
    if (!item.registrations.length && !item.declarations.length) add(`registration:${key}`, false, { classification: "no-static-registration", operation: key });
    if (ids.get(key) !== item.operationId) add(`operation-id:${key}`, true, { classification: "backend-id-mismatch", operation: key });
  }
  for (const [alias, target] of aliases) {
    if (!contracts.has(`${target.method} ${target.path}`)) add(`map:${alias}`, true, { classification: "alias-contract-mismatch", alias, ...target });
  }
  for (const [key] of ids) {
    if (!contracts.has(key)) add(`stale-backend-id:${key}`, true, { classification: "backend-id-without-contract", operation: key });
  }
  for (const ref of refs) {
    let target = ref;
    if (ref.kind === "alias" && ref.value !== null) {
      target = aliases.get(ref.value);
      if (!target) add(`unknown-alias:${ref.file}:${ref.value}`, true, { classification: "unknown-alias", ...ref });
    }
    if (ref.value === null || ref.kind === "dynamic-generated") {
      add(`dynamic:${ref.file}:${ref.line}`, false, { classification: "dynamic-reference-review", ...ref });
    } else if (target?.path || ref.value?.startsWith("/api/v1/")) {
      const path = target.path ?? ref.value.split("?")[0];
      const key = `${target.method} ${path}`;
      if (contracts.has(key)) contracts.get(key).consumers.push(ref);
      else add(`request:${ref.file}:${key}`, ref.kind === "generated", {
        classification: ref.kind === "generated" ? "generated-call-without-contract" : "request-without-contract-review", operation: key, ...ref });
    }
  }
  for (const [key, item] of contracts) {
    if (!item.consumers.length) add(`no-consumer:${key}`, false, { classification: "no-console-static-consumer", operation: key });
  }
  return { findings, operations: [...contracts.values()] };
}

function main() {
  const generated = generatedOperations();
  const refs = files(join(root, web)).filter(file => !file.includes("/api/generated/") && !file.endsWith("/api/operation-map.ts") && !/\.test\.|\/test\/|\.d\.ts$/.test(file))
    .flatMap(file => frontendReferences(readFileSync(file, "utf8"), relative(root, file), generated));
  const backend = JSON.parse(execFileSync("python3", ["scripts/quality/reachability_api_routes.py"], { cwd: root, encoding: "utf8", timeout: 30000 }));
  const production = JSON.parse(readFileSync(process.argv[2], "utf8"));
  const unusedFiles = new Set(production.issues.filter(item => item.files.length).map(item => item.file));
  const unusedExports = new Set(production.issues.flatMap(item => item.exports.map(value => `${item.file}:${value.name}`)));
  const productionRefs = refs.filter(ref => !unusedFiles.has(ref.file) && !unusedExports.has(`${ref.file}:${ref.owner}`));
  const operations = contractOperations(parseYaml(readFileSync(join(root, "api/openapi/bundle/openapi.yaml"), "utf8")));
  const result = reconcile(operations, operationAliases(), backend.registrations, productionRefs, goOperationIDs(), backend.declarations);
  console.log(JSON.stringify({ scope: "OpenAPI + operation-map + Go operation IDs + static registrations + Console references",
    limitation: "引用已排除 Knip 识别的未使用文件和导出；内部函数仍保守计入。动态 URL/别名和非 Console 消费者须人工核对。路由表声明与直接注册分别记录，均不证明运行时挂载或鉴权通过。",
    staticReferences: refs.length, productionReferences: productionRefs.length, generatedClients: generated.size, ...result }));
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) main();
