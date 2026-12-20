#!/usr/bin/env node

import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { resolve } from "node:path";

const root = resolve(import.meta.dirname, "..");
const matrixPath = resolve(root, "api/openapi/http-api-migration-matrix.tsv");
const outputPath = resolve(root, "components/console/web/src/api/operation-map.ts");
const generatedRoot = resolve(root, "components/console/web/src/api/generated");
const openapiSource = resolve(root, "api/openapi/openapi.yaml");
const redocly = resolve(root, "node_modules/.bin/redocly");

function bundledOpenAPI() {
  const directory = mkdtempSync(resolve(tmpdir(), "fusion-openapi-"));
  const output = resolve(directory, "openapi.json");
  try {
    execFileSync(redocly, ["bundle", openapiSource, "--config", resolve(root, "api/openapi/redocly.yaml"), "--remove-unused-components", "--ext", "json", "--output", output], { stdio: "ignore" });
    return JSON.parse(readFileSync(output, "utf8"));
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}

function resolveReference(document, value) {
  if (!value?.$ref?.startsWith("#/")) return value;
  return value.$ref.slice(2).split("/").reduce((current, part) => current?.[part], document);
}

function schemaFields(document, input, seen = new Set()) {
  const schema = resolveReference(document, input);
  if (!schema || seen.has(schema)) return [];
  seen.add(schema);
  const fields = new Set(Object.keys(schema.properties ?? {}));
  for (const keyword of ["allOf", "anyOf", "oneOf"]) {
    for (const member of schema[keyword] ?? []) {
      const nested = schemaFields(document, member, seen);
      if (nested === null) return null;
      for (const field of nested) fields.add(field);
    }
  }
  if (fields.size === 0 && schema.type === "object" && schema.additionalProperties !== false) return null;
  return [...fields].sort();
}

function requiredSchemaFields(document, input, seen = new Set()) {
  const schema = resolveReference(document, input);
  if (!schema || seen.has(schema)) return [];
  seen.add(schema);
  const fields = new Set(schema.required ?? []);
  for (const member of schema.allOf ?? []) {
    for (const field of requiredSchemaFields(document, member, seen)) fields.add(field);
  }
  return [...fields].sort();
}

function normalizeGeneratedTypeScript(directory) {
  for (const entry of readdirSync(directory)) {
    const path = resolve(directory, entry);
    if (statSync(path).isDirectory()) {
      normalizeGeneratedTypeScript(path);
      continue;
    }
    if (!path.endsWith(".ts")) continue;
    const source = readFileSync(path, "utf8");
    const normalized = source.replace(/\n+$/, "\n");
    if (normalized !== source) writeFileSync(path, normalized);
  }
}
const queryPosts = new Set([
  "cowork.run.toolContent",
  "cowork.definition.check",
  "admin.embeddingGateway.discoverModels",
  "admin.embeddingGateway.probe",
  "admin.enterpriseConnector.verifyCredentials",
  "admin.llmGateway.discoverModels",
  "capability.resolve",
  "chat.sidecar.send",
  "chat.sessionFile.editControl.acquire",
  "chat.sessionFile.editControl.renew",
  "chat.sessionFile.editControl.release",
  "knowledgeBase.graph",
  "knowledgeBase.search",
  "observability.taskContent",
  "observability.taskMetrics",
  "observability.taskOverview",
  "observability.taskTrace",
  "task.followup-list",
  "task.workspace",
]);
const overrides = new Map([
  ["auth.me", { method: "GET", path: "/api/v1/auth/me" }],
  ["capability.resolve", { method: "POST", path: "/api/v1/capability/resolve" }],
]);
const openapi = bundledOpenAPI();

const [header, ...lines] = readFileSync(matrixPath, "utf8").trim().split("\n");
const columns = header.split("\t");
const index = Object.fromEntries(columns.map((name, position) => [name, position]));
const operations = lines
  .map((line) => line.split("\t"))
  .filter((row) => row[index.transport] === "http")
  .map((row) => {
    const alias = row[index.legacy_method];
    const override = overrides.get(alias);
    const method = override?.method ?? row[index.http_method];
    const path = override?.path ?? row[index.path];
    const operation = openapi.paths?.[path]?.[method.toLowerCase()];
    if (!operation) throw new Error(`HTTP operation ${alias} does not exist in OpenAPI: ${method} ${path}`);
    const parameters = [...(openapi.paths[path].parameters ?? []), ...(operation.parameters ?? [])].map((value) => resolveReference(openapi, value));
    const queryParameters = parameters.filter((value) => value?.in === "query");
    const requestBody = resolveReference(openapi, operation.requestBody);
    const bodySchema = requestBody?.content?.["application/json"]?.schema;
    return [alias, {
      method,
      path,
      idempotent: method === "POST" && !queryPosts.has(alias),
      queryFields: queryParameters.map((value) => value.name).sort(),
      requiredQueryFields: queryParameters.filter((value) => value.required).map((value) => value.name).sort(),
      bodyFields: bodySchema ? schemaFields(openapi, bodySchema) : [],
      requiredBodyFields: bodySchema ? requiredSchemaFields(openapi, bodySchema) : [],
    }];
  });

operations.push([
  "sandboxAccess.issue",
  {
    method: "POST",
    path: "/api/v1/sandbox-access/issue",
    idempotent: true,
    queryFields: [],
    requiredQueryFields: [],
    bodyFields: ["app", "attempt", "workNodeId", "taskId", "workspaceId"],
    requiredBodyFields: ["app", "taskId", "workspaceId"],
  },
]);

const content = `// Code generated by scripts/generate-http-operation-map.mjs; DO NOT EDIT.\n` +
  `export const operationMap = ${JSON.stringify(Object.fromEntries(operations), null, 2)} as const;\n\n` +
  `export type OperationAlias = keyof typeof operationMap;\n`;
const modelsShimPath = resolve(generatedRoot, "models.ts");
const modelsShimContent = `// Code generated by scripts/generate-http-operation-map.mjs; DO NOT EDIT.\n` +
  `export * from "./client.schemas";\n`;

if (process.argv.includes("--check")) {
  if (readFileSync(outputPath, "utf8") !== content || readFileSync(modelsShimPath, "utf8") !== modelsShimContent) {
    throw new Error("HTTP operation map or models barrel is stale; run pnpm api:generate:web");
  }
} else {
  writeFileSync(modelsShimPath, modelsShimContent);
  normalizeGeneratedTypeScript(generatedRoot);
  writeFileSync(outputPath, content);
}
