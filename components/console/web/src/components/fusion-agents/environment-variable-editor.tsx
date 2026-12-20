import { useState } from "react";
import { Eye, EyeOff, Plus, Trash2 } from "lucide-react";
import { activeEdition } from "../../edition";
import type { EnvironmentVariableBinding, EnvironmentVariableDraft } from "../../lib/environment-config-api";
import { newEnvironmentVariable, resolveVariableDraft } from "../../lib/environment-variable-draft";
import { SavedValue } from "./environment-values-editor";
import { PageFormField, PageSection } from "../product/page";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Input } from "../ui/input";
import { useI18n } from "../use-i18n";

/** 编辑草稿只驻留表单；保存由环境的唯一提交动作完成。 */
export function EnvironmentVariableEditor({
  variables,
  onChange,
  suggested = [],
}: {
  variables: EnvironmentVariableDraft[];
  onChange: (variables: EnvironmentVariableDraft[]) => void;
  suggested?: string[];
}) {
  const { t } = useI18n();
  const [maskEpoch, setMaskEpoch] = useState(0);
  return (
    <PageSection
      title={t("agents.term.variables")}
      actions={
        <Button size="sm" variant="outline" onClick={() => onChange([...variables, newEnvironmentVariable()])}>
          <Plus className="size-3.5" />
          {t("agents.environments.values.add")}
        </Button>
      }
    >
      {!variables.length && <p className="py-3 text-xs text-muted-foreground">{t("agents.environments.values.empty")}</p>}
      <div className="grid gap-5">
        {variables.map((variable) => (
          <VariableRow
            key={variable.rowId}
            variable={variable}
            variables={variables}
            maskEpoch={maskEpoch}
            onChange={(next) => onChange(variables.map((item) => (item.rowId === variable.rowId ? next : item)))}
            onRemove={() => {
              setMaskEpoch((epoch) => epoch + 1);
              onChange(variables.filter((item) => item.rowId !== variable.rowId));
            }}
          />
        ))}
      </div>
      <div className="mt-3 flex flex-wrap gap-2">
        {[...new Set(suggested)]
          .filter((key) => !variables.some((variable) => variable.key === key))
          .map((key) => (
            <Button key={key} size="sm" variant="ghost" onClick={() => onChange([...variables, newEnvironmentVariable(key)])}>
              <Plus className="size-3.5" />
              {t("environment.bindings.addMissing", { key })}
            </Button>
          ))}
      </div>
    </PageSection>
  );
}
function VariableRow({
  maskEpoch,
  variable,
  variables,
  onChange,
  onRemove,
}: {
  variable: EnvironmentVariableDraft;
  variables: EnvironmentVariableDraft[];
  onChange: (variable: EnvironmentVariableDraft) => void;
  onRemove: () => void;
  maskEpoch: number;
}) {
  const { t } = useI18n();
  const resolution = resolveVariableDraft(variable.key, variables);
  const binding = variable.binding;
  const secret = variable.secret || (binding.kind === "envRef" && resolution.secret);
  // 存量引用只提供实际值替换入口，未输入时不回写或改动原绑定。
  const literal = binding.kind === "literal" ? binding : { kind: "literal" as const };
  return (
    <div className="grid gap-3 border-b border-border pb-5 last:border-0 last:pb-0">
      <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] items-end gap-3">
        <PageFormField label={t("agents.environments.values.keyLabel")}>
          <Input
            aria-label={t("agents.environments.values.keyLabel")}
            placeholder={t("agents.environments.values.keyLabel")}
            data-1p-ignore
            data-lpignore="true"
            autoCapitalize="off"
            autoCorrect="off"
            spellCheck={false}
            readOnly={variable.revision > 0}
            value={variable.key}
            autoComplete="off"
            onChange={(event) => onChange({ ...variable, key: event.target.value.toUpperCase() })}
          />
        </PageFormField>
        <LiteralValue
          key={maskEpoch}
          variable={{ ...variable, secret }}
          binding={literal}
          onChange={(next) => onChange({ ...variable, binding: next, secret })}
        />
        <Button variant="ghost" size="icon" aria-label={t("agents.environments.values.delete", { key: variable.key })} onClick={onRemove}>
          <Trash2 className="size-3.5" />
        </Button>
      </div>
      <label className="flex items-center gap-2 text-xs">
        <Checkbox
          disabled={binding.kind === "envRef"}
          checked={secret}
          onCheckedChange={(checked) => onChange({ ...variable, secret: !!checked, ...(checked ? {} : { allowedHostsText: "" }) })}
        />
        {t("environment.bindings.secret")}
      </label>
      {activeEdition().capabilities.zeroPlaintextGateway && secret && binding.kind === "literal" && (
        <PageFormField label={t("environment.bindings.allowedHosts")}>
          <Input
            aria-label={t("environment.bindings.allowedHostsLabel", { key: variable.key || t("agents.environments.values.newKey") })}
            type="text"
            autoComplete="off"
            data-1p-ignore
            data-lpignore="true"
            autoCapitalize="off"
            autoCorrect="off"
            spellCheck={false}
            placeholder={t("environment.bindings.allowedHostsPlaceholder")}
            value={variable.allowedHostsText ?? ""}
            onChange={(event) => onChange({ ...variable, allowedHostsText: event.target.value })}
          />
        </PageFormField>
      )}
      {(resolution.missing.length > 0 || resolution.cycle) && (
        <p className="text-xs text-muted-foreground">
          {resolution.cycle
            ? t("environment.bindings.cycle", { keys: resolution.cycle.join(" → ") })
            : t("environment.bindings.missing", { keys: resolution.missing.join("、") })}
        </p>
      )}
    </div>
  );
}
function LiteralValue({
  variable,
  binding,
  onChange,
}: {
  variable: EnvironmentVariableDraft;
  binding: Extract<EnvironmentVariableBinding, { kind: "literal" }>;
  onChange: (binding: Extract<EnvironmentVariableBinding, { kind: "literal" }>) => void;
}) {
  const { t } = useI18n();
  const [visible, setVisible] = useState(false);
  const [replacing, setReplacing] = useState(false);
  const secret = variable.secret || !!binding.secret;
  const retained = variable.revision > 0 && binding.value === undefined && variable.savedValueAvailable !== false;
  return (
    <PageFormField label={t("agents.environments.values.value")}>
      {retained && !replacing ? (
        <SavedValue at={variable.updatedAt} onReplace={() => setReplacing(true)} />
      ) : (
        <div className="flex gap-2">
          <Input
            aria-label={t("agents.environments.values.valueLabel", { key: variable.key || t("agents.environments.values.newKey") })}
            type="text"
            className={secret && !visible ? "[-webkit-text-security:disc]" : ""}
            autoCapitalize="off"
            autoCorrect="off"
            spellCheck={false}
            value={binding.value ?? ""}
            autoComplete="off"
            data-1p-ignore
            data-lpignore="true"
            placeholder={t(retained ? "environment.bindings.retained" : "agents.environments.values.value")}
            onChange={(event) => onChange({ ...binding, value: event.target.value })}
          />
          {secret && (
            <Button
              size="icon"
              variant="outline"
              aria-label={t(visible ? "agents.environments.values.hide" : "agents.environments.values.show", { key: variable.key })}
              aria-pressed={visible}
              onMouseDown={(event) => event.preventDefault()}
              onClick={() => setVisible(!visible)}
            >
              {visible ? <EyeOff className="size-3.5" /> : <Eye className="size-3.5" />}
            </Button>
          )}
        </div>
      )}
    </PageFormField>
  );
}
