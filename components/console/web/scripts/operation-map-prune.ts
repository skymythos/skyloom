import fs from "node:fs";
import path from "node:path";

/** 收集源码中可能作为 operationMap 键名使用的静态字符串字面量（含带点号与无点号驼峰 alias）。 */
export function collectReferencedOperationNames(srcRoot: string): Set<string> {
  const referenced = new Set<string>();
  const skipDirs = new Set(["generated", "assets", "test"]);
  const literalPattern = /"([^"\\\n]+)"|'([^'\\\n]+)'|`([^`\\\n$]+)`/g;
  const walk = (directory: string) => {
    for (const entry of fs.readdirSync(directory, { withFileTypes: true })) {
      const fullPath = path.join(directory, entry.name);
      if (entry.isDirectory()) {
        if (!skipDirs.has(entry.name)) walk(fullPath);
        continue;
      }
      if (!/\.(ts|tsx)$/.test(entry.name) || /\.(test|spec)\.(ts|tsx)$/.test(entry.name)) continue;
      if (fullPath.replaceAll("\\", "/").endsWith("/src/api/operation-map.ts")) continue;
      const content = fs.readFileSync(fullPath, "utf8");
      let match: RegExpExecArray | null;
      literalPattern.lastIndex = 0;
      while ((match = literalPattern.exec(content)) !== null) {
        const value = match[1] ?? match[2] ?? match[3];
        if (value && !/\s/.test(value)) referenced.add(value);
      }
    }
  };
  walk(srcRoot);
  return referenced;
}
