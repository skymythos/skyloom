// @vitest-environment node
import { mkdtemp, mkdir, readFile, rm, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { brotliDecompressSync, gunzipSync } from "node:zlib";
import { afterEach, describe, expect, it } from "vitest";
import { precompressDirectory } from "./precompress-assets";

const tempDirs: string[] = [];

afterEach(async () => {
  await Promise.all(tempDirs.splice(0).map((dir) => rm(dir, { recursive: true, force: true })));
});

async function makeTempDir() {
  const dir = await mkdtemp(join(tmpdir(), "precompress-test-"));
  tempDirs.push(dir);
  return dir;
}

describe("precompressDirectory", () => {
  it("为大于 1KB 的文本资源生成可无损解压的 .br 和 .gz，并保留原文件", async () => {
    const dir = await makeTempDir();
    await mkdir(join(dir, "assets"), { recursive: true });
    const jsBody = "export const message = 'hello world';\n".repeat(80);
    const cssBody = ".console-box { display: grid; gap: 8px; }\n".repeat(60);
    const htmlBody = "<!doctype html><html><body><div>Console</div></body></html>\n".repeat(40);
    const jsPath = join(dir, "assets", "app-123.js");
    const cssPath = join(dir, "assets", "app-123.css");
    const htmlPath = join(dir, "index.html");
    await Promise.all([
      writeFile(jsPath, jsBody),
      writeFile(cssPath, cssBody),
      writeFile(htmlPath, htmlBody),
    ]);

    const processed = await precompressDirectory(dir);
    expect(processed).toBe(3);

    for (const [filePath, expected] of [
      [jsPath, jsBody],
      [cssPath, cssBody],
      [htmlPath, htmlBody],
    ] as const) {
      expect(await readFile(filePath, "utf8")).toBe(expected);
      const br = await readFile(`${filePath}.br`);
      const gz = await readFile(`${filePath}.gz`);
      expect(br.length).toBeLessThan(Buffer.byteLength(expected));
      expect(gz.length).toBeLessThan(Buffer.byteLength(expected));
      expect(brotliDecompressSync(br).toString("utf8")).toBe(expected);
      expect(gunzipSync(gz).toString("utf8")).toBe(expected);
    }
  });

  it("跳过小于 1KB 的文件、已压缩二进制格式以及压缩无收益的文件", async () => {
    const dir = await makeTempDir();
    await mkdir(join(dir, "assets"), { recursive: true });
    const tinyJs = join(dir, "assets", "tiny.js");
    const pngFile = join(dir, "assets", "logo.png");
    const fontFile = join(dir, "assets", "font.woff2");
    const incompressibleJs = join(dir, "assets", "random.js");

    await writeFile(tinyJs, "export default 1;\n");
    await writeFile(pngFile, Buffer.alloc(2048, 0x89));
    await writeFile(fontFile, Buffer.alloc(2048, 0x77));
    // 确定性伪随机高熵字节（不可被 zlib 有效压缩）
    const entropy = Buffer.alloc(2048);
    let state = 0x12345678;
    for (let i = 0; i < entropy.length; i++) {
      state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
      entropy[i] = (state >>> 16) & 0xff;
    }
    await writeFile(incompressibleJs, entropy);

    await precompressDirectory(dir);

    for (const filePath of [tinyJs, pngFile, fontFile, incompressibleJs]) {
      await expect(stat(`${filePath}.br`)).rejects.toThrow();
      await expect(stat(`${filePath}.gz`)).rejects.toThrow();
    }
  });
});
