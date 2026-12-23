import { useState } from "react";
import type { AutopilotPublishedAgentSummary } from "../../../api/generated/models";
import { usePublishedManagedAgents } from "../../../lib/autopilot/queries";
import type { ManagedAgentReference } from "../../../lib/fusion-agents/contract";
import { describeError } from "../../../lib/query-feedback";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { Input } from "../../ui/input";
import { RadioGroup, RadioGroupItem } from "../../ui/radio-group";
import { useI18n } from "../../use-i18n";
import { releaseReason } from "./managed-agent-releases";

export function sameManagedVersion(left: ManagedAgentReference | undefined, right: ManagedAgentReference) {
  return left?.agentId === right.agentId && left.version === right.version;
}

const versionKey = ({ agentId, version }: ManagedAgentReference) => JSON.stringify([agentId, version]);

export function PublishedManagedAgentPicker({ workspaceId, current, nested, onClose, onCreate, onSelect }: {
  workspaceId: string;
  current?: ManagedAgentReference;
  nested?: boolean;
  onClose: () => void;
  onCreate: () => void;
  onSelect: (version: AutopilotPublishedAgentSummary) => void;
}) {
  const { t } = useI18n();
  const query = usePublishedManagedAgents(workspaceId);
  const [search, setSearch] = useState("");
  const [selected, setSelected] = useState(current ? versionKey(current) : "");
  const catalog = query.data ?? [];
  const searchTerm = search.trim().toLowerCase();
  const items = catalog.filter((item) => `${item.name} ${item.agentId} v${item.version}`.toLowerCase().includes(searchTerm));
  const chosen = catalog.find((item) => versionKey(item) === selected);
  const existing = current && catalog.find((item) => sameManagedVersion(current, item));
  const replacing = Boolean(current && chosen && !sameManagedVersion(current, chosen));
  const label = (item: ManagedAgentReference & { name?: string }) => t("automation.managedAgent.versionLabel", { name: item.name || item.agentId, version: item.version });

  return (
    <Dialog open title={t("automation.managedAgent.find")} onClose={onClose} layer={nested ? "nested" : "default"}
      footer={<>
        <Button type="button" variant="outline" onClick={onCreate}>{t("automation.managedAgent.create")}</Button>
        <Button type="button" disabled={query.isError || !chosen || chosen.compatibility !== "available" || Boolean(current && sameManagedVersion(current, chosen))}
          onClick={() => { if (chosen?.compatibility === "available") onSelect(chosen); }}>
          {t(replacing ? "automation.managedAgent.upgrade" : "automation.managedAgent.bind")}
        </Button>
      </>}>
      <div className="grid gap-4">
        <Input aria-label={t("automation.managedAgent.search")} placeholder={t("automation.managedAgent.search")} value={search} onChange={(event) => setSearch(event.target.value)} />
        {query.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
        {query.isError && <div role="alert" className="flex items-center gap-2 text-xs text-destructive">
          {describeError(query.error, { t }).message}
          <Button type="button" size="sm" variant="outline" onClick={() => void query.refetch()}>{t("common.retry")}</Button>
        </div>}
        {query.isSuccess && !items.length && <p role="status" className="text-xs text-muted-foreground">{t("automation.managedAgent.empty")}</p>}
        <RadioGroup aria-label={t("automation.managedAgent.label")} value={selected} onValueChange={setSelected}>
          {items.map((item) => (
            <label key={versionKey(item)} className="flex items-start gap-3 rounded-lg border border-border p-3 text-sm">
              <RadioGroupItem value={versionKey(item)} disabled={item.compatibility !== "available" || query.isError} />
              <span className="min-w-0 break-words">
                {label(item)}
                {item.compatibility !== "available" && <span className="block text-xs text-muted-foreground">{(() => { const key = releaseReason(item); return key ? t(key) : t("automation.managedAgent.unavailable"); })()}</span>}
              </span>
            </label>
          ))}
        </RadioGroup>
        {replacing && current && chosen && (
          <p role="status" className="text-xs text-muted-foreground">
            {t("automation.managedAgent.upgradeDescription", { from: label(existing ?? current), to: label(chosen) })}
          </p>
        )}
      </div>
    </Dialog>
  );
}
