import { useId } from "react";
import { Button } from "../../../components/ui/button";
import { Checkbox } from "../../../components/ui/checkbox";
import { Disclosure } from "../../../components/ui/disclosure";
import { Input } from "../../../components/ui/input";
import { SelectControl } from "../../../components/ui/select";
import { useI18n } from "../../../components/use-i18n";
import type { FieldSpec, FlowDefinition, FlowStep } from "../../../lib/fusion-agents/contract";
import { isUpstream } from "../../../lib/fusion-agents/flow-rules";

const kinds: FieldSpec["type"][] = ["string", "string[]", "number", "boolean", "object", "file[]"];

function newField(fields: FieldSpec[], prefix: string) {
  let index = fields.length + 1;
  while (fields.some((field) => field.name === `${prefix}_${index}`)) index++;
  return { name: `${prefix}_${index}`, type: "string" as const, required: false };
}

export function ManagedStepIO({ flow, step, onChange }: {
  flow: FlowDefinition;
  step: FlowStep;
  onChange: (patch: Partial<FlowStep>) => void;
}) {
  const { t } = useI18n();
  const baseId = useId();
  const upstream = flow.steps.filter((source) => isUpstream(flow.steps, source.id, step.id));
  const values: { key: "declaredInputs" | "outputs"; title: string; fields: FieldSpec[]; id: string }[] = [
    { key: "declaredInputs", title: t("automation.managedAgent.inputs"), fields: step.declaredInputs ?? [], id: "input" },
    { key: "outputs", title: t("automation.managedAgent.output"), fields: step.outputs ?? [], id: "output" },
  ];
  const sourceOptions = upstream.flatMap((node) => (node.outputs?.length ? node.outputs : [
    { name: "result", type: "string" as const, required: true },
    { name: "files", type: "file[]" as const, required: false },
  ]).map((output) => ({ value: `worknode:${node.id}:${output.name}`, label: `${node.name} · ${output.name}`, output })));

  return (
    <Disclosure title={t("automation.managedAgent.dataFlow")} defaultOpen={Boolean(step.declaredInputs?.length || step.outputs?.length)}>
      <div className="grid gap-4">
        {values.map(({ key, title, fields, id }) => (
          <fieldset key={key} className="m-0 grid min-w-0 gap-2 border-0 p-0">
            <legend className="mb-2 text-sm font-medium">{title}</legend>
            {fields.map((field, index) => {
              const rowId = `${baseId}-${id}-${index}`;
              const patch = (next: Partial<FieldSpec>) => onChange({ [key]: fields.map((previous, offset) => offset === index ? { ...previous, ...next } : previous) });
              const taskSource = `task:${field.name}`;
              const source = field.source ?? taskSource;
              const isNodeSource = source.startsWith("worknode:");
              const options = [
                { value: taskSource, label: t("automation.managedAgent.taskInput") },
                ...sourceOptions,
                ...(!sourceOptions.some((item) => item.value === source) && source !== taskSource ? [{ value: source, label: source }] : []),
              ];

              return (
                <div key={rowId} className="grid gap-2 rounded-lg border border-border p-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <Input id={rowId} aria-label={t("automation.managedAgent.fieldName")} className="min-w-32 flex-1" value={field.name}
                      onChange={(event) => patch({ name: event.target.value, source: field.source === taskSource ? `task:${event.target.value}` : field.source })} />
                    <SelectControl ariaLabel={t("automation.managedAgent.fieldType")} placeholder={t("automation.managedAgent.fieldType")} value={field.type} options={kinds.map((type) => ({ value: type, label: type }))}
                      disabled={isNodeSource} onChange={(type) => patch({ type: type as FieldSpec["type"] })} />
                    <label className="inline-flex items-center gap-2 text-xs">
                      <Checkbox checked={Boolean(field.required)} disabled={isNodeSource && !sourceOptions.find((option) => option.value === source)?.output.required}
                        onCheckedChange={(checked) => patch({ required: checked === true })} />
                      {t("automation.managedAgent.fieldRequired")}
                    </label>
                    <Button type="button" variant="ghost" size="sm" onClick={() => onChange({ [key]: fields.filter((_, offset) => offset !== index) })}>
                      {t("automation.managedAgent.removeField")}
                    </Button>
                  </div>
                  {key === "declaredInputs" && (
                    <SelectControl ariaLabel={t("automation.managedAgent.fieldSource")} placeholder={t("automation.managedAgent.fieldSource")} value={source} options={options} onChange={(value) => {
                      const output = sourceOptions.find((item) => item.value === value)?.output;
                      patch({ source: value, ...(output ? { type: output.type, required: Boolean(field.required && output.required) } : {}) });
                    }} />
                  )}
                </div>
              );
            })}
            <Button type="button" size="sm" variant="outline" className="justify-self-start" onClick={() => onChange({ [key]: [...fields, newField(fields, id)] })}>
              {t(key === "declaredInputs" ? "automation.managedAgent.addInput" : "automation.managedAgent.addOutput")}
            </Button>
          </fieldset>
        ))}
      </div>
    </Disclosure>
  );
}
