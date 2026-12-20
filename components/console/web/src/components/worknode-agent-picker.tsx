import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { colleagueApi } from "../lib/colleague-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { useI18n } from "./use-i18n";
import { CatalogPagination } from "./catalog-pagination";
import { PageState } from "./product/page";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { RadioGroup, RadioGroupItem } from "./ui/radio-group";
import { cn } from "../lib/utils";

/** 只选择本人已雇佣的长期员工；Market 不再充当可绕过 Employee 的执行来源。 */
export function WorkNodeAgentPicker({
  workspaceId,
  current,
  onClose,
  onAssign,
}: {
  workspaceId: string;
  current?: string;
  onClose: () => void;
  onAssign: (id: string) => void;
}) {
  const { t } = useI18n();
  const [page, setPage] = useState(1);
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState(current ?? "");
  const identity = useCurrentIdentity();
  const ownerId = identity.data?.userId ?? "";
  const employees = useQuery({
    queryKey: ["worknode-employees", ownerId, workspaceId, page],
    queryFn: ({ signal }) => colleagueApi.list({ ownerId, workspaceId, page, size: 20, kind: "professional" }, signal),
    enabled: !!ownerId,
    retry: false,
  });
  const visible = (employees.data?.items ?? []).filter(
    (item) =>
      item.kind === "specialist" &&
      item.ownerUserId === ownerId &&
      item.lifecycle === "active" &&
      `${item.name} ${item.responsibility}`.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase()),
  );
  const chosen = visible.find((item) => item.id === selected && !!item.configuration);
  return (
    <Dialog
      open
      title={t("workflow.agent.pick")}
      onClose={onClose}
      footer={
        <>
          <Button type="button" variant="outline" onClick={onClose}>
            {t("workflow.agent.cancel")}
          </Button>
          <Button type="button" disabled={!chosen} onClick={() => chosen && onAssign(chosen.id)}>
            {t("workflow.agent.assign")}
          </Button>
        </>
      }
    >
      <div className="grid min-w-0 gap-4">
        <Input
          autoFocus
          aria-label={t("workflow.agent.search")}
          placeholder={t("workflow.agent.search")}
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            setSelected("");
          }}
        />
        {identity.isPending || employees.isPending ? (
          <PageState kind="loading" title={t("workflow.agent.loading")} />
        ) : identity.isError || employees.isError ? (
          <PageState
            kind="error"
            title={t("workflow.agent.loadFailure")}
            action={
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  void identity.refetch();
                  void employees.refetch();
                }}
              >
                {t("workflow.agent.retry")}
              </Button>
            }
          />
        ) : (
          <RadioGroup
            aria-label={t("workflow.agent.employee")}
            value={selected}
            onValueChange={setSelected}
            className="max-h-80 gap-2 overflow-y-auto"
          >
            {visible.map((item) => (
              <label
                key={item.id}
                className={cn(
                  "flex min-w-0 cursor-pointer items-start gap-3 rounded-lg border p-4",
                  selected === item.id ? "border-foreground bg-muted/40" : "border-border",
                )}
              >
                <RadioGroupItem value={item.id} aria-label={item.name} disabled={!item.configuration} />
                <span className="grid min-w-0 gap-1">
                  <strong className="text-xs">{item.name}</strong>
                  <span className="text-xs text-muted-foreground">{item.responsibility}</span>
                </span>
              </label>
            ))}
            {!visible.length && <PageState kind="empty" title={t("workflow.agent.empty")} />}
          </RadioGroup>
        )}
        {(employees.data?.total ?? 0) > 20 && (
          <CatalogPagination
            total={employees.data!.total}
            page={page}
            pageSize={20}
            onPageChange={(next) => {
              setPage(next);
              setSelected("");
            }}
            onPageSizeChange={() => {}}
          />
        )}
      </div>
    </Dialog>
  );
}
