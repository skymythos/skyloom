// @vitest-environment jsdom

import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { FileTypeIcon } from "./file-type-icon";

function iconType(path: string) {
 const { container } = render(<FileTypeIcon path={path} />);
 return container.firstElementChild;
}

describe("FileTypeIcon", () => {
 it.each([
  ["README.MDX", "markdown"],
  ["src\\worker.PYI", "python"],
  ["go.mod", "go"],
  ["config.JSON5", "json"],
  ["deployment.yml", "yaml"],
  ["index.cjs", "javascript"],
  ["server.mts", "typescript"],
  ["page.tsx", "react"],
  ["scripts/setup.fish", "shell"],
  ["Dockerfile.dev", "docker"],
  ["nested/.gitignore", "git"],
  [".env.production", "settings"],
  ["public/logo.SVG", "image"],
  ["archive.tar.gz", "archive"],
  ["notes.txt", "text"],
 ])("识别 %s 为 %s", (path, expected) => {
  const icon = iconType(path);
  expect(icon?.getAttribute("data-file-icon")).toBe(expected);
  expect(icon?.getAttribute("aria-hidden")).toBe("true");
  expect(icon?.className).toContain("size-4");
  expect(icon?.className).toContain("shrink-0");
 });

 it("文件名规则优先于扩展名，且只检查 basename", () => {
  expect(iconType("containers/Dockerfile.dev")?.getAttribute("data-file-icon")).toBe("docker");
  expect(iconType("modules/GO.WORK")?.getAttribute("data-file-icon")).toBe("go");
  expect(iconType("Dockerfile/assets/readme")?.getAttribute("data-file-icon")).toBe("file");
 });

 it("无扩展名或未知扩展名使用通用文件图标", () => {
  expect(iconType("LICENSE")?.getAttribute("data-file-icon")).toBe("file");
  expect(iconType("documents/report.unknown")?.getAttribute("data-file-icon")).toBe("file");
 });
});
