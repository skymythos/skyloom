import { useRef, useState, type RefObject } from "react";
import { hashKey, useQuery } from "@tanstack/react-query";
import { getMarketplaceAsset } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { createRequestId } from "../lib/request-id";
import type { MarketplaceAsset } from "../lib/types";
import { canMaintainAgentAsset } from "../pages/agent-asset-permissions";
import { AgentCreateForm } from "../pages/agent-create-page";
import { AgentInlineEditor } from "../pages/agent-inline-editor";
import { managedAgentAssetContent, readFusionManagedRole, type FusionManagedRole } from "../pages/fusion-managed-role";
import { QueryState } from "./query-state";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { useI18n } from "./use-i18n";

export type AgentConfigurationReference = { assetId: string; version: string; releaseId?: string; digest?: string };

type Target = { kind: "create"; role?: FusionManagedRole } | { kind: "asset"; id: string };

/** 配置保存到 Market；显式应用才变更调用方的选择，内部快照由资源保存生成。 */
export function AgentConfiguration({ workspaceId, agentRef, nested = false, applyLabel, onClose, onApply, fallbackFocusRef }: { workspaceId: string; agentRef?: AgentConfigurationReference; nested?: boolean; applyLabel: string; fallbackFocusRef?: RefObject<HTMLElement | null>; onClose: () => void; onApply: (asset: MarketplaceAsset, version: string, key: string) => Promise<unknown> }) {
  const { t, formatError } = useI18n();
  const [target, setTarget] = useState<Target>(() => agentRef ? { kind: "asset", id: agentRef.assetId } : { kind: "create" });
  const [editing, setEditing] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const attempts = useRef(new Map<string, string>());
  const asset = useQuery({ queryKey: ["marketplace-asset", target.kind === "asset" ? target.id : ""], queryFn: () => getMarketplaceAsset(target.kind === "asset" ? target.id : ""), enabled: target.kind === "asset", retry: false });
  const identity = useCurrentIdentity();
  const owned = asset.data && canMaintainAgentAsset(identity.data, asset.data);
  const source = asset.data && managedAgentAssetContent(asset.data);
  const snapshot = asset.data?.releases.find(release => release.version === asset.data?.latestVersion);
  const role = readFusionManagedRole(snapshot?.content);
  const currentSaved = snapshot && (!asset.data?.draft || hashKey([asset.data.draft.content]) === hashKey([snapshot.content]));
  const candidate = currentSaved && role?.defaultModel && role.capabilityRefs.every(ref => ref.assetId) ? snapshot : undefined;
  async function apply() {
    if (!candidate || !asset.data || busy) return;
    const selection = JSON.stringify([asset.data.id, candidate.id, candidate.version, candidate.digest]);
    if (!attempts.current.has(selection)) attempts.current.set(selection, createRequestId());
    setBusy(true); setError(null);
    try { await onApply(asset.data, candidate.version, attempts.current.get(selection)!); onClose(); }
    catch (failure) { setError(failure); }
    finally { setBusy(false); }
  }
  return <Dialog open title={t(agentRef ? "automation.hub.configure" : "automation.hub.create")} layer={nested ? "nested" : "default"} className="w-[min(60rem,calc(100vw-2rem))]" fallbackFocusRef={fallbackFocusRef} busy={busy} closeDisabled={busy} onClose={onClose}
    footer={target.kind === "asset" ? <><Button variant="ghost" disabled={busy} onClick={onClose}>{t("agents.action.close")}</Button>{owned && !editing && <Button disabled={!candidate || busy} onClick={() => void apply()}>{applyLabel}</Button>}</> : undefined}>
    {target.kind === "create" ? <AgentCreateForm workspaceId={workspaceId} initialRole={target.role} onBusyChange={setBusy} onCancel={onClose} onCreated={created => { setTarget({ kind: "asset", id: created.id }); setEditing(true); }} /> :
      <QueryState query={identity} isEmpty={!identity.data} empty={{ title: t("template.lifecycle.agentUnavailable") }}><QueryState query={asset} isEmpty={!asset.data} empty={{ title: t("template.lifecycle.agentUnavailable") }}>
        {asset.data && <div className="grid min-w-0 gap-5">
          <p className="text-xs text-muted-foreground">{t("template.lifecycle.agentConfigurationHint")}</p>
          {owned ? editing ? <AgentInlineEditor key={`${asset.data.id}:${asset.data.revision}`} asset={asset.data} workspaceId={workspaceId} onBusyChange={setBusy} onCancel={() => setEditing(false)} onSaved={() => { setEditing(false); setError(null); }} /> : <>
            <p className="text-sm font-medium">{asset.data.displayName}</p>
            <Button className="justify-self-start" variant="outline" disabled={busy || error != null} onClick={() => { setError(null); setEditing(true); }}>{t("template.lifecycle.edit")}</Button>
            <p role="status" className="text-xs text-muted-foreground">{t(candidate ? "template.lifecycle.agentConfigurationReady" : "template.lifecycle.agentConfigurationRequired")}</p>
          </> : <><p className="whitespace-pre-wrap break-words text-xs">{source?.instructions}</p><p className="text-xs text-muted-foreground">{t("template.lifecycle.agentCopyHint")}</p><Button className="justify-self-start" disabled={!source} onClick={() => { setTarget({ kind: "create", role: { ...source!, displayName: asset.data!.displayName } }); setEditing(true); }}>{t("automation.hub.copy")}</Button></>}
          {error != null && <p role="alert" className="text-xs text-destructive">{t("template.lifecycle.agentApplyFailed")} {formatError(error)}</p>}
        </div>}
      </QueryState></QueryState>}
  </Dialog>;
}
