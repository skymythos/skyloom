import fs from "node:fs";
import path from "node:path";
import { expect, it } from "vitest";
import { operationMap } from "../src/api/operation-map";
import { collectReferencedOperationNames } from "./operation-map-prune";

it("保留 http-api 引用的全部 operationMap alias（含无点号驼峰键名）", () => {
  const srcRoot = path.resolve("src");
  const used = collectReferencedOperationNames(srcRoot);
  const httpApiSource = fs.readFileSync(path.join(srcRoot, "lib", "http-api.ts"), "utf8");

  const expectedDotless = [
    "employeeWorkNodeDefinition",
  ];
  for (const alias of expectedDotless) {
    expect(operationMap).toHaveProperty(alias);
    expect(used.has(alias)).toBe(true);
  }

  const requestPattern = /requestHTTP(?:Envelope)?(?:<[^>]+>)?\(\s*"([^"]+)"/g;
  let match: RegExpExecArray | null;
  while ((match = requestPattern.exec(httpApiSource)) !== null) {
    const alias = match[1];
    expect(operationMap).toHaveProperty(alias);
    expect(used.has(alias)).toBe(true);
  }
});
