import { constants, brotliCompress as brotliCompressCb, gzip as gzipCb } from "node:zlib";
import { readdir, readFile, stat, writeFile } from "node:fs/promises";
import { extname, join, resolve } from "node:path";
import { promisify } from "node:util";
import type { Plugin } from "vite";

const brotliCompress = promisify(brotliCompressCb);
const gzip = promisify(gzipCb);

const MIN_COMPRESS_BYTES = 1024;
const COMPRESSION_CONCURRENCY = 8;
const COMPRESSIBLE_EXTENSIONS = new Set([
  ".js",
  ".mjs",
  ".css",
  ".json",
  ".svg",
  ".html",
  ".yaml",
  ".txt",
  ".xml",
]);

async function collectFiles(directory: string): Promise<string[]> {
  const entries = await readdir(directory, { withFileTypes: true });
  const nested = await Promise.all(entries.map(async (entry) => {
    const full = join(directory, entry.name);
    if (entry.isDirectory()) return collectFiles(full);
    if (!entry.isFile()) return [];
    const ext = extname(entry.name).toLowerCase();
    if (!COMPRESSIBLE_EXTENSIONS.has(ext)) return [];
    return [full];
  }));
  return nested.flat();
}

async function compressOne(filePath: string): Promise<void> {
  const fileStat = await stat(filePath);
  if (fileStat.size < MIN_COMPRESS_BYTES) return;
  const raw = await readFile(filePath);
  if (raw.length < MIN_COMPRESS_BYTES) return;
  const threshold = raw.length * 0.95;
  const [br, gz] = await Promise.all([
    brotliCompress(raw, {
      params: {
        [constants.BROTLI_PARAM_QUALITY]: 11,
        [constants.BROTLI_PARAM_SIZE_HINT]: raw.length,
      },
    }),
    gzip(raw, { level: 9 }),
  ]);
  const writes: Promise<void>[] = [];
  if (br.length < threshold) writes.push(writeFile(`${filePath}.br`, br));
  if (gz.length < threshold) writes.push(writeFile(`${filePath}.gz`, gz));
  if (writes.length > 0) await Promise.all(writes);
}

/** 为构建目录中的可压缩文本静态资源生成同路径 .br 与 .gz 伴随文件。 */
export async function precompressDirectory(rootDir: string): Promise<number> {
  const files = await collectFiles(rootDir);
  let cursor = 0;
  async function worker() {
    while (cursor < files.length) {
      const index = cursor++;
      await compressOne(files[index]!);
    }
  }
  const workers = Array.from(
    { length: Math.min(COMPRESSION_CONCURRENCY, files.length) },
    () => worker(),
  );
  await Promise.all(workers);
  return files.length;
}

/** Vite 构建期预压缩插件；仅在 production build 结束后写入 .br / .gz 伴随产物。 */
export function precompressAssets(): Plugin {
  let root = "";
  let outDir = "dist";
  let isBuild = false;
  return {
    name: "fusion-precompress-assets",
    apply: "build",
    configResolved(config) {
      root = config.root;
      outDir = config.build.outDir;
      isBuild = config.command === "build";
    },
    async closeBundle() {
      if (!isBuild) return;
      await precompressDirectory(resolve(root, outDir));
    },
  };
}
