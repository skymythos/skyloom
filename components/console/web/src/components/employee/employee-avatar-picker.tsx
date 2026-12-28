import { useEffect, useRef, useState, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { colleagueQueryKey, type ColleagueApi, type ColleagueScope, type Employee } from "../../store/colleague-store";
import { createRequestId } from "../../lib/request-id";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { SaveButton } from "../ui/save-button";
import { useI18n } from "../use-i18n";
import { employeeAvatarPreset } from "./employee-avatar";
import { EmployeeAvatarStudio } from "./avatar/studio";

/** 选择只更新草稿，确认后由服务端校验所有权和版本并保存。 */
export function EmployeeAvatarPicker({
  employee,
  scope,
  api,
  open: controlledOpen,
  onOpenChange,
  fallbackFocusRef,
}: {
  employee: Employee;
  scope: ColleagueScope;
  api: ColleagueApi;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  fallbackFocusRef?: RefObject<HTMLElement | null>;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [localOpen, setLocalOpen] = useState(false);
  const open = controlledOpen ?? localOpen;
  const setOpen = (value: boolean) => {
    setLocalOpen(value);
    onOpenChange?.(value);
  };
  const wasOpen = useRef(false);
  const [preset, setPreset] = useState(employeeAvatarPreset(employee));
  const [revision, setRevision] = useState(employee.revision);
  const requestKeys = useRef(new Map<string, string>());
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: async () => {
      const payload = `${employee.id}:${revision}:${preset}`;
      const idempotencyKey = requestKeys.current.get(payload) ?? createRequestId();
      requestKeys.current.set(payload, idempotencyKey);
      await api.setAvatar!({ employeeId: employee.id, expectedRevision: revision, avatarPreset: preset, idempotencyKey });
    },
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: colleagueQueryKey(scope) }),
        client.invalidateQueries({ queryKey: ["marketplace-assets"] }),
        ...(employee.shareAssetId ? [client.invalidateQueries({ queryKey: ["marketplace-asset", employee.shareAssetId] })] : []),
      ]);
      setOpen(false);
    },
  });

  useEffect(() => {
    if (controlledOpen && !wasOpen.current) {
      setPreset(employeeAvatarPreset(employee));
      setRevision(employee.revision);
      save.reset();
    }
    wasOpen.current = Boolean(controlledOpen);
  }, [controlledOpen, employee, save]);

  if (employee.kind === "root" || employee.canTrain !== true || !api.setAvatar) return null;
  return (
    <>
      {controlledOpen === undefined && (
        <Button
          variant="outline"
          size="sm"
          onClick={() => {
            setPreset(employeeAvatarPreset(employee));
            setRevision(employee.revision);
            save.reset();
            setOpen(true);
          }}
        >
          {t("employee.platform.avatar")}
        </Button>
      )}
      <Dialog
        fallbackFocusRef={fallbackFocusRef}
        open={open}
        title={t("employee.platform.avatar")}
        onClose={() => setOpen(false)}
        closeDisabled={save.isPending}
        busy={save.isPending}
        footer={
          <>
            <Button variant="outline" disabled={save.isPending} onClick={() => setOpen(false)}>
              {t("employee.platform.avatarCancel")}
            </Button>
            <SaveButton type="button" pending={save.isPending} pendingLabel={t("employee.platform.avatarSaving")} onClick={() => save.mutate()}>
              {t("employee.platform.avatarSave")}
            </SaveButton>
          </>
        }
      >
        <p className="mb-3 text-xs text-muted-foreground">{t("employee.platform.avatarDescription")}</p>
        <EmployeeAvatarStudio
          value={preset}
          employeeName={employee.name}
          disabled={save.isPending}
          onChange={(next) => {
            setPreset(next);
            save.reset();
          }}
        />
        {save.isError && (
          <p role="alert" className="mt-3 text-xs text-destructive">
            {t("employee.platform.avatarFailed")}
          </p>
        )}
      </Dialog>
    </>
  );
}
