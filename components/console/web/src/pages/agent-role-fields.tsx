import { useId, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { roleTagFailureMessage, validateRoleTagLabel } from "../components/employee/agent-role-tags-dialog";
import { Button } from "../components/ui/button";
import { MultiSelect } from "../components/ui/multi-select";
import { useI18n } from "../components/use-i18n";
import { canManageAgentRoleTags } from "../lib/access";
import {
  agentRoleTagsQueryKey,
  createAgentRoleTag,
  localizeAgentRoleTag,
  useAgentRoleTags,
  type AgentRoleTag,
} from "../lib/agent-role-tags-api";
import type { AgentRoleID } from "../lib/agent-roles";
import { useCurrentIdentity } from "../lib/auth-api";
import { useSettingsMutation } from "../lib/settings-mutation";

/** 创建与编辑共享公开角色标签目录；管理员可原位新建标签，保存时自动清理已失效标签。 */
export function AgentRoleFields({
  value,
  onChange,
  workspaceId,
}: {
  value: AgentRoleID[];
  onChange: (value: AgentRoleID[]) => void;
  workspaceId?: string;
}) {
  const { t } = useI18n();
  const descriptionId = useId();
  const queryClient = useQueryClient();
  const [inlineError, setInlineError] = useState<string | null>(null);

  const identity = useCurrentIdentity();
  const roleTags = useAgentRoleTags();
  const canManage = canManageAgentRoleTags(identity.isError ? undefined : identity.data, workspaceId);

  const options = useMemo(
    () => (roleTags.data ?? []).map((tag) => ({ value: tag.id, label: localizeAgentRoleTag(tag, t) })),
    [roleTags.data, t],
  );
  const activeIds = useMemo(() => new Set(options.map((item) => item.value)), [options]);
  const effectiveValue = roleTags.isSuccess ? value.filter((id) => activeIds.has(id)) : value;

  const createMutation = useSettingsMutation({
    meta: {
      feedback: {
        error: "inline",
        success: ((created: AgentRoleTag) =>
          t("employee.roleTags.createdToast", { name: localizeAgentRoleTag(created, t) })) as never,
      },
    },
    mutationFn: (label: string) => createAgentRoleTag({ workspaceId, label }),
    onSuccess: (created) => {
      setInlineError(null);
      queryClient.setQueryData<AgentRoleTag[]>(agentRoleTagsQueryKey, (prev) =>
        prev ? [...prev, created] : [created],
      );
      void queryClient.invalidateQueries({ queryKey: agentRoleTagsQueryKey });
      const next = [...effectiveValue.filter((id) => id !== created.id), created.id];
      onChange(next);
    },
    onError: (error) => {
      setInlineError(roleTagFailureMessage(error, t));
    },
  });

  function handleInlineCreate(rawQuery: string) {
    const checked = validateRoleTagLabel(rawQuery, t);
    if (checked.error || !checked.label) {
      setInlineError(checked.error ?? t("employee.roleTags.errorEmpty"));
      return;
    }
    setInlineError(null);
    createMutation.mutate(checked.label);
  }

  return (
    <fieldset className="grid gap-2" aria-describedby={descriptionId}>
      <legend className="text-xs font-medium">{t("catalog.fusionManagedRoleForm.collaborationRoles")}</legend>
      <p id={descriptionId} className="text-xs leading-5 text-muted-foreground">
        {t("resourceLifecycle.collaborationRoles")}
      </p>
      <MultiSelect
        label={t("catalog.fusionManagedRoleForm.collaborationRoles")}
        placeholder={t("catalog.fusionManagedRoleForm.collaborationRoles")}
        options={options}
        value={effectiveValue}
        onValueChange={(next) =>
          onChange(roleTags.isSuccess ? next.filter((id) => activeIds.has(id)) : next)
        }
        searchable
        display="tags"
        footer={(query) => {
          const candidate = query.trim();
          const duplicate = options.some((opt) => opt.label.toLowerCase() === candidate.toLowerCase());
          if (!canManage || !candidate || duplicate) {
            return inlineError ? <p role="alert" className="px-2 text-xs text-destructive">{inlineError}</p> : null;
          }
          return (
            <div className="grid gap-1 border-t border-border pt-2">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="justify-start gap-1.5 text-console-action"
                disabled={createMutation.isPending}
                onClick={() => handleInlineCreate(candidate)}
              >
                <Plus className="size-3.5 shrink-0" aria-hidden="true" />
                <span className="truncate">{t("employee.roleTags.createInline", { name: candidate })}</span>
              </Button>
              {inlineError && <p role="alert" className="px-2 text-xs text-destructive">{inlineError}</p>}
            </div>
          );
        }}
      />
      {roleTags.isLoading && (
        <p role="status" className="text-xs text-muted-foreground">{t("employee.roleTags.loading")}</p>
      )}
      {roleTags.isError && (
        <div role="alert" className="flex items-center gap-2 text-xs text-destructive">
          <span>{t("employee.roleTags.loadFailed")}</span>
          <Button type="button" variant="link" size="inline" onClick={() => void roleTags.refetch()}>
            {t("employee.roleTags.retry")}
          </Button>
        </div>
      )}
    </fieldset>
  );
}
