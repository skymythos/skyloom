import { describe, expect, it } from "vitest";
import type { ConversationFile } from "./types";
import { parseChatFileTarget, resolveChatFileTarget } from "./chat-file-target";

const file = (path: string): ConversationFile => ({ path, name: path.split("/").at(-1)!, kind: "file", size: 1, modifiedAt: "", text: true });
const target = (path: string) => ({ path });

describe("聊天文件引用解析", () => {
  it.each(["artifacts/skills-optimization-analysis-r2.md", "src/中文.tsx", "Dockerfile", ".env", ".gitignore", "README", "./docs/report.md", "/workspace/thread/repositories/app/src/main.ts"])("识别文件 %s", value => {
    expect(parseChatFileTarget(value)?.path).toBe(value.replace(/^\.\//, ""));
  });
  it.each(["图片描述 (1).pdf", "artifacts/周报 (最终版).docx", "我的 报告.pdf", "docs/周报 (最终版).docx", "reports/2026 Q1/summary.pdf"])("行内代码模式支持含空格与括号的文件名 %s", value => {
    expect(parseChatFileTarget(value, { quoted: true })?.path).toBe(value);
    expect(parseChatFileTarget("cat src/a.ts", { quoted: true })).toBeUndefined();
    expect(parseChatFileTarget("git status", { quoted: true })).toBeUndefined();
  });
  it.each(["artifacts/周报(最终版).md", "artifacts/report(1).pdf", "docs/设计（终稿）.md"])("裸文本模式支持含中英文括号的文件名 %s", value => {
    expect(parseChatFileTarget(value)?.path).toBe(value);
  });
  it.each([
    ["src/a.ts:193", 193, 193], ["src/a.ts:L12", 12, 12], ["src/a.ts:12:8", 12, 12],
    ["src/a.ts#L12-L20", 12, 20], ["src/a.ts:12-20", 12, 20],
  ])("保留行号 %s", (value, startLine, endLine) => {
    expect(parseChatFileTarget(String(value))).toEqual({ path: "src/a.ts", startLine, endLine });
  });
  it.each(["https://site.test/a.md", "file:///tmp/a.md", "git status", "cat src/a.ts", "../a.md", "src/../a.ts", "src//a.ts", "a.ts;whoami", "src/*.ts", "src/a?.ts", "$(cat).md", "~/a.md", "a.ts#L20-L2", "a.ts:0", "a.ts:999999999999999999999", "--output.md", "README ", "src/", "npm"])("保留非文件或无效引用为普通文本 %s", value => {
    expect(parseChatFileTarget(value)).toBeUndefined();
  });
});

describe("聊天文件引用定位", () => {
  it("显式目录去掉 scope 前缀，并保留行号", () => {
    expect(resolveChatFileTarget({ path: "artifacts/report.md", startLine: 2, endLine: 4 }, { repositories: [] })).toEqual({ scope: "artifacts", path: "report.md", startLine: 2, endLine: 4 });
    expect(resolveChatFileTarget(target("repositories/app/src/a.ts"), { repositories: [{ path: "app" }] })).toEqual({ scope: "repositories", path: "app/src/a.ts" });
  });
  it("仓库内真实 artifacts 文件优先于同名前缀的产物", () => {
    expect(resolveChatFileTarget(target("artifacts/report.md"), { repositories: [{ path: "team/app" }], files: { repositories: [file("team/app/artifacts/report.md")], artifacts: [file("report.md")] } })).toEqual({ scope: "repositories", path: "team/app/artifacts/report.md" });
  });
  it("根据真实列表匹配仓库相对路径，多仓库仅一个匹配时可定位", () => {
    expect(resolveChatFileTarget(target("src/a.ts"), { repositories: [{ path: "one" }, { path: "two" }], files: { repositories: [file("two/src/a.ts")] } })).toEqual({ scope: "repositories", path: "two/src/a.ts" });
  });
  it("多个仓库同名文件不猜测，即使有产物同名", () => {
    expect(resolveChatFileTarget(target("artifacts/report.md"), { repositories: [{ path: "one" }, { path: "two" }], files: { repositories: [file("one/artifacts/report.md"), file("two/artifacts/report.md")], artifacts: [file("report.md")] } })).toBeUndefined();
  });
  it("唯一仓库尚未同步列表时仍可尝试读取，但多个仓库不猜测", () => {
    expect(resolveChatFileTarget(target("src/a.ts"), { repositories: [{ path: "team/app" }] })).toEqual({ scope: "repositories", path: "team/app/src/a.ts" });
    expect(resolveChatFileTarget(target("src/a.ts"), { repositories: [{ path: "one" }, { path: "two" }] })).toBeUndefined();
  });
  it("文件已含仓库路径时不重复添加，project 列表可以提供匹配证据", () => {
    expect(resolveChatFileTarget(target("team/app/src/a.ts"), { repositories: [{ path: "team/app" }] })).toEqual({ scope: "repositories", path: "team/app/src/a.ts" });
    expect(resolveChatFileTarget(target("src/a.ts"), { repositories: [{ path: "app" }, { path: "other" }], files: { project: [file("repositories/app/src/a.ts")] } })).toEqual({ scope: "repositories", path: "app/src/a.ts" });
  });
  it("明确产物路径即使列表没有记录也保留读取机会", () => {
    expect(resolveChatFileTarget(target("artifacts/new.md"), { repositories: [{ path: "app" }], files: { artifacts: [] } })).toEqual({ scope: "artifacts", path: "new.md" });
  });
  it("无 scope 的单文件按真实列表定位，多个 scope 同名不猜测", () => {
    expect(resolveChatFileTarget(target("result.md"), { repositories: [], files: { artifacts: [file("result.md")] } })).toEqual({ scope: "artifacts", path: "result.md" });
    expect(resolveChatFileTarget(target("result.md"), { repositories: [], files: { artifacts: [file("result.md")], inputs: [file("result.md")] } })).toBeUndefined();
  });
  it("仅映射已知根之下的绝对文件路径，边界相似路径不能命中", () => {
    const context = { rootPath: "/workspace/thread/", repositories: [{ path: "app" }] };
    expect(resolveChatFileTarget(target("/workspace/thread/repositories/app/src/a.ts"), context)).toEqual({ scope: "repositories", path: "app/src/a.ts" });
    expect(resolveChatFileTarget(target("/workspace/thread/artifacts/report.md"), context)).toEqual({ scope: "artifacts", path: "report.md" });
    expect(resolveChatFileTarget(target("/workspace/thread/config.md"), context)).toEqual({ scope: "project", path: "config.md" });
    expect(resolveChatFileTarget(target("/workspace/thread-other/a.ts"), context)).toBeUndefined();
    expect(resolveChatFileTarget(target("/etc/passwd"), context)).toBeUndefined();
  });
  it("支持容器根前缀与 /(artifacts|inputs|repositories)/ 段剥离兜底解析", () => {
    expect(resolveChatFileTarget(target("/workspace/artifacts/report.md"), { repositories: [] })).toEqual({ scope: "artifacts", path: "report.md" });
    expect(resolveChatFileTarget(target("/sandbox/session-1/inputs/data.csv"), { repositories: [] })).toEqual({ scope: "inputs", path: "data.csv" });
    expect(resolveChatFileTarget(target("/tmp/run/repositories/app/src/index.ts"), { repositories: [] })).toEqual({ scope: "repositories", path: "app/src/index.ts" });
    expect(resolveChatFileTarget(target("/workspace/report.md"), { repositories: [], files: { artifacts: [file("report.md")] } })).toEqual({ scope: "artifacts", path: "report.md" });
  });
});
