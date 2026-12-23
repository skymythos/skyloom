import { describe, expect, it } from "vitest";
import { previewFilePath, validatedPortPreviewURL } from "./project-preview-url";

const context = { workspaceId: "work space", conversationId: "conversation/1" };
const prefix = "/__fusion_preview/workspaces/work%20space/conversations/conversation%2F1";

describe("project preview URLs", () => {
  it("文件地址按目录段编码，并拒绝越界路径", () => {
    expect(previewFilePath(context, "project", "site/main page.html")).toBe(`${prefix}/files/project/site/main%20page.html`);
    expect(previewFilePath(context, "project", "site/100%.html")).toBe(`${prefix}/files/project/site/100%25.html`);
    for (const path of ["", "/etc/passwd", "C:/site/index.html", "../index.html", "site/../index.html", "site/%2e%2e/index.html", "site/%252e%252e/index.html", "site//index.html", "site/./index.html", "C:\\site\\index.html", "site/\0.html"]) {
      expect(previewFilePath(context, "project", path)).toBeUndefined();
    }
  });

  it("仅接受当前会话、端口和同源的根地址", () => {
    const origin = "https://console.example";
    const url = `${origin}${prefix}/ports/5173/`;
    const preview = { id: "p", port: 5173, url, expiresAt: "2030-01-01T00:00:00Z" };
    expect(validatedPortPreviewURL(preview, context, origin)).toBe(url);
    for (const invalid of [url.replace("console.example", "evil.example"), url.replace("conversation%2F1", "other"), `${url}?token=1`, `${url}#fragment`, `${origin}/app/`]) {
      expect(validatedPortPreviewURL({ ...preview, url: invalid }, context, origin)).toBeUndefined();
    }
  });
});
