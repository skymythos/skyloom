import { parseDocument, stringify } from "yaml";
import { EmployeeCreationFlow } from "../pages/agent-create-page";
import { emptyFusionManagedRole, readFusionManagedRole } from "../pages/fusion-managed-role-schema";
import type { PlatformResourceFormProps } from "../lib/platform-resource-draft";
import { Textarea } from "./ui/textarea";
import { useI18n } from "./use-i18n";

export function PlatformResourceEmployee(props: PlatformResourceFormProps) {
  const { t } = useI18n();
  let role;
  try {
    const document = parseDocument(props.source);
    if (!document.errors.length) {
      const value = document.toJS({ maxAliasCount: 0 });
      if (value && typeof value === "object") role = readFusionManagedRole({ ...emptyFusionManagedRole(), ...value });
    }
  } catch { /* 原文留给用户修复 */ }
  if (!role) return <label className="grid gap-2 text-xs">{t("marketCreate.fixSource")}<Textarea value={props.source} disabled={props.disabled} onChange={event => props.onChange(event.target.value)} /></label>;
  return <EmployeeCreationFlow workspaceId={props.workspaceId} assetName={props.draftId} initialRole={role} controlledRevision={props.revision} embedded disabled={props.disabled} onCancel={props.onCancel} onBusyChange={props.onBusyChange} onDraftChange={patch => props.onChange(stringify({ ...role, ...patch }))} onEmployeeCreated={employee => props.onCreated({ resourceKind: "employee", resourceId: employee.id, receipt: { workspaceId: props.workspaceId, revision: employee.revision } })} />;
}
