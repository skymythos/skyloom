import { ArrowRight, Search } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ComponentType } from "react";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { useI18n } from "./use-i18n";

export type CommandPaletteEntry = {
  id: string;
  group: "module" | "action";
  label: string;
  keywords?: string;
  shortcut?: string;
  icon: ComponentType<{ size?: number; className?: string }>;
  onSelect: () => void;
};

/** 全局快速跳转面板（⌘K），支持功能模块跳转与常用工作台快捷操作。 */
export function ShellCommandPalette({
  open,
  onOpenChange,
  entries,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  entries: CommandPaletteEntry[];
}) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [selectedIndex, setSelectedIndex] = useState(0);
  const composingRef = useRef(false);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);

  useEffect(() => {
    if (!open) return;
    setQuery("");
    setSelectedIndex(0);
  }, [open]);

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) return entries;
    return entries.filter((entry) =>
      `${entry.label} ${entry.keywords ?? ""}`.toLowerCase().includes(needle),
    );
  }, [entries, query]);

  const ordered = useMemo(() => {
    const modules = filtered.filter((entry) => entry.group === "module");
    const actions = filtered.filter((entry) => entry.group === "action");
    return [...modules, ...actions];
  }, [filtered]);

  useEffect(() => {
    setSelectedIndex((current) => (ordered.length === 0 ? 0 : Math.min(current, ordered.length - 1)));
  }, [ordered.length]);

  useEffect(() => {
    const target = itemRefs.current[selectedIndex];
    if (target && typeof target.scrollIntoView === "function") {
      target.scrollIntoView({ block: "nearest" });
    }
  }, [selectedIndex]);

  const execute = (entry: CommandPaletteEntry | undefined) => {
    if (!entry) return;
    onOpenChange(false);
    entry.onSelect();
  };

  const modules = ordered.filter((entry) => entry.group === "module");
  const actions = ordered.filter((entry) => entry.group === "action");

  const renderGroup = (heading: string, list: CommandPaletteEntry[], startOffset: number) => {
    if (list.length === 0) return null;
    return (
      <section className="py-1" aria-label={heading}>
        <p className="px-2.5 pb-1 pt-1.5 text-2xs font-medium text-muted-foreground">{heading}</p>
        <div className="grid gap-0.5">
          {list.map((entry, idx) => {
            const flatIndex = startOffset + idx;
            const active = flatIndex === selectedIndex;
            const Icon = entry.icon;
            return (
              <Button
                key={entry.id}
                ref={(node) => { itemRefs.current[flatIndex] = node; }}
                type="button"
                variant="ghost"
                aria-current={active ? "true" : undefined}
                data-active={active || undefined}
                className={cn(
                  "h-9 w-full justify-start gap-2.5 rounded-md px-2.5 text-sm font-normal motion-reduce:transition-none",
                  active ? "bg-surface-selected text-console-action font-medium" : "text-foreground hover:bg-surface-hover",
                )}
                onMouseEnter={() => setSelectedIndex(flatIndex)}
                onClick={() => execute(entry)}
              >
                <Icon size={16} className="shrink-0" aria-hidden="true" />
                <span className="min-w-0 flex-1 truncate text-left">{entry.label}</span>
                {entry.shortcut ? (
                  <kbd className="ml-auto shrink-0 rounded border border-border bg-surface-subtle px-1.5 py-0.5 font-mono text-3xs font-medium text-muted-foreground">
                    {entry.shortcut}
                  </kbd>
                ) : (
                  <ArrowRight size={14} className={cn("ml-auto shrink-0 text-muted-foreground transition-opacity", active ? "opacity-100" : "opacity-0")} aria-hidden="true" />
                )}
              </Button>
            );
          })}
        </div>
      </section>
    );
  };

  return (
    <Dialog
      open={open}
      title={t("shell.command.title")}
      onClose={() => onOpenChange(false)}
      bodyClassName="px-4 pt-3 pb-3"
      footer={
        <div className="flex w-full items-center justify-between gap-4 text-2xs text-muted-foreground">
          <div className="flex items-center gap-3">
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded border border-border bg-surface-subtle px-1 py-0.5 font-mono text-3xs">↑↓</kbd>
              {t("shell.command.hintNavigate")}
            </span>
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded border border-border bg-surface-subtle px-1 py-0.5 font-mono text-3xs">↵</kbd>
              {t("shell.command.hintExecute")}
            </span>
          </div>
          <span className="inline-flex items-center gap-1">
            <kbd className="rounded border border-border bg-surface-subtle px-1 py-0.5 font-mono text-3xs">{t("shell.shortcut.escape")}</kbd>
            {t("shell.command.hintClose")}
          </span>
        </div>
      }
      footerClassName="border-t border-border-soft bg-surface-subtle/60 px-4 py-2.5"
    >
      <div className="flex items-center gap-2 rounded-lg border border-border bg-surface-input px-3">
        <Search size={15} className="shrink-0 text-muted-foreground" aria-hidden="true" />
        <Input
          aria-label={t("shell.command.title")}
          placeholder={t("shell.command.placeholder")}
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            setSelectedIndex(0);
          }}
          onCompositionStart={() => { composingRef.current = true; }}
          onCompositionEnd={() => { composingRef.current = false; }}
          onKeyDown={(event) => {
            if (composingRef.current || event.nativeEvent.isComposing) return;
            if (event.key === "ArrowDown") {
              event.preventDefault();
              if (ordered.length > 0) setSelectedIndex((current) => (current + 1) % ordered.length);
            } else if (event.key === "ArrowUp") {
              event.preventDefault();
              if (ordered.length > 0) setSelectedIndex((current) => (current - 1 + ordered.length) % ordered.length);
            } else if (event.key === "Enter") {
              event.preventDefault();
              execute(ordered[selectedIndex]);
            }
          }}
          className="h-9 border-0 bg-transparent px-0 shadow-none focus-visible:ring-0"
        />
      </div>
      <div className="shell-slim-scroll mt-2 max-h-80 min-h-40 overflow-y-auto overscroll-contain">
        {ordered.length === 0 ? (
          <p role="status" className="py-10 text-center text-sm text-muted-foreground">
            {t("shell.command.noResults")}
          </p>
        ) : (
          <>
            {renderGroup(t("shell.command.groupModules"), modules, 0)}
            {renderGroup(t("shell.command.groupActions"), actions, modules.length)}
          </>
        )}
      </div>
    </Dialog>
  );
}
