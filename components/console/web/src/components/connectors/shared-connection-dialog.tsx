import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2 } from "lucide-react";
import { PageFormField } from "../product/page";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Dialog } from "../ui/dialog";
import { Input } from "../ui/input";
import { SaveButton } from "../ui/save-button";
import { useI18n } from "../use-i18n";
import { saveEnvironmentVariable, type EnvironmentVariable } from "../../lib/environment-config-api";
import { discoverMCPTools, MCPAssetError, mcpAssetErrorMessage } from "../../lib/mcp-assets-api";
import { createRequestId } from "../../lib/request-id";

export interface SharedConnectionItem {
  id: string;
  kind: "mcp" | "skill" | "custom";
  name: string;
  assetId?: string;
  version?: string;
  keys: string[];
}

export interface SharedConnectionEmployeeOption {
  id: string;
  name: string;
  responsibility: string;
}

const KEY_PATTERN = /^[A-Z_][A-Z0-9_]{0,127}$/;

export function SharedConnectionDialog({
  workspaceId,
  environmentId,
  item,
  variableMap,
  employees,
  focusEmployeeId,
  onClose,
}: {
  workspaceId: string;
  environmentId: string;
  item: SharedConnectionItem | null;
  variableMap: Map<string, EnvironmentVariable>;
  employees: SharedConnectionEmployeeOption[];
  focusEmployeeId: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const [customKey, setCustomKey] = useState("");
  const targetKeys = item ? item.keys : customKey.trim() ? [customKey.trim()] : [];

  const [values, setValues] = useState<Record<string, string>>({});
  const [selectedEmployees, setSelectedEmployees] = useState<string[]>(() => {
    if (!item) return focusEmployeeId ? [focusEmployeeId] : [];
    const existingVars = item.keys.map((k) => variableMap.get(k)).filter((v): v is EnvironmentVariable => Boolean(v));
    const hasAllowlist = existingVars.some((v) => v.employeeAllowlistSet);
    const current = hasAllowlist
      ? [...new Set(existingVars.flatMap((v) => v.allowedEmployeeIds ?? []))]
      : employees.map((e) => e.id);
    if (focusEmployeeId && !existingVars.some((v) => v.configured) && !current.includes(focusEmployeeId)) {
      return [...current, focusEmployeeId];
    }
    if (!hasAllowlist && !existingVars.some((v) => v.configured)) {
      return focusEmployeeId ? [focusEmployeeId] : [];
    }
    return current;
  });
  const [testStatus, setTestStatus] = useState<{ ok: boolean; text: string } | null>(null);

  const toggleEmployee = (id: string) => {
    setSelectedEmployees((prev) => (prev.includes(id) ? prev.filter((entry) => entry !== id) : [...prev, id]));
  };

  const keysValid = item
    ? item.keys.every((k) => Boolean(variableMap.get(k)?.configured || values[k]?.trim()))
    : KEY_PATTERN.test(customKey.trim()) && Boolean(values[customKey.trim()]?.trim());

  const save = useMutation({
    mutationFn: async () => {
      const keysToSave = item ? item.keys : [customKey.trim()];
      for (const key of keysToSave) {
        const existing = variableMap.get(key);
        const rawVal = values[key]?.trim();
        await saveEnvironmentVariable({
          environmentId,
          key,
          binding: rawVal ? { kind: "literal", value: rawVal, secret: true } : { kind: "literal", secret: true },
          secret: true,
          allowedHosts: existing?.allowedHosts,
          allowedEmployeeIds: selectedEmployees,
          expectedRevision: existing?.revision ?? 0,
        });
      }
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["workspace-shared-variables", workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["mcp-binding-tools"] });
      onClose();
    },
  });

  const testConn = useMutation({
    mutationFn: async () => {
      if (!item?.assetId || !item.version) return 0;
      if (Object.values(values).some((v) => v.trim())) {
        await save.mutateAsync();
      }
      const res = await discoverMCPTools(
        t,
        {
          assetId: item.assetId,
          version: item.version,
          workspaceId,
          environmentId,
          credentialMode: "workspace",
          ...(selectedEmployees[0] ? { employeeId: selectedEmployees[0] } : {}),
        },
        createRequestId(),
      );
      return res.tools.length;
    },
    onSuccess: (count) => {
      setTestStatus({ ok: true, text: t("connectors.shared.testOk", { count }) });
    },
    onError: (err) => {
      const text =
        err instanceof MCPAssetError
          ? mcpAssetErrorMessage(t, err.code, err.details, { credentialMode: "workspace" })
          : t("connectors.shared.saveFailed");
      setTestStatus({ ok: false, text });
    },
  });

  return (
    <Dialog
      open
      title={item ? item.name : t("connectors.shared.dialogTitleNew")}
      onClose={onClose}
      busy={save.isPending}
      footer={
        <div className="flex w-full items-center justify-between gap-2">
          <div>
            {item?.kind === "mcp" && item.assetId && (
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={!keysValid || testConn.isPending || save.isPending}
                onClick={() => testConn.mutate()}
              >
                {t(testConn.isPending ? "connectors.shared.testing" : "connectors.shared.testConnection")}
              </Button>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button type="button" variant="ghost" onClick={onClose}>
              {t("workspaceSettings.cancel")}
            </Button>
            <SaveButton type="button" pending={save.isPending} disabled={!keysValid} onClick={() => save.mutate()} />
          </div>
        </div>
      }
    >
      <div className="grid gap-4">
        {!item && (
          <PageFormField label={t("connectors.shared.dialogKeyName")} htmlFor="shared-custom-key">
            <Input
              id="shared-custom-key"
              value={customKey}
              placeholder={t("connectors.shared.dialogKeyPlaceholder")}
              onChange={(e) => setCustomKey(e.target.value.toUpperCase())}
            />
          </PageFormField>
        )}

        {(item ? item.keys : [customKey.trim() || "KEY"]).map((key) => {
          const saved = variableMap.get(key)?.configured;
          return (
            <PageFormField key={key} label={key} htmlFor={`shared-secret-${key}`}>
              <Input
                id={`shared-secret-${key}`}
                type="password"
                autoComplete="new-password"
                disabled={!item && !KEY_PATTERN.test(customKey.trim())}
                value={values[key] ?? ""}
                placeholder={t(saved ? "connectors.shared.dialogValuePlaceholderSaved" : "connectors.shared.dialogValuePlaceholderNew")}
                onChange={(e) => {
                  setValues((prev) => ({ ...prev, [key]: e.target.value }));
                  setTestStatus(null);
                }}
              />
            </PageFormField>
          );
        })}

        <div className="grid gap-2">
          <span className="text-xs font-medium text-foreground">{t("connectors.shared.dialogEmployeesLabel")}</span>
          {!employees.length ? (
            <p className="text-xs text-muted-foreground">{t("connectors.shared.dialogNoEmployees")}</p>
          ) : (
            <div className="grid max-h-52 gap-1.5 overflow-y-auto rounded-lg border border-border p-2">
              {employees.map((emp) => {
                const checked = selectedEmployees.includes(emp.id);
                return (
                  <div
                    key={emp.id}
                    className="flex items-start gap-2.5 rounded-md px-2 py-1.5 hover:bg-surface-subtle"
                  >
                    <Checkbox
                      id={`emp-allow-${emp.id}`}
                      checked={checked}
                      aria-label={emp.name}
                      onCheckedChange={() => toggleEmployee(emp.id)}
                    />
                    <div className="min-w-0 flex-1">
                      <span className="block truncate text-xs font-medium text-foreground">@{emp.name}</span>
                      {emp.responsibility && (
                        <span className="block truncate text-2xs text-muted-foreground">{emp.responsibility}</span>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>

        {testStatus && (
          <p role="status" className={`flex items-center gap-1.5 text-xs ${testStatus.ok ? "text-success" : "text-warning"}`}>
            {testStatus.ok && <CheckCircle2 className="size-3.5 shrink-0" aria-hidden="true" />}
            {testStatus.text}
          </p>
        )}
        {save.isError && (
          <p role="alert" className="text-xs text-destructive">
            {t("connectors.shared.saveFailed")}
          </p>
        )}
        {targetKeys.length === 0 && !item && null}
      </div>
    </Dialog>
  );
}
