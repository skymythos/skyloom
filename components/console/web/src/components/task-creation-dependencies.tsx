import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { EmployeeCreationFlow } from "../pages/agent-create-page";
import { emptyFusionManagedRole, type FusionManagedCapabilityRef } from "../pages/fusion-managed-role";
import { colleagueApi } from "../lib/colleague-api";
import { getCurrentIdentity, listCapabilities } from "../lib/http-api";
import { createFromAssistant } from "../lib/marketplace-creation-api";
import { LocalizedError } from "../lib/i18n-errors";
import { publishedTaskCapabilities, type TaskEmployeeSuggestion } from "../lib/task-creation-assistant";
import { useOnboardingScope } from "../pages/use-onboarding-scope";
import type { Employee } from "../store/colleague-store";
import type { SkillDraftView } from "../lib/types";
import { PageFormField } from "./product/page";
import { Button } from "./ui/button";
import { Textarea } from "./ui/textarea";
import { useI18n } from "./use-i18n";

/** 写入只发生在用户确认后；分步失败保留已建 Skill 的身份，重试不重复创建。 */
export function TaskSkillDependency({ workspaceId, id, source, onCompleted, onBusyChange, onDraftChange }: {
  workspaceId: string; id: string; source: string; onCompleted: (reference: FusionManagedCapabilityRef) => Promise<void>; onBusyChange: (busy: boolean) => void; onDraftChange: (source: string) => void;
}) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const [value, setValue] = useState(source);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const [retained, setRetained] = useState<SkillDraftView>();
  const retainedRef = useRef(retained); retainedRef.current = retained;
  const locked = useRef(false);
  const bind = useOnboardingScope(`${workspaceId}:${id}`);
  async function submit() {
    if (locked.current) return;
    locked.current = true; setBusy(true); onBusyChange(true); setError(undefined);
    const guard = bind();
    try {
      const identity = await getCurrentIdentity(); guard();
      const result = await createFromAssistant({ kind: "skill", scope: "workspace", workspaceId, source: value, id }, identity.displayName || identity.userId, retainedRef.current, draft => { guard(); retainedRef.current = draft; setRetained(draft); });
      guard();
      void client.invalidateQueries({ queryKey: ["skybot-capabilities"] });
      const capabilities = await listCapabilities({ workspaceId, kind: "skill" }); guard();
      const reference = capabilities.filter(item => item.id === result.id).flatMap(publishedTaskCapabilities)[0];
      if (!reference) throw new LocalizedError("taskCreation.skillNotReady");
      await onCompleted(reference);
    } catch (reason) { try { guard(); setError(reason); } catch { /* 已离开的表单不再接收结果。 */ } }
    finally { locked.current = false; try { guard(); setBusy(false); onBusyChange(false); } catch { /* 生命周期已结束。 */ } }
  }
  return <form className="grid min-w-0 gap-4" aria-busy={busy} onSubmit={event => { event.preventDefault(); void submit(); }}>
    <p className="text-xs leading-6 text-muted-foreground">{t("taskCreation.skillHint")}</p>
    <PageFormField label="SKILL.md" htmlFor={`task-skill-${id}`}><Textarea id={`task-skill-${id}`} name="source" required value={value} disabled={busy} onChange={event => { setValue(event.target.value); onDraftChange(event.target.value); }} className="min-h-80 font-mono text-xs leading-6" /></PageFormField>
    {Boolean(error) && <p role="alert" className="text-xs text-destructive">{formatError(error)}</p>}
    <Button type="submit" className="justify-self-end" disabled={busy}>{t(busy ? "common.saving" : "taskCreation.skillSubmit")}</Button>
  </form>;
}

/** 复用正式员工三步；只有服务端重新读取的 ready 实例才能成为编排依赖。 */
export function TaskEmployeeDependency({ workspaceId, id, suggestion, onCompleted, onBusyChange, onDraftChange, onCancel }: {
  workspaceId: string; id: string; suggestion: TaskEmployeeSuggestion; onCompleted: (employee: Employee) => Promise<void>; onBusyChange: (busy: boolean) => void; onDraftChange: (value: TaskEmployeeSuggestion) => void; onCancel: () => void;
}) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const [created, setCreated] = useState<Employee>();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const bind = useOnboardingScope(`${workspaceId}:${id}`);
  async function check(employee: Employee) {
    if (busy) return;
    const guard = bind();
    setBusy(true); onBusyChange(true); setError(undefined);
    try {
      const identity = await getCurrentIdentity(); guard();
      const latest = await colleagueApi.get({ ownerId: identity.userId, workspaceId, employeeId: employee.id }, new AbortController().signal); guard();
      if (latest.ownerUserId !== identity.userId || latest.kind !== "specialist" || latest.lifecycle !== "active" || latest.status !== "ready" || !latest.configuration?.defaultModel) throw new LocalizedError("taskCreation.employeeNotReady");
      await client.invalidateQueries({ queryKey: ["worknode-employees"] }); guard();
      await onCompleted(latest);
    } catch (reason) { try { guard(); setError(reason); } catch { /* 不回填新工作区。 */ } }
    finally { try { guard(); setBusy(false); onBusyChange(false); } catch { /* 已卸载。 */ } }
  }
  return <div className="flex min-h-0 flex-1 flex-col gap-4">
    {!created ? <EmployeeCreationFlow workspaceId={workspaceId} assetName={`task-${id}`} initialRole={{ ...emptyFusionManagedRole(), ...suggestion }} embedded onBusyChange={onBusyChange} onDraftChange={patch => onDraftChange({ displayName: patch.displayName ?? suggestion.displayName, description: patch.description ?? suggestion.description, instructions: patch.instructions ?? suggestion.instructions, capabilityRefs: patch.capabilityRefs ?? suggestion.capabilityRefs, defaultModel: patch.defaultModel })} onEmployeeCreated={employee => { setCreated(employee); void check(employee); }} onCancel={onCancel} /> : <p role="status" className="text-xs text-muted-foreground">{t("taskCreation.employeeChecking")}</p>}
    {Boolean(error) && <div className="grid gap-3"><p role="alert" className="text-xs text-destructive">{formatError(error)}</p><Button type="button" variant="outline" disabled={busy} onClick={() => created && void check(created)}>{t("common.retry")}</Button></div>}
  </div>;
}
