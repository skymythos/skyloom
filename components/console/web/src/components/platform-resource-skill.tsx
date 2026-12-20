import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { getSkillDraft } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { useClientDraftScope } from "../lib/client-draft-scope";
import { createFromAssistant } from "../lib/marketplace-creation-api";
import { readCreationMetadata, updateCreationMetadata } from "../lib/marketplace-creation-source";
import type { PlatformResourceFormProps } from "../lib/platform-resource-draft";
import type { SkillDraftView } from "../lib/types";
import { PageFormField, PageFormGrid } from "./product/page";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { Textarea } from "./ui/textarea";
import { SelectControl } from "./ui/select";
import { useI18n } from "./use-i18n";

export function PlatformResourceSkill(props: PlatformResourceFormProps) {
  const { t, formatError } = useI18n();
  const queryClient = useQueryClient();
  const identity = useCurrentIdentity();
  const clientScope = useClientDraftScope(props.workspaceId);
  const scopeCurrent = clientScope.capture();
  const storageKey = `fusion:skill-create:${JSON.stringify([clientScope.userId, props.workspaceId, props.draftId])}`;
  const [saved, setSaved] = useState<{ capabilityId: string; revision: number } | undefined>(() => {
    try { const value = JSON.parse(sessionStorage.getItem(storageKey) ?? "null"); return value && typeof value.capabilityId === "string" && typeof value.revision === "number" ? value : undefined; } catch { return undefined; }
  });
  const [retained, setRetained] = useState<SkillDraftView>();
  useEffect(() => {
    clientScope.onClear(() => {
      const prefix = `fusion:skill-create:${JSON.stringify([clientScope.userId, props.workspaceId]).slice(0, -1)},`;
      try { for (let index = sessionStorage.length - 1; index >= 0; index--) { const key = sessionStorage.key(index); if (key?.startsWith(prefix)) sessionStorage.removeItem(key); } } catch { /* 存储不可用 */ }
    });
  }, [clientScope, props.workspaceId]);
  const accept = (draft: SkillDraftView) => {
    if (!scopeCurrent()) throw new Error("skill_creation_scope_changed");
    setRetained(draft);
    const value = { capabilityId: draft.capabilityId, revision: draft.revision };
    setSaved(value);
    try { sessionStorage.setItem(storageKey, JSON.stringify(value)); } catch { /* 存储不可用时保留内存状态 */ }
  };
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const lock = useRef(false);
  const metadata = readCreationMetadata("skill", props.source);
  const disabled = !!props.disabled || busy;
  const update = (patch: { name?: string; description?: string }) => props.onChange(updateCreationMetadata("skill", props.source, patch));
  const save = async () => {
    if (lock.current || disabled || !identity.data) return;
    lock.current = true; setBusy(true); props.onBusyChange(true); setError(undefined);
    try {
      const recovered = !retained && saved ? { ...await getSkillDraft({ workspaceId: props.workspaceId, capabilityId: saved.capabilityId }), revision: saved.revision } : retained;
      const result = await createFromAssistant({ kind: "skill", scope: props.scope, workspaceId: props.workspaceId, source: props.source, id: props.draftId }, identity.data.userId, recovered, accept);
      if (!scopeCurrent()) return;
      void queryClient.invalidateQueries({ queryKey: ["skybot-capabilities"] });
      try { sessionStorage.removeItem(storageKey); } catch { /* 存储不可用 */ }
      props.onCreated({ resourceKind: "skill", resourceId: result.id, link: result.href, receipt: { workspaceId: props.workspaceId, scope: props.scope, status: "draft" } });
    } catch (cause) { setError(cause); }
    finally { lock.current = false; setBusy(false); props.onBusyChange(false); }
  };
  return <div className="grid min-w-0 gap-4">
    <PageFormGrid columns={2}>
      <PageFormField label={t("catalog.labels.skillName")} htmlFor="platform-skill-name"><Input id="platform-skill-name" value={metadata.name} disabled={disabled || !!retained || !!saved || !metadata.editable} onChange={event => update({ name: event.target.value })} /></PageFormField>
      <PageFormField label={t("skill.skillCreateDialog.purpose")} htmlFor="platform-skill-description"><Input id="platform-skill-description" value={metadata.description} disabled={disabled || !metadata.editable} onChange={event => update({ description: event.target.value })} /></PageFormField>
      <PageFormField label={t("template.lifecycle.scope")}><SelectControl ariaLabel={t("template.lifecycle.scope")} placeholder={t("template.lifecycle.scope")} value={props.scope} disabled={disabled || !!retained || !!saved} options={[{ value: "workspace", label: t("template.lifecycle.workspace") }, { value: "public", label: t("template.lifecycle.public") }]} onChange={value => props.onChange(props.source, value as "workspace" | "public")} /></PageFormField>
    </PageFormGrid>
    {!metadata.editable && <p role="status" className="text-xs">{t("marketCreate.fixSource")}</p>}
    <PageFormField label="SKILL.md" htmlFor="platform-skill-source"><Textarea id="platform-skill-source" value={props.source} disabled={disabled} onChange={event => props.onChange(event.target.value)} className="min-h-96 font-mono text-xs leading-6" /></PageFormField>
    {Boolean(error) && <p role="alert" className="text-xs text-destructive">{formatError(error)}</p>}
    <div className="flex justify-end gap-2 border-t border-border pt-4"><Button type="button" variant="outline" disabled={disabled} onClick={props.onCancel}>{t("common.cancel")}</Button><Button type="button" disabled={disabled || !identity.data} onClick={() => void save()}>{t(busy ? "common.saving" : "template.lifecycle.save")}</Button></div>
  </div>;
}
