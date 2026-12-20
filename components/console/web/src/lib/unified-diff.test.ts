import { describe, expect, it } from "vitest";
import { parseUnifiedDiff } from "./unified-diff";

describe("Git unified diff", () => {
  it("分别计算旧新行号、多个 hunk 和数量，保留类似文件头的正文", () => {
    const [file] = parseUnifiedDiff("diff --git a/app.ts b/app.ts\nindex abc..def 100644\n--- a/app.ts\n+++ b/app.ts\n@@ -39,3 +39,4 @@ method\n unchanged\n--- old heading\n+++ new heading\n+增加\n tail\n@@ -80 +81 @@\n-old\n+new\n\\ No newline at end of file\n");
    expect(file).toMatchObject({ path: "app.ts", status: "modified", additions: 3, deletions: 2, binary: false });
    expect(file.hunks[0].lines).toEqual([
      { kind: "context", text: "unchanged", oldLine: 39, newLine: 39 },
      { kind: "deletion", text: "-- old heading", oldLine: 40, newLine: undefined },
      { kind: "addition", text: "++ new heading", oldLine: undefined, newLine: 40 },
      { kind: "addition", text: "增加", oldLine: undefined, newLine: 41 },
      { kind: "context", text: "tail", oldLine: 41, newLine: 42 },
    ]);
    expect(file.hunks[1].lines).toEqual([
      { kind: "deletion", text: "old", oldLine: 80, newLine: undefined },
      { kind: "addition", text: "new", oldLine: undefined, newLine: 81 },
      { kind: "note", text: "\\ No newline at end of file", oldLine: undefined, newLine: undefined },
    ]);
  });

  it("将新增、删除、重命名、二进制与仅权限变更分组", () => {
    const files = parseUnifiedDiff([
      "diff --git a/new.md b/new.md", "new file mode 100644", "--- /dev/null", "+++ b/new.md", "@@ -0,0 +1 @@", "+new",
      "diff --git a/old.md b/old.md", "deleted file mode 100644", "--- a/old.md", "+++ /dev/null", "@@ -1 +0,0 @@", "-old",
      "diff --git a/old name.md b/new name.md", "similarity index 100%", "rename from old name.md", "rename to new name.md",
      "diff --git a/image.png b/image.png", "Binary files a/image.png and b/image.png differ",
      "diff --git a/run.sh b/run.sh", "old mode 100644", "new mode 100755",
      "diff --git a/payload b/payload", "GIT binary patch", "literal 3", "abc", "",
    ].join("\n"));
    expect(files.map((file) => [file.path, file.status, file.additions, file.deletions, file.binary])).toEqual([
      ["new.md", "added", 1, 0, false], ["old.md", "deleted", 0, 1, false],
      ["new name.md", "renamed", 0, 0, false], ["image.png", "modified", 0, 0, true],
      ["run.sh", "modified", 0, 0, false], ["payload", "modified", 0, 0, true],
    ]);
    expect(files[2].oldPath).toBe("old name.md");
    expect(files[4].metadata).toEqual(["old mode 100644", "new mode 100755"]);
  });

  it("解码 Git 中文路径、引号、反斜杠与控制字符，不破坏空格", () => {
    const [file] = parseUnifiedDiff('diff --git "a/\\344\\270\\255 name\\t\\"\\\\.md" "b/\\344\\270\\255 name\\t\\"\\\\.md"\n');
    expect(file.path).toBe('中 name\t"\\.md');
    const [renamed] = parseUnifiedDiff('diff --git a/a b/b\nrename from "old\\n\\r\\b\\f\\v.txt"\nrename to "new\\q.txt"\n');
    expect(renamed.oldPath).toBe("old\n\r\b\f\v.txt");
    expect(renamed.path).toBe("newq.txt");
  });

  it("空补丁不产生文件，无法识别的元数据保持可读", () => {
    expect(parseUnifiedDiff("not a patch")).toEqual([]);
    const [file] = parseUnifiedDiff("diff --git unusual\n@@ invalid\nunsupported metadata\n");
    expect(file.path).toBe("unusual");
    expect(file.metadata).toEqual(["@@ invalid", "unsupported metadata"]);
  });
});
