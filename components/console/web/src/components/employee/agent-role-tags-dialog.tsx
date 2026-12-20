import { useEffect, useMemo, useRef, useState, type FormEvent, type RefObject } from "react";
import { useMutation, useQueries, useQueryClient } from "@tanstack/react-query";
import { ApiClientError } from "../../api/errors";
import {
  agentRoleTagsQueryKey,
  createAgentRoleTag,
  deleteAgentRoleTag,
  localizeAgentRoleTag,
  saveAgentRoleTag,
  useAgentRoleTags,
  type AgentRoleTag,
} from "../../lib/agent-role-tags-api";
import type { Translator } from "../../lib/i18n";
import { listMarketplaceAssets } from "../../lib/http-api";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { managedAgentAssetContent } from "../../pages/fusion-managed-role-schema";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { Input } from "../ui/input";
import type { OverlayLayer } from "../ui/overlay-layer-context";
import { SaveButton } from "../ui/save-button";
import { toast } from "../ui/sonner";
import { useI18n } from "../use-i18n";

export function roleTagFailureMessage(error: unknown, t: Translator): string {
  if (error instanceof ApiClientError) {
    if (error.code === "marketplace.asset.name_exists") return t("employee.roleTags.errorDuplicate");
    if (error.code === "marketplace.asset.revision_conflict") return t("employee.roleTags.errorConflict");
    if (error.code === "auth.forbidden") return t("employee.roleTags.errorForbidden");
  }
  return t("employee.roleTags.errorGeneric");
}

export function validateRoleTagLabel(raw: string, t: Translator): { label?: string; error?: string } {
  const label = raw.trim();
  if (!label) return { error: t("employee.roleTags.errorEmpty") };
  if ([...label].length > 32) return { error: t("employee.roleTags.errorTooLong") };
  return { label };
}

function useAgentRoleTagImpacts(workspaceId: string, tags: readonly AgentRoleTag[]) {
  const catalogs = useQueries({
    queries: (["workspace", "public"] as const).map((scope) => ({
      queryKey: ["marketplace-assets", scope, ...(scope === "workspace" ? [workspaceId] : []), "agent"],
      queryFn: () => listMarketplaceAssets({ scope, kind: "agent", ...(scope === "workspace" ? { workspaceId } : {}) }),
      enabled: Boolean(workspaceId),
      retry: false,
    })),
  });

  return useMemo(() => {
    const activeIds = new Set(tags.map((item) => item.id));
    const counts = new Map<string, { boundCount: number; singleBoundCount: number }>();
    const assets = [...new Map(catalogs.flatMap((res) => res.data ?? []).map((asset) => [asset.id, asset])).values()]
      .filter((asset) => asset.status === "active");
    for (const asset of assets) {
      const managed = managedAgentAssetContent(asset);
      if (!managed) continue;
      const activeRoles = (managed.roles ?? []).filter((id) => activeIds.has(id));
      for (const id of activeRoles) {
        const current = counts.get(id) ?? { boundCount: 0, singleBoundCount: 0 };
        current.boundCount += 1;
        if (activeRoles.length === 1) current.singleBoundCount += 1;
        counts.set(id, current);
      }
    }
    return counts;
  }, [catalogs, tags]);
}

export function ManageAgentRoleTagsDialog({
  open,
  workspaceId,
  initialRenameId = null,
  fallbackFocusRef,
  onClose,
  onDeleted,
}: {
  open: boolean;
  workspaceId: string;
  initialRenameId?: string | null;
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
  onDeleted?: (id: string) => void;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const roleTags = useAgentRoleTags();
  const tags = useMemo(() => roleTags.data ?? [], [roleTags.data]);
  const impacts = useAgentRoleTagImpacts(workspaceId, tags);

  const [newLabel, setNewLabel] = useState("");
  const [formError, setFormError] = useState<string | null>(null);
  const [editingId, setEditingId] = useState<string | null>(initialRenameId);
  const [editLabel, setEditLabel] = useState("");
  const [editError, setEditError] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<AgentRoleTag | null>(null);
  const initializedOpen = useRef(false);

  useEffect(() => {
    if (!open) {
      initializedOpen.current = false;
      setFormError(null);
      setEditError(null);
      setEditingId(null);
      setDeleteTarget(null);
      return;
    }
    if (initializedOpen.current) return;
    if (initialRenameId) {
      const target = tags.find((item) => item.id === initialRenameId);
      if (target) {
        initializedOpen.current = true;
        setEditingId(target.id);
        setEditLabel(localizeAgentRoleTag(target, t));
        setEditError(null);
      }
    } else {
      initializedOpen.current = true;
    }
  }, [open, initialRenameId, tags, t]);

  const createMutation = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: (label: string) => createAgentRoleTag({ workspaceId, label }),
    onSuccess: (created) => {
      setNewLabel("");
      setFormError(null);
      queryClient.setQueryData<AgentRoleTag[]>(agentRoleTagsQueryKey, (prev) => prev ? [...prev, created] : [created]);
      void queryClient.invalidateQueries({ queryKey: agentRoleTagsQueryKey });
    },
    onError: (error) => {
      setFormError(roleTagFailureMessage(error, t));
    },
  });

  const saveMutation = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: (input: { id: string; label: string; expectedRevision: number }) =>
      saveAgentRoleTag({ workspaceId, ...input }),
    onSuccess: (saved) => {
      setEditingId(null);
      setEditError(null);
      queryClient.setQueryData<AgentRoleTag[]>(agentRoleTagsQueryKey, (prev) =>
        prev ? prev.map((item) => (item.id === saved.id ? saved : item)) : [saved],
      );
      void queryClient.invalidateQueries({ queryKey: agentRoleTagsQueryKey });
    },
    onError: (error) => {
      setEditError(roleTagFailureMessage(error, t));
    },
  });

  function handleCreate(event: FormEvent) {
    event.preventDefault();
    const checked = validateRoleTagLabel(newLabel, t);
    if (checked.error || !checked.label) {
      setFormError(checked.error ?? t("employee.roleTags.errorEmpty"));
      return;
    }
    setFormError(null);
    createMutation.mutate(checked.label);
  }

  function startEdit(tag: AgentRoleTag) {
    setEditingId(tag.id);
    setEditLabel(localizeAgentRoleTag(tag, t));
    setEditError(null);
  }

  function handleSaveRename(event: FormEvent, tag: AgentRoleTag) {
    event.preventDefault();
    const checked = validateRoleTagLabel(editLabel, t);
    if (checked.error || !checked.label) {
      setEditError(checked.error ?? t("employee.roleTags.errorEmpty"));
      return;
    }
    setEditError(null);
    saveMutation.mutate({ id: tag.id, label: checked.label, expectedRevision: tag.revision });
  }

  return <>
    <Dialog
      open={open}
      title={t("employee.roleTags.manageTitle")}
      className="w-[min(36rem,calc(100vw-2rem))]"
      fallbackFocusRef={fallbackFocusRef}
      closeDisabled={createMutation.isPending || saveMutation.isPending || Boolean(deleteTarget)}
      onClose={onClose}
      footer={<Button type="button" variant="outline" onClick={onClose}>{t("common.close")}</Button>}
    >
      <div className="grid gap-4">
        <p className="text-xs leading-5 text-muted-foreground">{t("employee.roleTags.manageDescription")}</p>
        <form className="grid gap-2" onSubmit={handleCreate}>
          <div className="flex items-center gap-2">
            <Input
              aria-label={t("employee.roleTags.newPlaceholder")}
              placeholder={t("employee.roleTags.newPlaceholder")}
              value={newLabel}
              disabled={createMutation.isPending}
              onChange={(event) => setNewLabel(event.target.value)}
            />
            <SaveButton pending={createMutation.isPending} disabled={createMutation.isPending}>
              {t("employee.roleTags.add")}
            </SaveButton>
          </div>
          {formError && <p role="alert" className="text-xs text-destructive">{formError}</p>}
        </form>

        {roleTags.isLoading && <p role="status" className="py-4 text-xs text-muted-foreground">{t("employee.roleTags.loading")}</p>}
        {roleTags.isError && (
          <div role="alert" className="grid gap-2 rounded-lg border border-destructive bg-destructive-soft p-3 text-xs text-destructive">
            <p>{t("employee.roleTags.loadFailed")}</p>
            <Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={() => void roleTags.refetch()}>
              {t("employee.roleTags.retry")}
            </Button>
          </div>
        )}
        {roleTags.isSuccess && !tags.length && (
          <p className="py-4 text-center text-xs text-muted-foreground">{t("employee.roleTags.empty")}</p>
        )}
        {roleTags.isSuccess && tags.length > 0 && (
          <ul className="divide-y divide-border rounded-xl border border-border">
            {tags.map((tag) => {
              const display = localizeAgentRoleTag(tag, t);
              const impact = impacts.get(tag.id) ?? { boundCount: 0, singleBoundCount: 0 };
              const editing = editingId === tag.id;
              return (
                <li key={tag.id} className="grid gap-2 px-3 py-2.5">
                  {editing ? (
                    <form className="grid gap-2" onSubmit={(event) => handleSaveRename(event, tag)}>
                      <div className="flex items-center gap-2">
                        <Input
                          aria-label={t("employee.roleTags.renameNamed", { name: display })}
                          value={editLabel}
                          disabled={saveMutation.isPending}
                          onChange={(event) => setEditLabel(event.target.value)}
                        />
                        <SaveButton size="sm" pending={saveMutation.isPending} disabled={saveMutation.isPending}>
                          {t("employee.roleTags.save")}
                        </SaveButton>
                        <Button type="button" variant="ghost" size="sm" disabled={saveMutation.isPending} onClick={() => { setEditingId(null); setEditError(null); }}>
                          {t("employee.roleTags.cancel")}
                        </Button>
                      </div>
                      {editError && <p role="alert" className="text-xs text-destructive">{editError}</p>}
                    </form>
                  ) : (
                    <div className="flex items-center justify-between gap-3">
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <span className="truncate text-sm font-medium">{display}</span>
                          <Badge>{t(tag.builtin ? "employee.roleTags.builtinBadge" : "employee.roleTags.customBadge")}</Badge>
                        </div>
                        <p className="mt-0.5 text-xs text-muted-foreground">
                          {impact.boundCount > 0 ? t("employee.roleTags.boundCount", { count: impact.boundCount }) : t("employee.roleTags.unbound")}
                        </p>
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5">
                        <Button type="button" variant="outline" size="sm" aria-label={t("employee.roleTags.renameNamed", { name: display })} onClick={() => startEdit(tag)}>
                          {t("employee.roleTags.rename")}
                        </Button>
                        <Button type="button" variant="outline" size="sm" aria-label={t("employee.roleTags.deleteNamed", { name: display })} onClick={() => setDeleteTarget(tag)}>
                          {t("employee.roleTags.delete")}
                        </Button>
                      </div>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </Dialog>

    <DeleteAgentRoleTagDialog
      open={Boolean(deleteTarget)}
      tag={deleteTarget}
      workspaceId={workspaceId}
      layer="nested"
      onClose={() => setDeleteTarget(null)}
      onDeleted={onDeleted}
    />
  </>;
}

export function DeleteAgentRoleTagDialog({
  open,
  tag,
  workspaceId,
  layer = "default",
  fallbackFocusRef,
  onClose,
  onDeleted,
}: {
  open: boolean;
  tag: AgentRoleTag | null;
  workspaceId: string;
  layer?: OverlayLayer;
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
  onDeleted?: (id: string) => void;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const roleTags = useAgentRoleTags();
  const tags = useMemo(() => roleTags.data ?? [], [roleTags.data]);
  const impacts = useAgentRoleTagImpacts(workspaceId, tags);
  const [errorText, setErrorText] = useState<string | null>(null);

  useEffect(() => {
    if (!open) setErrorText(null);
  }, [open, tag?.id]);

  const deleteMutation = useMutation({
    mutationFn: (target: AgentRoleTag) => deleteAgentRoleTag({ workspaceId, id: target.id, expectedRevision: target.revision }),
    onSuccess: (_result, target) => {
      const name = localizeAgentRoleTag(target, t);
      queryClient.setQueryData<AgentRoleTag[]>(agentRoleTagsQueryKey, (prev) => prev ? prev.filter((item) => item.id !== target.id) : []);
      void queryClient.invalidateQueries({ queryKey: agentRoleTagsQueryKey });
      toast.success(t("employee.roleTags.deletedToast", { name }));
      onDeleted?.(target.id);
      onClose();
    },
    onError: (error) => {
      setErrorText(roleTagFailureMessage(error, t));
    },
  });

  if (!tag) return null;
  const tagName = localizeAgentRoleTag(tag, t);
  const impact = impacts.get(tag.id) ?? { boundCount: 0, singleBoundCount: 0 };
  const impactMessage = impact.boundCount === 0
    ? t("employee.roleTags.deleteImpactNone")
    : impact.singleBoundCount > 0
      ? t("employee.roleTags.deleteImpactUncategorized", { bound: impact.boundCount, name: tagName, uncategorized: impact.singleBoundCount })
      : t("employee.roleTags.deleteImpactKept", { bound: impact.boundCount, name: tagName });

  return (
    <Dialog
      open={open}
      layer={layer}
      title={t("employee.roleTags.deleteTitle", { name: tagName })}
      initialFocusSelector="[data-role-tag-delete-cancel]"
      fallbackFocusRef={fallbackFocusRef}
      busy={deleteMutation.isPending}
      closeDisabled={deleteMutation.isPending}
      onClose={onClose}
      footer={<>
        <Button data-role-tag-delete-cancel type="button" variant="ghost" disabled={deleteMutation.isPending} onClick={onClose}>
          {t("employee.roleTags.cancel")}
        </Button>
        <Button type="button" variant="destructive" disabled={deleteMutation.isPending} onClick={() => deleteMutation.mutate(tag)}>
          {t(deleteMutation.isPending ? "employee.roleTags.deleting" : "employee.roleTags.deleteConfirm")}
        </Button>
      </>}
    >
      <p className="text-sm leading-6">{impactMessage}</p>
      {errorText && <p role="alert" className="mt-3 text-xs text-destructive">{errorText}</p>}
    </Dialog>
  );
}
