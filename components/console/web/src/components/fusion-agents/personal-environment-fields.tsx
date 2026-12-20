import { Badge } from "../ui/badge";
import { PageFormField } from "../product/page";
import { useI18n } from "../use-i18n";
import { PersonalEnvironmentValue, personalValueInputId } from "./personal-environment-value";
import type { EnvironmentVariable } from "../../lib/environment-config-api";
import type { PersonalMCPVariable } from "../../lib/personal-environment-requirements";
import type { PersonalEnvironmentEditor } from "../../lib/use-personal-environment-variables";

export function PersonalEnvironmentFields({ fields, variables, editor }: { fields: PersonalMCPVariable[]; variables: EnvironmentVariable[]; editor: PersonalEnvironmentEditor }) {
  const { t } = useI18n();
  return <div className="grid gap-5">{fields.map(field => {
    const saved = variables.find(variable => variable.key === field.key);
    const dirty = editor.dirtyKeys.includes(field.key);
    const ready = saved?.resolution.status === "resolved";
    return <PageFormField key={field.key} htmlFor={personalValueInputId(field.key)} label={<span className="flex min-w-0 flex-wrap items-center gap-2"><code className="break-all font-mono text-xs">{field.key}</code><Badge tone={dirty ? "info" : ready ? "muted" : "warning"}>{t(dirty ? "personalEnvironment.dirty" : ready ? "environment.bindings.ready" : "personalEnvironment.missing")}</Badge></span>} hint={field.locations.join(" · ")}>
      <PersonalEnvironmentValue draft={editor.get(field.key, field.secret)} saved={saved} editing={Boolean(editor.drafts[field.key])} pending={editor.pending} onChange={draft => editor.change(field.key, draft)} onCancel={() => editor.change(field.key)} />
      {saved?.resolution.status === "cycle" && <p className="text-xs text-destructive">{t("mcp.binding.variableCycle")}</p>}
    </PageFormField>;
  })}</div>;
}
