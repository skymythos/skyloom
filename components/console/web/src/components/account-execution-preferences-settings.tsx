import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useContext } from "react";
import {
  readChatExecutionPreferenceCatalog,
  type ChatExecutionPreferences,
  type ChatExecutionPreferencesUpdateRequest,
} from "../api/chat-execution-preferences";
import { ClientDraftScopeContext, useClientDraftScope } from "../lib/client-draft-scope";
import type { ModelRef } from "../lib/types";
import { chatModelKey, formatChatModelDisplayName, isSandboxSubscriptionGateway } from "./chat-model-picker";
import { PageFormField, PageFormGrid, PageSection, PageState } from "./product/page";
import { Button } from "./ui/button";
import { SelectControl, type SelectControlOption } from "./ui/select";
import { useI18n } from "./use-i18n";
import {
  PROJECT_MAIN_PREFERENCE_KEY,
  persistExecutionPreferencesSnapshot,
  useChatExecutionPreferences,
} from "./use-chat-execution-preferences";

const SYSTEM_DEFAULT_VALUE = "__system_default__";
const RUNTIME_NAMES: Record<string, string> = { pi: "Pi", codex: "Codex", claude: "Claude" };

export type ExecutionPreferenceOverrides = {
  defaultRuntimeId?: string | null;
  runtimeModels?: Record<string, ModelRef | null>;
};

function sameModelRef(left?: ModelRef, right?: ModelRef): boolean {
  if (!left && !right) return true;
  if (!left || !right) return false;
  return left.gatewayId === right.gatewayId && left.model === right.model;
}

function formatRuntimeName(runtimeId: string, runtimes?: Array<{ runtimeId: string; displayName?: string }>) {
  return RUNTIME_NAMES[runtimeId] ?? runtimes?.find(item => item.runtimeId === runtimeId)?.displayName ?? runtimeId;
}

function parseModelValue(raw: string): ModelRef | undefined {
  if (!raw || raw === SYSTEM_DEFAULT_VALUE) return undefined;
  try {
    const parsed = JSON.parse(raw);
    if (Array.isArray(parsed) && parsed.length === 2 && typeof parsed[0] === "string" && typeof parsed[1] === "string") {
      return { gatewayId: parsed[0], model: parsed[1] };
    }
  } catch {
    /* 忽略无效选项键。 */
  }
  return undefined;
}

function findModelName(models: Array<{ modelRef: ModelRef; displayName: string }> | undefined, ref?: ModelRef) {
  if (!ref) return undefined;
  return models?.find(item => chatModelKey(item.modelRef) === chatModelKey(ref))?.displayName ?? ref.model;
}

function resolveDefaultModelDisplay(
  catalog: { models: Array<{ modelRef: ModelRef; displayName: string }>; defaultModelRef?: ModelRef } | undefined,
  allowSubscription: boolean,
) {
  const defaultRef = catalog?.defaultModelRef;
  if (defaultRef && (allowSubscription || !isSandboxSubscriptionGateway(defaultRef.gatewayId))) {
    const matched = catalog?.models.find(item => chatModelKey(item.modelRef) === chatModelKey(defaultRef));
    if (matched) return matched.displayName;
  }
  const fallback = catalog?.models.find(item => allowSubscription || !isSandboxSubscriptionGateway(item.modelRef.gatewayId));
  return fallback?.displayName;
}

function buildModelSelectOptions(
  models: Array<{ modelRef: ModelRef; displayName: string }>,
  selected: ModelRef | undefined,
  defaultLabel: string,
  t: ReturnType<typeof useI18n>["t"],
): SelectControlOption[] {
  const options: SelectControlOption[] = [{ value: SYSTEM_DEFAULT_VALUE, label: defaultLabel }];
  for (const item of models) {
    options.push({
      value: chatModelKey(item.modelRef),
      label: formatChatModelDisplayName(item, t),
    });
  }
  if (selected && !models.some(item => chatModelKey(item.modelRef) === chatModelKey(selected))) {
    options.push({
      value: chatModelKey(selected),
      label: t("chat.roleAgentRuntimeSelect.notAvailable", { value1: selected.model }),
      disabled: true,
    });
  }
  return options;
}

function savedModelForSlot(
  preferences: ChatExecutionPreferences | undefined,
  slot: string,
  savedQuickRuntimeId: string,
  availableModels: Array<{ modelRef: ModelRef }>,
): ModelRef | undefined {
  const direct = preferences?.runtimeModels?.[slot];
  if (direct) return direct;
  if (slot !== PROJECT_MAIN_PREFERENCE_KEY && slot === savedQuickRuntimeId && preferences?.defaultModelRef) {
    const exists = availableModels.some(item => chatModelKey(item.modelRef) === chatModelKey(preferences.defaultModelRef!));
    if (exists) return preferences.defaultModelRef;
  }
  return undefined;
}

function resolveSlotModel(
  baseline: ModelRef | undefined,
  override: ModelRef | null | undefined,
): ModelRef | undefined {
  if (override === undefined) return baseline;
  return override ?? undefined;
}

/** 计算当前执行偏好草稿相对已保存基线的最小更新请求序列。 */
function buildExecutionPreferenceRequests(
  workspaceId: string,
  preferences: ChatExecutionPreferences | undefined,
  overrides: ExecutionPreferenceOverrides,
  savedQuickRuntimeId: string,
  quickModels: Array<{ modelRef: ModelRef }>,
): ChatExecutionPreferencesUpdateRequest[] {
  if (!workspaceId) return [];
  const savedRuntime = preferences?.defaultRuntimeId;
  const draftRuntime = overrides.defaultRuntimeId === undefined ? savedRuntime : (overrides.defaultRuntimeId ?? undefined);
  const runtimeChanged = draftRuntime !== savedRuntime;
  const runtimePatch = runtimeChanged
    ? (draftRuntime ? { defaultRuntimeId: draftRuntime } : { clearDefaultRuntime: true })
    : {};

  const modelRequests: ChatExecutionPreferencesUpdateRequest[] = [];
  for (const [slot, next] of Object.entries(overrides.runtimeModels ?? {})) {
    const baseline = savedModelForSlot(preferences, slot, savedQuickRuntimeId, quickModels);
    const target = next ?? undefined;
    if (sameModelRef(baseline, target)) continue;
    modelRequests.push(
      target
        ? { workspaceId, runtimeId: slot, modelRef: target }
        : { workspaceId, runtimeId: slot, clearRuntimeModel: true },
    );
  }

  if (modelRequests.length > 0) {
    modelRequests[0] = { ...modelRequests[0], ...runtimePatch };
    return modelRequests;
  }
  if (runtimeChanged) return [{ workspaceId, ...runtimePatch }];
  return [];
}

/** 管理当前工作区的默认 CLI 与模型偏好草稿查询、变更计算及保存快照同步。 */
export function useAccountExecutionPreferencesDraft(overrides: ExecutionPreferenceOverrides) {
  const queryClient = useQueryClient();
  const scopeContext = useContext(ClientDraftScopeContext);
  const { data: navigationWorkspace = "" } = useQuery<string>({
    queryKey: ["console", "navigation-workspace"],
    queryFn: () => "",
    enabled: false,
  });
  const workspaceId = (scopeContext?.workspaceId || navigationWorkspace).trim();
  const owner = useClientDraftScope(workspaceId);
  const enabled = Boolean(workspaceId && owner.isActive);

  const piCatalog = useQuery({
    queryKey: ["account-execution-preferences", workspaceId, owner.userId, "pi"],
    queryFn: () => readChatExecutionPreferenceCatalog(workspaceId, "pi"),
    enabled,
    retry: false,
  });

  const { preferences } = useChatExecutionPreferences(workspaceId, piCatalog.data?.executionPreferences);
  const runtimes = piCatalog.data?.runtimes ?? [];
  const fallbackRuntimeId = runtimes.some(item => item.runtimeId === "pi") ? "pi" : runtimes[0]?.runtimeId ?? "pi";
  const savedQuickRuntimeId = preferences?.defaultRuntimeId || fallbackRuntimeId;
  const draftDefaultRuntimeId = overrides.defaultRuntimeId === undefined
    ? preferences?.defaultRuntimeId
    : (overrides.defaultRuntimeId ?? undefined);
  const effectiveQuickRuntimeId = draftDefaultRuntimeId || fallbackRuntimeId;

  const quickRuntimeCatalog = useQuery({
    queryKey: ["account-execution-preferences", workspaceId, owner.userId, effectiveQuickRuntimeId],
    queryFn: () => readChatExecutionPreferenceCatalog(workspaceId, effectiveQuickRuntimeId),
    enabled: enabled && piCatalog.isSuccess && effectiveQuickRuntimeId !== "pi",
    retry: false,
  });

  const activeQuickCatalog = effectiveQuickRuntimeId === "pi" ? piCatalog.data : quickRuntimeCatalog.data;
  const quickModels = activeQuickCatalog?.availableModels.models ?? [];
  const pendingRequests = enabled
    ? buildExecutionPreferenceRequests(workspaceId, preferences, overrides, savedQuickRuntimeId, quickModels)
    : [];

  return {
    enabled,
    workspaceId,
    piCatalog,
    quickRuntimeCatalog,
    preferences,
    runtimes,
    fallbackRuntimeId,
    savedQuickRuntimeId,
    draftDefaultRuntimeId,
    effectiveQuickRuntimeId,
    activeQuickCatalog,
    quickModels,
    pendingRequests,
    dirty: pendingRequests.length > 0,
    applySaved: (saved: ChatExecutionPreferences) => persistExecutionPreferencesSnapshot(owner, queryClient, workspaceId, saved),
  };
}

type AccountExecutionPreferencesModel = ReturnType<typeof useAccountExecutionPreferencesDraft>;

type SettingsProps = {
  model: AccountExecutionPreferencesModel;
  overrides: ExecutionPreferenceOverrides;
  disabled?: boolean;
  onChange: (next: ExecutionPreferenceOverrides) => void;
};

export function AccountExecutionPreferencesSettings({ model, overrides, disabled = false, onChange }: SettingsProps) {
  const { t } = useI18n();
  if (!model.enabled) return null;

  const runtimeLoading = model.piCatalog.isPending;
  const runtimeFailed = model.piCatalog.isError;
  const quickModelLoading = runtimeLoading || (model.effectiveQuickRuntimeId !== "pi" && model.quickRuntimeCatalog.isPending);
  const quickModelFailed = runtimeFailed || (model.effectiveQuickRuntimeId !== "pi" && model.quickRuntimeCatalog.isError);

  const piModels = (model.piCatalog.data?.availableModels.models ?? []).filter(
    item => !isSandboxSubscriptionGateway(item.modelRef.gatewayId),
  );
  const selectedQuickRuntime = model.draftDefaultRuntimeId;
  const runtimeOptions: SelectControlOption[] = [
    {
      value: SYSTEM_DEFAULT_VALUE,
      label: t("account.executionPreferencesSystemDefaultNamed", {
        value1: formatRuntimeName(model.fallbackRuntimeId, model.runtimes),
      }),
    },
    ...model.runtimes.map(item => ({ value: item.runtimeId, label: formatRuntimeName(item.runtimeId, model.runtimes) })),
  ];
  if (selectedQuickRuntime && !model.runtimes.some(item => item.runtimeId === selectedQuickRuntime)) {
    runtimeOptions.push({
      value: selectedQuickRuntime,
      label: t("chat.roleAgentRuntimeSelect.notAvailable", { value1: selectedQuickRuntime }),
      disabled: true,
    });
  }

  const savedQuickModel = savedModelForSlot(
    model.preferences,
    model.effectiveQuickRuntimeId,
    model.savedQuickRuntimeId,
    model.quickModels,
  );
  const selectedQuickModel = resolveSlotModel(
    savedQuickModel,
    overrides.runtimeModels?.[model.effectiveQuickRuntimeId],
  );
  const quickDefaultModelName = resolveDefaultModelDisplay(model.activeQuickCatalog?.availableModels, true);
  const quickDefaultLabel = quickDefaultModelName
    ? t("account.executionPreferencesSystemDefaultNamed", { value1: quickDefaultModelName })
    : t("account.executionPreferencesSystemDefault");

  const savedProjectMainModel = model.preferences?.runtimeModels?.[PROJECT_MAIN_PREFERENCE_KEY];
  const selectedProjectMainModel = resolveSlotModel(
    savedProjectMainModel,
    overrides.runtimeModels?.[PROJECT_MAIN_PREFERENCE_KEY],
  );
  const projectMainDefaultName = resolveDefaultModelDisplay(model.piCatalog.data?.availableModels, false);
  const projectMainDefaultLabel = projectMainDefaultName
    ? t("account.executionPreferencesSystemDefaultNamed", { value1: projectMainDefaultName })
    : t("account.executionPreferencesSystemDefault");

  const setModelOverride = (slot: string, nextValue: string) => {
    const parsed = nextValue === SYSTEM_DEFAULT_VALUE ? null : parseModelValue(nextValue);
    if (parsed === undefined) return;
    onChange({
      ...overrides,
      runtimeModels: { ...(overrides.runtimeModels ?? {}), [slot]: parsed },
    });
  };

  const retryCatalog = () => {
    void model.piCatalog.refetch();
    if (model.effectiveQuickRuntimeId !== "pi") void model.quickRuntimeCatalog.refetch();
  };

  return (
    <PageSection
      title={t("account.executionPreferencesSection")}
      description={t("account.executionPreferencesDescription", { value1: model.workspaceId })}
    >
      {runtimeLoading && !model.piCatalog.data ? (
        <PageState kind="loading" title={t("account.executionPreferencesLoading")} />
      ) : runtimeFailed ? (
        <PageState
          kind="error"
          title={t("account.executionPreferencesLoadFailed")}
          action={<Button type="button" variant="outline" onClick={retryCatalog}>{t("common.retry")}</Button>}
        />
      ) : (
        <div className="grid min-w-0 gap-4">
          <PageFormGrid columns={2}>
            <PageFormField
              label={t("account.executionPreferencesQuickRuntime")}
              hint={t("account.executionPreferencesQuickRuntimeHint")}
            >
              <SelectControl
                ariaLabel={t("account.executionPreferencesQuickRuntime")}
                value={selectedQuickRuntime || SYSTEM_DEFAULT_VALUE}
                placeholder={t("account.executionPreferencesQuickRuntime")}
                options={runtimeOptions}
                disabled={disabled || runtimeLoading}
                onChange={(next) => onChange({
                  ...overrides,
                  defaultRuntimeId: next === SYSTEM_DEFAULT_VALUE ? null : next,
                })}
              />
            </PageFormField>
            <PageFormField
              label={t("account.executionPreferencesQuickModel")}
              hint={t("account.executionPreferencesQuickModelHint")}
            >
              <SelectControl
                ariaLabel={t("account.executionPreferencesQuickModel")}
                value={selectedQuickModel ? chatModelKey(selectedQuickModel) : SYSTEM_DEFAULT_VALUE}
                placeholder={quickModelLoading
                  ? t("account.executionPreferencesLoading")
                  : selectedQuickModel
                    ? findModelName(model.quickModels, selectedQuickModel) ?? selectedQuickModel.model
                    : quickDefaultLabel}
                options={buildModelSelectOptions(model.quickModels, selectedQuickModel, quickDefaultLabel, t)}
                disabled={disabled || quickModelLoading || quickModelFailed}
                onChange={(next) => setModelOverride(model.effectiveQuickRuntimeId, next)}
              />
              {quickModelFailed && (
                <div className="mt-2 flex items-center gap-2 text-xs text-destructive" role="alert">
                  <span>{t("account.executionPreferencesLoadFailed")}</span>
                  <Button type="button" variant="ghost" size="xs" onClick={retryCatalog}>{t("common.retry")}</Button>
                </div>
              )}
            </PageFormField>
            <PageFormField
              label={t("account.executionPreferencesProjectMainModel")}
              hint={t("account.executionPreferencesProjectMainModelHint")}
            >
              <SelectControl
                ariaLabel={t("account.executionPreferencesProjectMainModel")}
                value={selectedProjectMainModel ? chatModelKey(selectedProjectMainModel) : SYSTEM_DEFAULT_VALUE}
                placeholder={runtimeLoading
                  ? t("account.executionPreferencesLoading")
                  : selectedProjectMainModel
                    ? findModelName(piModels, selectedProjectMainModel) ?? selectedProjectMainModel.model
                    : projectMainDefaultLabel}
                options={buildModelSelectOptions(piModels, selectedProjectMainModel, projectMainDefaultLabel, t)}
                disabled={disabled || runtimeLoading}
                onChange={(next) => setModelOverride(PROJECT_MAIN_PREFERENCE_KEY, next)}
              />
            </PageFormField>
          </PageFormGrid>
        </div>
      )}
    </PageSection>
  );
}
