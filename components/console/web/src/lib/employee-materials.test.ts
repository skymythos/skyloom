import { describe, expect, it } from "vitest";
import { employeeLarkMaterials, employeeMarkdownMaterial, employeeMaterialKey, mergeEmployeeMaterials, type EmployeeMaterial } from "./employee-materials";
import { LocalizedError } from "./i18n-errors";
import { cultivationReason } from "./employee-cultivation";
import { translate } from "./i18n";

const markdown = (id: string, content: string): EmployeeMaterial => ({ id, kind: "markdown", name: `${id}.md`, content });

describe("员工培养资料边界", () => {
  it("读取实际Markdown正文；类型、单份容量、空文件和读取失败都有明确错误", async () => {
    const file = new File(["# 来源\n核对出处。"], "source.MD");
    expect(await employeeMarkdownMaterial(file)).toMatchObject({ kind: "markdown", name: "source.MD", content: "# 来源\n核对出处。" });
    await expect(employeeMarkdownMaterial(new File(["binary"], "source.pdf"))).rejects.toThrow("employee.cultivation.fileType");
    await expect(employeeMarkdownMaterial(new File(["x".repeat(1024 * 1024 + 1)], "large.md"))).rejects.toThrow("employee.cultivation.fileSize");
    await expect(employeeMarkdownMaterial(new File(["  \n"], "empty.txt"))).rejects.toThrow("employee.cultivation.fileEmpty");
    const unreadable = new File(["content"], "unreadable.md");
    Object.defineProperty(unreadable, "text", { value: () => Promise.reject(new Error("unreadable")) });
    await expect(employeeMarkdownMaterial(unreadable)).rejects.toThrow("employee.cultivation.fileRead");
  });
  it("检查原因按当前语言显示，未知代码使用可操作提示", () => {
    const zh = translate.bind(null, "zh-CN");
    expect(cultivationReason("markdown_fence_unclosed", zh, "employee.cultivation.checkFailed")).toBe("Markdown 代码块未闭合");
    expect(cultivationReason("knowledge_forbidden", zh, "employee.cultivation.materialUnavailable")).toBe("无权读取此文档");
    expect(cultivationReason("knowledge_forbidden", translate.bind(null, "en"), "employee.cultivation.materialUnavailable")).toBe("No access to this document");
    expect(cultivationReason("skill_dependency_unavailable", zh, "employee.cultivation.checkFailed")).toBe("Skill 依赖读取服务暂不可用");
    expect(cultivationReason("constructor", zh, "employee.cultivation.checkFailed")).toBe("检查未通过，请核对建议内容");
    expect(cultivationReason(undefined, zh, "employee.cultivation.checkFailed")).toBe("检查未通过，请核对建议内容");
  });

  it("Lark多链接归一化、整批去重，拒绝非文档及携带凭据的地址", () => {
    const materials = employeeLarkMaterials("https://team.feishu.cn/docx/guide/?from=x#title\nhttps://team.feishu.cn/docx/guide\nhttps://team.larksuite.com/wiki/reference");
    expect(materials.map(item => item.url)).toEqual(["https://team.feishu.cn/docx/guide", "https://team.larksuite.com/wiki/reference"]);
    expect(materials.every(item => item.content === undefined)).toBe(true);
    for (const input of ["http://team.feishu.cn/docx/guide", "https://team.feishu.cn.evil.test/docx/guide", "https://user:password@team.feishu.cn/docx/guide", "https://team.feishu.cn:8443/docx/guide", "https://team.feishu.cn/drive/guide", ""]) expect(() => employeeLarkMaterials(input)).toThrow(LocalizedError);
  });

  it("按来源键去重，保留既有id和快照，混合引用不合并不同文档", () => {
    const first = markdown("first", "正文");
    const knowledge: EmployeeMaterial = { id: "knowledge", kind: "knowledge", name: "同名资料", knowledgeBaseId: "base", documentId: "doc" };
    const duplicate = { ...first, id: "new-id" };
    const result = mergeEmployeeMaterials([first, knowledge], [duplicate, { ...knowledge, id: "other", documentId: "other" }]);
    expect(result).toEqual([first, knowledge, { ...knowledge, id: "other", documentId: "other" }]);
    expect(employeeMaterialKey(knowledge)).toBe("knowledge:base:doc");
  });

  it("按UTF-8字节检查单份及总量，不留下部分资料", () => {
    const existing = [markdown("existing", "保留")];
    expect(() => mergeEmployeeMaterials(existing, [markdown("large", "中".repeat(350000))])).toThrow("employee.cultivation.fileSize");
    expect(existing).toHaveLength(1);
    const full = "a".repeat(1024 * 1024);
    expect(() => mergeEmployeeMaterials([], [markdown("one", full), markdown("two", full), markdown("three", "a")])).toThrow("employee.cultivation.materialLimit");
    expect(() => mergeEmployeeMaterials([], Array.from({ length: 41 }, (_, index) => markdown(String(index), "x")))).toThrow("employee.cultivation.materialLimit");
  });
});
