import { useRef } from "react";
import { useI18n } from "../components/use-i18n";
import { PageFormField } from "../components/product/page";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { mcpVariableKey, mcpVariablePrefix, mcpVariableSuffix } from "../lib/mcp-value-bindings";
import type { MCPKeyValueRow } from "./mcp-create-definition";

export function MCPValueField({ row, sourceName, label, index, disabled, onChange }: { row: MCPKeyValueRow; sourceName: string; label: string; index: number; disabled?: boolean; onChange: (patch: Partial<MCPKeyValueRow>) => void }) {
  const { t } = useI18n();
  const source = row.binding?.kind ?? "legacy";
  const drafts = useRef({ literal: row.binding?.kind === "literal" ? row.binding.value : "", suffix: row.binding?.kind === "envRef" ? mcpVariableSuffix(sourceName, row.binding.key) : "" });
  const secret = row.binding?.secret === undefined ? {} : { secret: row.binding.secret };
  const prefixLabel = "env." + (sourceName ? mcpVariablePrefix(sourceName) : "MCP_");
  const changeType = (kind: string) => {
    if (row.binding?.kind === "literal") drafts.current.literal = row.binding.value;
    if (row.binding?.kind === "envRef") drafts.current.suffix = mcpVariableSuffix(sourceName, row.binding.key);
    if (kind === "literal") onChange({ value: "", binding: { kind: "literal", value: drafts.current.literal, ...secret } });
    if (kind === "envRef") onChange({ value: "", binding: { kind: "envRef", key: mcpVariableKey(sourceName, drafts.current.suffix), ...secret } });
  };
  return <>
    <PageFormField label={t("mcp.binding.source")} className="min-w-0"><SelectControl ariaLabel={t("mcp.binding.rowSource", { label, index })} placeholder={t("mcp.binding.source")} value={source} disabled={disabled} width="auto" triggerClassName="min-w-40" onChange={changeType} options={[...(source === "legacy" ? [{ value: "legacy", label: t("mcp.binding.legacy"), disabled: true }] : []), { value: "literal", label: t("mcp.binding.literal") }, { value: "envRef", label: t("mcp.binding.environment") }]} /></PageFormField>
    <PageFormField label={t(source === "envRef" ? "mcp.binding.suffix" : "mcp.onboarding.value")} className="min-w-0">
      {source === "envRef" ? <div className="flex min-w-0 items-center gap-1"><code className="max-w-40 shrink-0 break-all text-3xs text-muted-foreground">{prefixLabel}</code><Input aria-label={t("mcp.binding.rowSuffix", { label, index })} autoComplete="off" placeholder={t("mcp.binding.suffixPlaceholder")} value={row.binding?.kind === "envRef" ? mcpVariableSuffix(sourceName, row.binding.key) : ""} disabled={disabled} onChange={event => onChange({ binding: { kind: "envRef", key: mcpVariableKey(sourceName, event.target.value), ...secret } })} /></div>
        : <Input type="text" aria-label={t("mcp.onboarding.rowValue", { label, index })} autoComplete="off" placeholder={source === "literal" ? t("mcp.binding.literalPlaceholder") : undefined} value={row.binding?.kind === "literal" ? row.binding.value : row.value} disabled={disabled} onChange={event => onChange({ value: "", binding: { kind: "literal", value: event.target.value, ...secret } })} />}
    </PageFormField>
  </>;
}
