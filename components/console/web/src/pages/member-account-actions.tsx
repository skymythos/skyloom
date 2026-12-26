import { useI18n } from "../components/use-i18n";
import { useEffect, useState, type RefObject } from "react";
import { useIsMutating, useMutation, useQueryClient } from "@tanstack/react-query";
import { Ban, CheckCircle2, Trash2 } from "lucide-react";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { TableActionButton, TableActions } from "../components/ui/table";
import { deletePlatformUser, setPlatformUserStatus } from "../lib/http-api";
import type { PlatformUser } from "../lib/types";
import type { WorkspaceAccess } from "../lib/workspace-access";
import type { MemberEntry } from "./member-details-drawer";

type AccountAction = "disable" | "enable" | "delete";

// 列表与详情复用账户动作，Workspace 移除保持独立；权限仍由服务端最终校验。
export function MemberAccountActions({ entry, currentUserId, onRefresh, onDeleted, layout = "list", disabled = false, onBusyChange, fallbackFocusRef }: {
  entry: MemberEntry;
  currentUserId: string;
  onRefresh: () => Promise<void>;
  onDeleted: () => void;
  layout?: "list" | "detail";
  disabled?: boolean;
  onBusyChange?: (value: boolean) => void;
  fallbackFocusRef?: RefObject<HTMLButtonElement | null>;
}) { const { t, formatError } = useI18n();
  const queryClient = useQueryClient();
  const [confirmation, setConfirmation] = useState<Exclude<AccountAction, "enable"> | null>(null);
  const [feedback, setFeedback] = useState("");
  const mutationKey = ["member-account", entry.userId];
  const changing = useIsMutating({ mutationKey }) > 0;
  const mutation = useMutation({
    mutationKey,
    mutationFn: (action: AccountAction) => action === "delete"
      ? deletePlatformUser(entry.userId)
      : setPlatformUserStatus(entry.userId, action === "enable" ? "active" : "suspended"),
    onSuccess: async (_, action) => {
      // 写入已确认成功的结果，避免刷新失败时继续显示已删除账户或旧状态。
      await Promise.all([
        queryClient.cancelQueries({ queryKey: ["admin", "platform-users"] }),
        queryClient.cancelQueries({ queryKey: ["workspace-access"] }),
      ]);
      setConfirmation(null);
      if (action === "delete") onDeleted();
      const updateUsers = <T extends { userId: string; status: PlatformUser["status"] }>(users: T[]): T[] => action === "delete"
        ? users.filter((user) => user.userId !== entry.userId)
        : users.map((user) => user.userId === entry.userId ? { ...user, status: action === "enable" ? "active" : "suspended" } : user);
      queryClient.setQueryData<PlatformUser[]>(["admin", "platform-users"], (users) => users && updateUsers(users));
      queryClient.setQueriesData<WorkspaceAccess>({ queryKey: ["workspace-access"] }, (access) => access && { ...access, members: updateUsers(access.members) });
      setFeedback(action === "enable" ? t("settings.memberAccountActions.accountEnabled") : action === "disable" ? t("settings.memberAccountActions.accountDisabled") : t("settings.memberAccountActions.accountDeleted"));
      await onRefresh();
    },
  });
  const busy = mutation.isPending || confirmation !== null;
  useEffect(() => { onBusyChange?.(busy); }, [busy, onBusyChange]);
  useEffect(() => () => onBusyChange?.(false), [onBusyChange]);
  const self = entry.userId === currentUserId;
  const locked = disabled || changing || self;
  const active = entry.status === "active";
  const begin = (action: AccountAction) => {
    if (locked) return;
    mutation.reset();
    setFeedback("");
    if (action === "enable") mutation.mutate(action);
    else setConfirmation(action);
  };
  const Wrapper = layout === "detail" ? "footer" : "div";
  return <Wrapper className={layout === "detail" ? "shrink-0 border-t border-border-soft px-5 py-4" : "min-w-0"} onClick={(event) => event.stopPropagation()}>
    {layout === "detail" ? <div className="flex flex-wrap items-center justify-between gap-3">
      <Button variant="outline" disabled={locked} onClick={() => begin(active ? "disable" : "enable")}>{active ? <Ban size={15} /> : <CheckCircle2 size={15} />}{active ? t("settings.memberAccountActions.disableAccount") : t("settings.memberAccountActions.enableAccount")}</Button>
      <Button variant="outline" disabled={locked} onClick={() => begin("delete")}><Trash2 size={15} />{t("settings.memberAccountActions.deleteAccount")}</Button>
    </div> : <TableActions>
      <TableActionButton disabled={locked} aria-label={`${active ? t("settings.memberAccountActions.disable") : t("settings.memberAccountActions.enable")} ${entry.email}`} onClick={() => begin(active ? "disable" : "enable")}>{active ? <Ban aria-hidden="true" /> : <CheckCircle2 aria-hidden="true" />}{active ? t("settings.memberAccountActions.disable") : t("settings.memberAccountActions.enable")}</TableActionButton>
      <TableActionButton variant="destructive-ghost" disabled={locked} aria-label={t("settings.memberAccountActions.delete", { value0: entry.email })} onClick={() => begin("delete")}><Trash2 aria-hidden="true" />{t("settings.memberAccountActions.deleteText")}</TableActionButton>
    </TableActions>}
    {layout === "detail" && self && <p className="mt-2 text-xs text-muted-foreground">{t("settings.memberAccountActions.youCannotDisableOrDeleteTheSignedInAccount")}</p>}
    {feedback && <span role="status" className="sr-only">{feedback}</span>}
    {mutation.isError && !confirmation && <p role="alert" className="break-words text-xs text-destructive">{formatError(mutation.error)}</p>}
    <Dialog fallbackFocusRef={fallbackFocusRef} open={confirmation !== null} layer={layout === "detail" ? "nested" : "default"} title={confirmation === "delete" ? t("settings.memberAccountActions.deleteAccount") : t("settings.memberAccountActions.disableAccount")} closeDisabled={mutation.isPending} busy={mutation.isPending} onClose={() => setConfirmation(null)} footer={<>
      <Button variant="outline" disabled={mutation.isPending} onClick={() => setConfirmation(null)}>{t("settings.memberAccountActions.cancel")}</Button>
      <Button variant="outline" disabled={locked} onClick={() => { if (confirmation && !locked) mutation.mutate(confirmation); }}>{mutation.isPending ? t("settings.memberAccountActions.processing") : confirmation === "delete" ? t("settings.memberAccountActions.confirmDeletion") : t("settings.memberAccountActions.confirmDisabling")}</Button>
    </>}>
      <div className="grid gap-4">
        <p className="text-sm leading-6 text-muted-foreground">{confirmation === "delete" ? t("settings.memberAccountActions.deleteTheAccountAndRevokeAccessToAllWorkspaces") : t("settings.memberAccountActions.disablingBlocksLoginAndAccessToAllWorkspacesAccount")}</p>
        <div className="break-all text-sm"><strong>{entry.displayName}</strong><p className="mt-1 text-muted-foreground">{entry.email}</p></div>
        {mutation.isError && <p role="alert" className="text-sm text-destructive">{formatError(mutation.error)}</p>}
      </div>
    </Dialog>
  </Wrapper>;
}
