import assert from "node:assert/strict";
import { test } from "node:test";
import { resolve } from "node:path";
import { contractOperations, frontendReferences, generatedDeclarations, reconcile } from "./reachability-api.mjs";

const file = "components/console/web/src/lib/example.ts";
const operations = [["GET", "/api/v1/example/get", "exampleGet"]];
const aliases = new Map([["example.get", { method: "GET", path: "/api/v1/example/get" }]]);
const ids = new Map([["GET /api/v1/example/get", "exampleGet"]]);
const registrations = [{ pattern: "/api/v1/example/get", file: "routes.go" }];

test("AST ignores comments and inert strings, follows renamed and namespace imports", () => {
  const source = `import { requestHTTP as send } from "./http-api";
    import * as api from "./http-api";
    // send("removed.comment", {});
    const documentation = 'send("removed.string", {})';
    export const read = () => send("example.get", {});
    export function other() { return api.requestHTTP(\`example.get\`, {}); }`;
  const refs = frontendReferences(source, file);
  assert.deepEqual(refs.map(ref => [ref.kind, ref.value, ref.owner]), [
    ["alias", "example.get", "read"], ["alias", "example.get", "other"],
  ]);
});

test("generated clients resolve local aliases to the actual method and path", () => {
  const generated = new Map([[`${resolve("components/console/web/src/api/generated/example/example")}:exampleGet`,
    { method: "GET", path: "/api/v1/example/get" }]]);
  const refs = frontendReferences('import { exampleGet as load } from "../api/generated/example/example"; load();', file, generated);
  assert.equal(refs[0].path, "/api/v1/example/get");
  assert.equal(refs[0].kind, "generated");
});

test("generated query builders retain the static path without treating query interpolation as a dynamic route", () => {
  const source = 'export const getUrl = () => query ? `/api/v1/example/get?${query}` : `/api/v1/example/get`; export const read = () => httpClient(getUrl(), { method: "GET" });';
  const result = generatedDeclarations(source, "/generated/example.ts");
  assert.deepEqual(result.get("/generated/example:read"), { method: "GET", path: "/api/v1/example/get" });
  assert.equal(generatedDeclarations('const url = () => `/api/v1/${id}`; const read = () => httpClient(url(), { method: "GET" });', "/example.ts").size, 0);
});

test("dynamic aliases and URLs remain explicit review items", () => {
  const refs = frontendReferences('import { requestHTTP } from "./http-api"; requestHTTP(alias, {}); fetch(`/api/v1/${name}`);', file);
  const report = reconcile(operations, aliases, registrations, refs, ids);
  assert.equal(report.findings.filter(item => item.classification === "dynamic-reference-review").length, 2);
  assert.equal(report.findings.filter(item => item.blocking).length, 0);
});

test("unknown aliases block while missing Console consumers remain candidates", () => {
  const refs = frontendReferences('import { requestHTTP } from "./http-api"; requestHTTP("removed.get", {});', file);
  const report = reconcile(operations, aliases, registrations, refs, ids);
  assert.equal(report.findings.filter(item => item.blocking).length, 1);
  assert.equal(report.findings.find(item => item.classification === "no-console-static-consumer").blocking, false);
});

test("generated callers missing from OpenAPI block; raw protocol URLs and unrelated local helpers require review", () => {
  const refs = [{ kind: "generated", method: "GET", path: "/api/v1/removed", file, line: 1 },
    ...frontendReferences('fetch("/api/v1/protocol-exception");', file)];
  const report = reconcile(operations, aliases, registrations, refs, ids);
  assert.equal(report.findings.filter(item => item.blocking).length, 1);
  assert.equal(report.findings.find(item => item.classification === "generated-call-without-contract").blocking, true);
  assert.equal(frontendReferences('function requestHTTP(url) {} requestHTTP("unrelated");', file).length, 0);
});

test("contract drift, stale backend IDs and alias targets are deterministic failures", () => {
  const report = reconcile(operations, new Map([["broken", { method: "POST", path: "/api/v1/missing" }]]), [], [],
    new Map([["POST /api/v1/stale", "stale"]]));
  assert.deepEqual(report.findings.filter(item => item.blocking).map(item => item.classification).sort(),
    ["alias-contract-mismatch", "backend-id-mismatch", "backend-id-without-contract"]);
  assert.equal(report.findings.find(item => item.classification === "no-static-registration").blocking, false);
});

test("both generated and raw HTTP callers contribute consumer evidence", () => {
  const refs = [{ kind: "generated", method: "GET", path: "/api/v1/example/get", file, line: 1 },
    ...frontendReferences('fetch("/api/v1/example/get?query=x");', file)];
  const report = reconcile(operations, aliases, registrations, refs, ids);
  assert.equal(report.operations[0].consumers.length, 2);
  assert.deepEqual(report.findings, []);
});

test("syntax errors fail analysis instead of silently returning no callers", () => {
  assert.throws(() => frontendReferences("export function {", file));
});

test("OpenAPI covers PUT and DELETE as well as query/command methods", () => {
  const operations = contractOperations({ paths: { "/api/v1/memory": { parameters: [],
    get: { operationId: "read" }, put: { operationId: "save" }, delete: { operationId: "delete" } } } });
  assert.deepEqual(operations.map(([method]) => method), ["GET", "PUT", "DELETE"]);
  assert.throws(() => contractOperations({ paths: { "/x": { get: {} } } }));
  assert.throws(() => contractOperations({ paths: { "/x": { get: { operationId: "same" }, post: { operationId: "same" } } } }));
});
