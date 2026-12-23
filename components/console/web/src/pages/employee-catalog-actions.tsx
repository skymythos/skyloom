import { useRef, useState, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { ArrowRight, Plus } from "lucide-react";
import { HireEmployeeDialog } from "../components/employee/hire-employee-dialog";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";
import { useClientDraftScope } from "../lib/client-draft-scope";
import { colleagueApi } from "../lib/colleague-api";
import { colleagueQueryKey, type Employee } from "../store/colleague-store";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { AgentAssetManagement } from "./agent-asset-management";
import { readFusionManagedRole } from "./fusion-managed-role";

type CatalogActionsProps = { asset: MarketplaceAsset; identity?: AuthIdentity; workspaceId: string; fallbackFocusRef: RefObject<HTMLElement | null>; employee?: Employee; checkingHires?: boolean };

export function EmployeeCatalogActions({ asset, identity, workspaceId, fallbackFocusRef, employee, checkingHires }: CatalogActionsProps) {
  const { t } = useI18n();
  const client = useQueryClient();
  const access = useClientDraftScope(workspaceId);
  const [isCurrent] = useState(() => access.capture());
  const triggerRef = useRef<HTMLElement>(null);
  const [hiring, setHiring] = useState(false);
  const hired = employee;
  const release = asset.releases.find(value => value.version === asset.latestVersion);
  const role = readFusionManagedRole(release?.content);
  const ownerId = identity?.userId;
  const scope = { ownerId: ownerId ?? "", workspaceId };
  function onHired(result: { employee: Employee }) {
    if (!isCurrent()) return;
    client.setQueryData<Employee[]>(colleagueQueryKey(scope, "market-hires"), current => [...(current ?? []).filter(item => item.id !== result.employee.id), result.employee]);
    setHiring(false);
    void client.invalidateQueries({ queryKey: colleagueQueryKey(scope) });
  }
  return <div className="flex flex-wrap items-center justify-end gap-2">
    {hired ? <Button variant="outline" size="sm" asChild><Link ref={node => { triggerRef.current = node; }} to={`/w/${encodeURIComponent(workspaceId)}/my-ai?${new URLSearchParams({ section: "employees", employee: hired.id, tab: "overview" })}`}>{t("employee.catalog.open")}<ArrowRight className="size-3.5" aria-hidden="true" /></Link></Button>
      : <Button ref={node => { triggerRef.current = node; }} variant="outline" size="sm" disabled={checkingHires || !ownerId || !role || !release} title={!ownerId ? t("employee.catalog.identityRequired") : !role || !release ? t("employee.catalog.definitionUnavailable") : undefined} className="enabled:text-console-action" onClick={() => setHiring(true)}><Plus className="size-3.5" aria-hidden="true" />{t("employee.catalog.hire")}</Button>}
    <AgentAssetManagement asset={asset} identity={identity} workspaceId={workspaceId} compact inline fallbackFocusRef={fallbackFocusRef} onSaved={() => {}} />
    {hiring && ownerId && release && role && <HireEmployeeDialog scope={scope} api={colleagueApi} feedback={{ success: ({ employee }: { employee: Employee }) => isCurrent() ? t("employee.catalog.hiredNotice", { name: employee.name }) : "" }} fallbackFocusRef={triggerRef} role={{ assetId: asset.id, displayName: role.displayName || asset.displayName || role.name }} onClose={() => setHiring(false)} onHired={onHired} />}
  </div>;
}
