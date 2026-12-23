import { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Trash2 } from "lucide-react";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { SaveButton } from "../ui/save-button";
import { SelectControl } from "../ui/select";
import { Switch } from "../ui/switch";
import { useI18n } from "../use-i18n";
import type { Translator } from "../../lib/i18n";
import {
  getMCPAssetPolicy,
  saveMCPAssetPolicy,
  type MCPAssetDefaultPolicy,
  type MCPAssetPolicy,
  type MCPToolExecutionPolicy,
} from "../../lib/mcp-assets-api";
import { useSettingsMutation } from "../../lib/settings-mutation";

export type PolicySelectValue = "inherit" | MCPToolExecutionPolicy;

export interface MCPAssetPolicyDraft {
  enabled: boolean;
  defaultPolicy: MCPAssetDefaultPolicy;
  toolPolicies: Record<string, MCPToolExecutionPolicy>;
}

const emptyDraft: MCPAssetPolicyDraft = {
  enabled: true,
  defaultPolicy: "",
  toolPolicies: {},
};

export function toPolicySelectValue(policy: MCPAssetDefaultPolicy | undefined): PolicySelectValue {
  return policy || "inherit";
}

export function fromPolicySelectValue(value: string): MCPAssetDefaultPolicy {
  return value === "allow" || value === "ask" || value === "deny" ? value : "";
}

function sameToolPolicyMap(
  a: Record<string, MCPToolExecutionPolicy>,
  b: Record<string, MCPToolExecutionPolicy>,
): boolean {
  const keysA = Object.keys(a).sort();
  const keysB = Object.keys(b).sort();
  if (keysA.length !== keysB.length) return false;
  return keysA.every((key, idx) => key === keysB[idx] && a[key] === b[key]);
}

function isSameDraft(draft: MCPAssetPolicyDraft, server: MCPAssetPolicy): boolean {
  return (
    draft.enabled === server.enabled &&
    draft.defaultPolicy === server.defaultPolicy &&
    sameToolPolicyMap(draft.toolPolicies, server.toolPolicies ?? {})
  );
}

export function policySelectOptions(t: Translator, inheritLabel?: string) {
  return [
    { value: "inherit", label: inheritLabel ?? t("mcp.assetPolicy.inherit") },
    { value: "allow", label: t("mcp.assetPolicy.allow") },
    { value: "ask", label: t("mcp.assetPolicy.ask") },
    { value: "deny", label: t("mcp.assetPolicy.deny") },
  ];
}

export function policyBadgeInfo(
  t: Translator,
  policy: MCPAssetDefaultPolicy | undefined,
): { label: string; tone: "success" | "approval" | "destructive" } | null {
  switch (policy) {
    case "allow":
      return { label: t("mcp.assetPolicy.badgeAllow"), tone: "success" };
    case "ask":
      return { label: t("mcp.assetPolicy.badgeAsk"), tone: "approval" };
    case "deny":
      return { label: t("mcp.assetPolicy.badgeDeny"), tone: "destructive" };
    default:
      return null;
  }
}

export function useMCPAssetPolicyState(assetId: string, canEdit: boolean) {
  const queryClient = useQueryClient();
  const queryKey = useMemo(() => ["mcp-asset-policy", assetId] as const, [assetId]);
  const query = useQuery({
    queryKey,
    queryFn: () => getMCPAssetPolicy(assetId),
    retry: false,
    refetchOnWindowFocus: false,
  });

  const [draft, setDraft] = useState<MCPAssetPolicyDraft>(emptyDraft);
  const [initializedRevision, setInitializedRevision] = useState<string>("");

  useEffect(() => {
    if (!query.data) return;
    const marker = `${query.data.assetId}:${query.data.revision}`;
    const isCurrentlyDirty = initializedRevision !== "" && !isSameDraft(draft, query.data);
    if (initializedRevision === "" || (!isCurrentlyDirty && initializedRevision !== marker)) {
      setDraft({
        enabled: query.data.enabled,
        defaultPolicy: query.data.defaultPolicy,
        toolPolicies: { ...(query.data.toolPolicies ?? {}) },
      });
      setInitializedRevision(marker);
    }
  }, [query.data]); // eslint-disable-line react-hooks/exhaustive-deps

  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: () =>
      saveMCPAssetPolicy({
        assetId,
        enabled: draft.enabled,
        defaultPolicy: draft.defaultPolicy,
        toolPolicies: draft.toolPolicies,
        expectedRevision: query.data?.revision ?? 0,
      }),
    onSuccess: (saved) => {
      queryClient.setQueryData(queryKey, saved);
      setDraft({
        enabled: saved.enabled,
        defaultPolicy: saved.defaultPolicy,
        toolPolicies: { ...(saved.toolPolicies ?? {}) },
      });
      setInitializedRevision(`${saved.assetId}:${saved.revision}`);
      for (const invalidKey of [
        queryKey,
        ["mcp-tools"],
        ["mcp-tool-catalog"],
        ["marketplace-assets"],
        ["marketplace-asset", assetId],
      ]) {
        void queryClient.invalidateQueries({ queryKey: invalidKey });
      }
    },
  });

  const loaded = Boolean(query.data);
  const dirty = Boolean(query.data && !isSameDraft(draft, query.data));
  const editable = Boolean(canEdit && loaded && !save.isPending);

  const setEnabled = (enabled: boolean) => setDraft((prev) => ({ ...prev, enabled }));
  const setDefaultPolicy = (defaultPolicy: MCPAssetDefaultPolicy) =>
    setDraft((prev) => ({ ...prev, defaultPolicy }));
  const setToolPolicy = (toolName: string, decision: MCPAssetDefaultPolicy) => {
    setDraft((prev) => {
      const nextTools = { ...prev.toolPolicies };
      if (decision === "") {
        delete nextTools[toolName];
      } else {
        nextTools[toolName] = decision;
      }
      return { ...prev, toolPolicies: nextTools };
    });
  };
  const discard = () => {
    if (!query.data) return;
    setDraft({
      enabled: query.data.enabled,
      defaultPolicy: query.data.defaultPolicy,
      toolPolicies: { ...(query.data.toolPolicies ?? {}) },
    });
    save.reset();
  };

  return {
    query,
    loaded,
    draft,
    dirty,
    editable,
    save,
    setEnabled,
    setDefaultPolicy,
    setToolPolicy,
    discard,
  };
}

export function MCPAssetPolicyToolbar({
  builtin,
  canEdit,
  state,
}: {
  builtin: boolean;
  canEdit: boolean;
  state: ReturnType<typeof useMCPAssetPolicyState>;
}) {
  const { t, formatError } = useI18n();
  const { query, loaded, draft, dirty, editable, save, setEnabled, setDefaultPolicy, discard } = state;

  if (!loaded && !canEdit) return null;
  if (!loaded && canEdit && query.isPending) return null;

  const defaultBadge = policyBadgeInfo(t, draft.defaultPolicy);

  return (
    <div className="grid gap-3 rounded-lg border border-border bg-surface-subtle/50 p-3.5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="grid gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-xs font-semibold text-foreground">{t("mcp.assetPolicy.title")}</h3>
            {loaded && !draft.enabled && <Badge tone="destructive">{t("mcp.assetPolicy.badgeDisabled")}</Badge>}
            {loaded && defaultBadge && (
              <Badge tone={defaultBadge.tone}>
                {t("mcp.assetPolicy.badgeDefault", { policy: defaultBadge.label })}
              </Badge>
            )}
          </div>
          <p className="text-xs text-muted-foreground">
            {builtin ? t("mcp.assetPolicy.builtinHint") : t("mcp.assetPolicy.description")}
          </p>
        </div>

        {canEdit && loaded && (
          <div className="flex flex-wrap items-center gap-3">
            {!builtin && (
              <label className="flex items-center gap-2 text-xs text-foreground">
                <span>{t("mcp.assetPolicy.enabled")}</span>
                <Switch
                  aria-label={t("mcp.assetPolicy.enabled")}
                  checked={draft.enabled}
                  disabled={!editable}
                  onCheckedChange={setEnabled}
                />
              </label>
            )}
            <div className="w-44">
              <SelectControl
                ariaLabel={t("mcp.assetPolicy.defaultPolicy")}
                placeholder={t("mcp.assetPolicy.defaultPolicy")}
                value={toPolicySelectValue(draft.defaultPolicy)}
                options={policySelectOptions(t)}
                disabled={!editable}
                onChange={(value) => setDefaultPolicy(fromPolicySelectValue(value))}
              />
            </div>
            {dirty && (
              <div className="flex items-center gap-2">
                <Button type="button" variant="outline" size="sm" disabled={save.isPending} onClick={discard}>
                  {t("mcp.assetPolicy.discard")}
                </Button>
                <SaveButton
                  type="button"
                  size="sm"
                  pending={save.isPending}
                  disabled={!editable || !dirty}
                  onClick={() => save.mutate()}
                >
                  {t("mcp.assetPolicy.save")}
                </SaveButton>
              </div>
            )}
          </div>
        )}
      </div>

      {canEdit && query.isError && (
        <p role="alert" className="text-xs text-destructive">
          {formatError(query.error, "mcp.assetPolicy.loadFailed")}
        </p>
      )}
      {canEdit && save.isError && (
        <p role="alert" className="text-xs text-destructive">
          {formatError(save.error, "mcp.assetPolicy.saveFailed")}
        </p>
      )}
    </div>
  );
}

export function LocalMCPAssetPolicySection({
  assetId,
  builtin,
  canEdit,
}: {
  assetId: string;
  builtin: boolean;
  canEdit: boolean;
}) {
  const { t } = useI18n();
  const state = useMCPAssetPolicyState(assetId, canEdit);
  const [newToolName, setNewToolName] = useState("");
  const entries = Object.entries(state.draft.toolPolicies).sort(([a], [b]) => a.localeCompare(b));

  return (
    <div className="grid gap-4">
      <MCPAssetPolicyToolbar builtin={builtin} canEdit={canEdit} state={state} />
      {state.loaded && (entries.length > 0 || canEdit) && (
        <div className="grid gap-3 rounded-lg border border-border p-4">
          {entries.length > 0 && (
            <ul className="grid gap-2">
              {entries.map(([name, decision]) => (
                <li key={name} className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-mono text-xs text-foreground">{name}</span>
                  <div className="flex items-center gap-2">
                    {canEdit ? (
                      <>
                        <div className="w-40">
                          <SelectControl
                            ariaLabel={t("mcp.assetPolicy.toolPolicy", { name })}
                            placeholder={t("mcp.assetPolicy.inherit")}
                            value={decision}
                            options={policySelectOptions(t)}
                            disabled={!state.editable}
                            onChange={(value) => state.setToolPolicy(name, fromPolicySelectValue(value))}
                          />
                        </div>
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          aria-label={t("mcp.assetPolicy.removeTool", { name })}
                          disabled={!state.editable}
                          onClick={() => state.setToolPolicy(name, "")}
                        >
                          <Trash2 className="size-3.5" aria-hidden="true" />
                        </Button>
                      </>
                    ) : (
                      (() => {
                        const badge = policyBadgeInfo(t, decision);
                        return badge ? <Badge tone={badge.tone}>{badge.label}</Badge> : null;
                      })()
                    )}
                  </div>
                </li>
              ))}
            </ul>
          )}
          {canEdit && (
            <div className="flex flex-wrap items-center gap-2">
              <Input
                aria-label={t("mcp.assetPolicy.manualToolLabel")}
                placeholder={t("mcp.assetPolicy.manualToolPlaceholder")}
                className="max-w-xs"
                value={newToolName}
                disabled={!state.editable}
                onChange={(event) => setNewToolName(event.target.value)}
              />
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={!state.editable || !newToolName.trim()}
                onClick={() => {
                  const trimmed = newToolName.trim();
                  if (!trimmed) return;
                  state.setToolPolicy(trimmed, "ask");
                  setNewToolName("");
                }}
              >
                <Plus className="size-3.5" aria-hidden="true" />
                {t("mcp.assetPolicy.addTool")}
              </Button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
