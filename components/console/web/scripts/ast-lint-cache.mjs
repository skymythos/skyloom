import crypto from "node:crypto";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

const CACHE_SCHEMA_VERSION = 1;
const MAX_BY_HASH_ENTRIES = 8000;

function resolveCacheDir(webRoot) {
  try {
    const raw = execFileSync("git", ["rev-parse", "--git-common-dir"], {
      cwd: webRoot,
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim();
    if (raw) {
      const commonDir = path.isAbsolute(raw) ? raw : path.resolve(webRoot, raw);
      return path.join(commonDir, "quality-cache", "web-ast-lint");
    }
  } catch {
    // 非 git 目录回退到包内缓存目录。
  }
  return path.join(webRoot, "node_modules", ".cache", "web-ast-lint");
}

export function computeToolKey(webRoot, relPaths) {
  const hash = crypto.createHash("sha256");
  hash.update(`web-ast-lint-v${CACHE_SCHEMA_VERSION}\0`);
  for (const rel of relPaths) {
    const full = path.join(webRoot, rel);
    hash.update(`${rel}\0`);
    if (fs.existsSync(full)) {
      hash.update(fs.readFileSync(full));
    } else {
      hash.update("<missing>");
    }
    hash.update("\0");
  }
  return hash.digest("hex");
}

function sha1File(fullPath) {
  return crypto.createHash("sha1").update(fs.readFileSync(fullPath)).digest("hex");
}

function loadCache(cacheFile, toolKey) {
  if (process.env.FUSION_NO_AST_LINT_CACHE === "1") {
    return { byFile: {}, byHash: {} };
  }
  try {
    const parsed = JSON.parse(fs.readFileSync(cacheFile, "utf8"));
    if (
      parsed &&
      parsed.version === CACHE_SCHEMA_VERSION &&
      parsed.toolKey === toolKey &&
      parsed.byFile &&
      typeof parsed.byFile === "object" &&
      parsed.byHash &&
      typeof parsed.byHash === "object"
    ) {
      return parsed;
    }
  } catch {
    // 损坏或不存在的缓存自动视为 miss。
  }
  return { byFile: {}, byHash: {} };
}

function saveCache(cacheFile, toolKey, byFile, byHash) {
  if (process.env.FUSION_NO_AST_LINT_CACHE === "1") return;
  try {
    const keys = Object.keys(byHash);
    let trimmedByHash = byHash;
    if (keys.length > MAX_BY_HASH_ENTRIES) {
      trimmedByHash = {};
      for (const rel of Object.keys(byFile)) {
        const entry = byFile[rel];
        if (entry?.sha1) {
          const hk = `${rel}\0${entry.sha1}`;
          if (Object.prototype.hasOwnProperty.call(byHash, hk)) {
            trimmedByHash[hk] = byHash[hk];
          }
        }
      }
    }
    fs.mkdirSync(path.dirname(cacheFile), { recursive: true });
    const tmp = `${cacheFile}.${process.pid}.tmp`;
    fs.writeFileSync(
      tmp,
      JSON.stringify({ version: CACHE_SCHEMA_VERSION, toolKey, byFile, byHash: trimmedByHash }),
    );
    fs.renameSync(tmp, cacheFile);
  } catch {
    // 缓存写入失败不阻断检查。
  }
}

/**
 * 基于单文件 mtimeNs/ctimeNs/size 快速路径 + 跨 worktree 内容 sha1 复用的纯 AST 检查缓存。
 * 仅对未命中的文件调用 inspectMisses(misses)，全命中时无需启动 TypeScript 编译器。
 */
export async function scanFilesWithCache({
  webRoot,
  sourceRoot,
  cacheName,
  toolFiles,
  files,
  inspectMisses,
}) {
  const toolKey = computeToolKey(webRoot, toolFiles);
  const cacheDir = resolveCacheDir(webRoot);
  const cacheFile = path.join(cacheDir, `${cacheName}-${toolKey.slice(0, 16)}.json`);
  const cached = loadCache(cacheFile, toolKey);
  const prevByFile = cached.byFile;
  const byHash = { ...cached.byHash };
  const nextByFile = {};
  const resultsByRel = new Map();
  const misses = [];
  let dirty = false;

  for (const full of files) {
    const rel = path.relative(sourceRoot, full).split(path.sep).join("/");
    const st = fs.statSync(full, { bigint: true });
    const mtimeNs = st.mtimeNs.toString();
    const ctimeNs = st.ctimeNs.toString();
    const size = Number(st.size);
    const prev = prevByFile[rel];

    if (prev && prev.mtimeNs === mtimeNs && prev.ctimeNs === ctimeNs && prev.size === size) {
      nextByFile[rel] = prev;
      resultsByRel.set(rel, prev.data);
      continue;
    }

    const sha1 = sha1File(full);
    const hashKey = `${rel}\0${sha1}`;
    if (Object.prototype.hasOwnProperty.call(byHash, hashKey)) {
      const data = byHash[hashKey];
      nextByFile[rel] = { mtimeNs, ctimeNs, size, sha1, data };
      resultsByRel.set(rel, data);
      dirty = true;
      continue;
    }

    misses.push({ full, rel, mtimeNs, ctimeNs, size, sha1, hashKey });
  }

  if (misses.length > 0) {
    const computed = await inspectMisses(misses);
    for (const miss of misses) {
      const data = computed.get(miss.rel);
      nextByFile[miss.rel] = {
        mtimeNs: miss.mtimeNs,
        ctimeNs: miss.ctimeNs,
        size: miss.size,
        sha1: miss.sha1,
        data,
      };
      byHash[miss.hashKey] = data;
      resultsByRel.set(miss.rel, data);
    }
    dirty = true;
  }

  if (dirty || Object.keys(prevByFile).length !== Object.keys(nextByFile).length) {
    saveCache(cacheFile, toolKey, nextByFile, byHash);
  }

  return files.map((full) => {
    const rel = path.relative(sourceRoot, full).split(path.sep).join("/");
    return resultsByRel.get(rel);
  });
}
