import { useMemo } from "react";
import { ChevronRight, FileCode2, Folder, Trash2 } from "lucide-react";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";

export type FileEntry = { path: string; content?: string; kind?: string; size?: number; text?: boolean };
type TreeNode = { name: string; path: string; file?: FileEntry; children: TreeNode[]; fileCount: number };

function compareNodes(left: TreeNode, right: TreeNode, isRoot: boolean): number {
  if (isRoot) {
    if (left.path === "SKILL.md" && right.path !== "SKILL.md") return -1;
    if (right.path === "SKILL.md" && left.path !== "SKILL.md") return 1;
  }
  const folderOrder = Number(Boolean(left.file)) - Number(Boolean(right.file));
  return folderOrder !== 0 ? folderOrder : left.name.localeCompare(right.name);
}

function finalizeNode(node: TreeNode, isRoot: boolean): number {
  node.children.sort((a, b) => compareNodes(a, b, isRoot));
  if (node.file && node.children.length === 0) {
    node.fileCount = 1;
    return 1;
  }
  let total = node.file ? 1 : 0;
  for (const child of node.children) total += finalizeNode(child, false);
  node.fileCount = total;
  return total;
}

function treeOf(files: FileEntry[]): TreeNode[] {
  const root: TreeNode = { name: "", path: "", children: [], fileCount: 0 };
  for (const file of files) {
    const isDirectory = file.kind === "directory" || file.path.endsWith("/");
    const cleanPath = isDirectory ? file.path.replace(/\/+$/, "") : file.path;
    if (!cleanPath) continue;
    const segments = cleanPath.split("/");
    let parent = root;
    segments.forEach((name, index) => {
      const path = segments.slice(0, index + 1).join("/");
      let node = parent.children.find((child) => child.name === name);
      if (!node) {
        node = { name, path, children: [], fileCount: 0 };
        parent.children.push(node);
      }
      if (index === segments.length - 1 && !isDirectory) node.file = file;
      parent = node;
    });
  }
  finalizeNode(root, true);
  return root.children;
}

function FileRow({
  node,
  selected,
  onSelect,
  onDelete,
}: {
  node: TreeNode;
  selected?: string;
  onSelect: (path: string) => void;
  onDelete?: (path: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="flex min-w-0 items-center">
      <Button
        variant="ghost"
        size="sm"
        className={`h-8 min-w-0 flex-1 justify-start rounded-sm px-2 text-xs ${selected === node.path ? "bg-muted font-medium text-foreground" : "text-muted-foreground"}`}
        aria-current={selected === node.path ? "true" : undefined}
        title={node.path}
        onClick={() => onSelect(node.path)}
      >
        <FileCode2 size={13} className="shrink-0" />
        <span className="truncate">{node.name}</span>
      </Button>
      {onDelete && node.path !== "SKILL.md" && (
        <Button
          variant="ghost"
          size="icon"
          className="size-7 shrink-0"
          aria-label={t("skill.skillFileBrowser.delete", { value0: node.path })}
          onClick={() => onDelete(node.path)}
        >
          <Trash2 size={12} />
        </Button>
      )}
    </div>
  );
}

/** 分级目录树：SKILL.md 置顶，目录右侧显示文件计数并支持关键词过滤。 */
export function SkillFileTree({
  files,
  selected,
  onSelect,
  onDelete,
  ariaLabel,
  filterQuery = "",
}: {
  files: FileEntry[];
  selected?: string;
  onSelect: (path: string) => void;
  onDelete?: (path: string) => void;
  ariaLabel?: string;
  filterQuery?: string;
}) {
  const { t } = useI18n();
  const needle = filterQuery.trim().toLowerCase();
  const visibleFiles = useMemo(
    () => (needle ? files.filter((file) => file.path.toLowerCase().includes(needle)) : files),
    [files, needle],
  );
  const nodes = useMemo(() => treeOf(visibleFiles), [visibleFiles]);

  const renderNodes = (values: TreeNode[]) =>
    values.map((node) =>
      node.file ? (
        <FileRow key={node.path} node={node} selected={selected} onSelect={onSelect} onDelete={onDelete} />
      ) : (
        <DisclosureRoot defaultOpen key={needle ? `f:${node.path}` : node.path} className="min-w-0">
          <div className="flex min-w-0 items-center">
            <DisclosureTrigger asChild>
              <Button variant="ghost" size="sm" className="group h-8 min-w-0 flex-1 justify-start rounded-sm px-1 text-xs text-muted-foreground">
                <ChevronRight size={12} className="shrink-0 group-data-[state=open]:rotate-90" />
                <Folder size={13} className="shrink-0" />
                <span className="truncate">{node.name}</span>
                <span aria-hidden="true" className="ml-auto font-mono text-3xs text-muted-foreground">{node.fileCount}</span>
              </Button>
            </DisclosureTrigger>
            {onDelete && (
              <Button
                variant="ghost"
                size="icon"
                className="size-7 shrink-0"
                aria-label={t("skill.skillFileBrowser.delete", { value0: `${node.path}/` })}
                onClick={() => onDelete(`${node.path}/`)}
              >
                <Trash2 size={12} />
              </Button>
            )}
          </div>
          <DisclosureContent className="ml-3 flex flex-col gap-0.5 border-l border-border pl-2">
            {renderNodes(node.children)}
          </DisclosureContent>
        </DisclosureRoot>
      ),
    );

  return (
    <nav aria-label={ariaLabel ?? t("skill.skillFileBrowser.skillFileTree")} className="flex min-w-0 flex-col gap-0.5 p-2">
      {nodes.length > 0 ? renderNodes(nodes) : <p className="px-2 py-3 text-xs text-muted-foreground">{t("skill.skillFileBrowser.noMatchingFiles")}</p>}
    </nav>
  );
}
