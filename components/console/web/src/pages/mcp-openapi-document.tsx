import { useEffect, useRef, useState } from "react";
import { useI18n } from "../components/use-i18n";
import { FileUpload } from "../components/ui/file-upload";
import { LocalizedError } from "../lib/i18n-errors";
import { openAPIDocumentIssue } from "./mcp-source-validation";

/** 文件与粘贴共用一个受控文档；读取失败保留原文，旧读取不能覆盖后续编辑。 */
export function MCPOpenAPIDocument({ value, disabled, onChange, onPendingChange }: { value: string; disabled?: boolean; onChange: (value: string) => void; onPendingChange?: (pending: boolean) => void }) {
  const { t, formatError } = useI18n();
  const [reading, setReading] = useState(false);
  const [fileName, setFileName] = useState("");
  const [error, setError] = useState<unknown>("");
  const revision = useRef(0);
  const alive = useRef(true);
  const change = useRef(onChange);
  change.current = onChange;
  const pending = useRef(onPendingChange); pending.current = onPendingChange;
  useEffect(() => { alive.current = true; return () => { alive.current = false; revision.current++; pending.current?.(false); }; }, []);
  useEffect(() => { if (!value) setFileName(""); }, [value]);
  const upload = async (file: File | undefined) => {
    if (!file) return;
    const expected = ++revision.current;
    setError("");
    if (file.size > (2 << 20)) { setError(new LocalizedError("mcp.gateway.fileTooLarge")); return; }
    setReading(true);
    onPendingChange?.(true);
    try {
      const document = await readDocumentFile(file);
      if (!alive.current || expected !== revision.current) return;
      const issue = openAPIDocumentIssue(document);
      if (issue) { setError(issue); return; }
      setFileName(file.name);
      change.current(document);
    } catch (cause) {
      if (alive.current && expected === revision.current) setError(cause);
    } finally {
      if (alive.current && expected === revision.current) { setReading(false); onPendingChange?.(false); }
    }
  };
  return <div className="grid min-w-0 gap-4">
    <FileUpload
      ariaLabel={t("mcp.gateway.uploadDocument")}
      title={t("mcp.gateway.uploadDocument")}
      description={t("mcp.gateway.uploadHelp")}
      accept=".json,.yaml,.yml,application/json,application/yaml,text/yaml"
      disabled={disabled || reading}
      onFiles={files => void upload(files?.[0])}
    />
    {value && fileName && <p className="truncate font-mono text-xs text-muted-foreground">{fileName}</p>}
    {value && <pre aria-label={t("mcp.onboarding.uploadedDocument")} className="max-h-56 overflow-auto rounded-md bg-muted p-3 font-mono text-xs leading-5 whitespace-pre-wrap break-words">{value}</pre>}
    {reading && <p role="status" className="text-xs text-muted-foreground">{t("mcp.gateway.readingFile")}</p>}
    {Boolean(error) && <p role="alert" className="text-xs text-destructive">{formatError(error, "mcp.gateway.fileReadFailed")}</p>}
  </div>;
}
function readDocumentFile(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => typeof reader.result === "string" ? resolve(reader.result) : reject(new LocalizedError("mcp.gateway.fileReadFailed"));
    reader.onerror = () => reject(new LocalizedError("mcp.gateway.fileReadFailed"));
    reader.readAsText(file);
  });
}
