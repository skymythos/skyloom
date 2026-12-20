import { Upload } from "lucide-react";
import { useRef, useState, type RefObject, type ChangeEvent, type DragEvent } from "react";
import { Button } from "./button";
import { cn } from "../../lib/utils";
import { useI18n } from "../use-i18n";

function matchesAccept(file: File, accept?: string): boolean {
  if (!accept) return true;
  const tokens = accept.split(",").map(item => item.trim().toLowerCase()).filter(Boolean);
  if (!tokens.length) return true;
  const name = file.name.toLowerCase();
  const type = file.type.toLowerCase();
  return tokens.some(token => {
    if (token.startsWith(".")) return name.endsWith(token);
    if (token.endsWith("/*")) return type.startsWith(token.slice(0, -1));
    return type === token;
  });
}

function toFileList(files: File[]): FileList {
  if (typeof DataTransfer !== "undefined") {
    const transfer = new DataTransfer();
    for (const file of files) transfer.items.add(file);
    return transfer.files;
  }
  const list = {
    length: files.length,
    item: (index: number) => files[index] ?? null,
    [Symbol.iterator]: () => files[Symbol.iterator](),
  } as Record<string | number, unknown>;
  files.forEach((file, index) => { list[index] = file; });
  return list as unknown as FileList;
}

export function FileUpload({ ariaLabel, title, description, accept, multiple, disabled, className, onFiles, onRejected }: {
  ariaLabel: string;
  title: string;
  description?: string;
  accept?: string;
  multiple?: boolean;
  disabled?: boolean;
  className?: string;
  onFiles: (files: FileList | null) => void | Promise<void>;
  onRejected?: (rejectedFiles: File[]) => void;
}) {
  const [dragging, setDragging] = useState(false);
  const dragDepthRef = useRef(0);
  const handleChange = (event: ChangeEvent<HTMLInputElement>) => {
    void onFiles(event.currentTarget.files);
    event.currentTarget.value = "";
  };
  const handleDragEnter = (event: DragEvent<HTMLLabelElement>) => {
    event.preventDefault();
    event.stopPropagation();
    if (disabled) return;
    dragDepthRef.current += 1;
    setDragging(true);
  };
  const handleDragOver = (event: DragEvent<HTMLLabelElement>) => {
    event.preventDefault();
    event.stopPropagation();
    if (disabled) return;
    event.dataTransfer.dropEffect = "copy";
    if (!dragging) setDragging(true);
  };
  const handleDragLeave = (event: DragEvent<HTMLLabelElement>) => {
    event.preventDefault();
    event.stopPropagation();
    if (disabled) return;
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) setDragging(false);
  };
  const handleDrop = (event: DragEvent<HTMLLabelElement>) => {
    event.preventDefault();
    event.stopPropagation();
    dragDepthRef.current = 0;
    setDragging(false);
    if (disabled) return;
    const rawFiles = Array.from(event.dataTransfer?.files ?? []);
    const incoming = rawFiles.filter(file => matchesAccept(file, accept));
    if (!incoming.length) {
      if (rawFiles.length > 0 || (event.dataTransfer?.items?.length ?? 0) > 0) {
        onRejected?.(rawFiles);
      }
      return;
    }
    const selected = multiple === false ? incoming.slice(0, 1) : incoming;
    void onFiles(toFileList(selected));
  };

  return <label
    className={cn("flex min-h-32 cursor-pointer flex-col items-center justify-center rounded-xl border border-dashed border-border-strong bg-surface-subtle px-6 text-center text-foreground transition-[border-color,background-color,box-shadow] duration-150 hover:border-console-secondary hover:bg-surface-hover focus-within:border-ring focus-within:ring-3 focus-within:ring-focus-soft has-[:disabled]:cursor-not-allowed has-[:disabled]:opacity-50", dragging && !disabled && "border-ring bg-surface-hover ring-3 ring-focus-soft", className)}
    data-slot="file-upload"
    data-dragging={dragging && !disabled ? "true" : undefined}
    onDragEnter={handleDragEnter}
    onDragOver={handleDragOver}
    onDragLeave={handleDragLeave}
    onDrop={handleDrop}
  >
    <Upload className="text-muted-foreground" size={22} aria-hidden="true" />
    <strong className="mt-3 text-sm font-semibold">{title}</strong>
    {description && <small className="mt-1 text-xs leading-relaxed text-muted-foreground">{description}</small>}
    <input className="sr-only" aria-label={ariaLabel} type="file" accept={accept} multiple={multiple} disabled={disabled} onChange={handleChange} />
  </label>;
}

/** 文件系统选择统一入口；重置 input 以允许再次选择同一文件。 */
export function FilePicker({ directory = false, disabled, onFiles, inputRef, showTrigger = true, ariaLabel, accept, multiple = true }: { directory?: boolean; disabled?: boolean; onFiles: (files: File[]) => void; inputRef?: RefObject<HTMLInputElement | null>; showTrigger?: boolean; ariaLabel?: string; accept?: string; multiple?: boolean }) {
  const { t } = useI18n();
  const localRef = useRef<HTMLInputElement>(null);
  const ref = inputRef ?? localRef;
  return <>
    {showTrigger && <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => ref.current?.click()}>{t(directory ? "common.uploadFolder" : "common.uploadFiles")}</Button>}
    <input ref={ref} className="sr-only" tabIndex={-1} aria-label={ariaLabel ?? t(directory ? "common.selectFolder" : "common.selectFiles")} type="file" accept={accept} multiple={multiple} disabled={disabled} {...(directory ? { webkitdirectory: "" } : {})} onChange={(event) => { onFiles(Array.from(event.currentTarget.files ?? [])); event.currentTarget.value = ""; }} />
  </>;
}
