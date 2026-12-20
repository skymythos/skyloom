import { currentExecutionEnvironment, type ExecutionEnvironment } from "../lib/execution-environment";
import { useI18n } from "./use-i18n";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { listChatModels } from "../lib/http-api";
import { isPersonalProviderGateway } from "../lib/personal-provider-model";
import { useChatConfiguration } from "./use-chat-configuration";
import { PROJECT_MAIN_PREFERENCE_KEY, useChatExecutionPreferences } from "./use-chat-execution-preferences";
import { useChatModelSelection, validChatModel } from "./use-chat-model-selection";
import type { ChatAvailableModels, ChatConversationTurn, ChatConversationType, ModelRef } from "../lib/types";
import { Button } from "./ui/button";
import { ModelIcon } from "./model-icon";
import { ChatModelOptions } from "./chat-model-options";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "./ui/popover";
import { ChevronDown, Terminal } from "lucide-react";

const runtimeDisplayNames: Record<string, string> = {
  pi: "Pi",
  codex: "Codex",
  claude: "Claude",
  gemini: "Gemini",
  deepseek: "DeepSeek",
  qwen: "Qwen",
  agy: "AGY",
  opencode: "OpenCode",
};

export function formatRuntimeDisplayName(runtimeId?: string, displayName?: string): string {
  if (runtimeId && runtimeDisplayNames[runtimeId]) return runtimeDisplayNames[runtimeId];
  return displayName || runtimeId || "";
}

export function ChatRuntimeIcon({ runtimeId }: { runtimeId?: string }) {
  if (runtimeId === "pi") return <Terminal aria-hidden="true" className="size-3.5 shrink-0" data-slot="runtime-icon" />;
  const brand = runtimeId === "codex" ? "openai"
    : runtimeId === "claude" || runtimeId === "gemini" || runtimeId === "deepseek" || runtimeId === "qwen" || runtimeId === "grok"
      ? runtimeId : "generic";
  return <ModelIcon iconBrand={brand} />;
}

export function isSandboxSubscriptionGateway(gatewayId: string | undefined) {
  return gatewayId === "sandbox-subscription:qwen" || gatewayId === "sandbox-subscription:openai";
}

export function allowChatModel(gatewayId: string | undefined, purpose: "personal_skybot" | undefined, allowSandboxSubscription: boolean) {
  return (purpose === "personal_skybot" || !isPersonalProviderGateway(gatewayId)) && (allowSandboxSubscription || !isSandboxSubscriptionGateway(gatewayId));
}

export const chatModelKey = (model?: ModelRef) => model ? JSON.stringify([model.gatewayId, model.model]) : "";

export function formatChatModelDisplayName(
  item: Pick<ChatAvailableModels["models"][number], "displayName" | "modelRef">,
  t: ReturnType<typeof useI18n>["t"],
) {
  return isPersonalProviderGateway(item.modelRef.gatewayId)
    ? `${item.displayName} · ${t("connectors.skybot.apiKey")}`
    : item.modelRef.gatewayId === "sandbox-subscription:qwen"
      ? `${item.displayName} · ${t("connectors.skybot.qwenSubscription")}`
      : item.modelRef.gatewayId === "sandbox-subscription:openai"
        ? `${item.displayName} · ${t("connectors.skybot.openaiSubscription")}`
        : item.displayName;
}

export type ChatModelChoiceOptions = {
  applyUserPreference?: boolean;
  preferenceKey?: string;
  controller?: ReturnType<typeof useChatExecutionPreferences>;
};

function resolvePreferredModel(
  preferenceKey: string | undefined,
  runtimeId: string | undefined,
  preferences: ReturnType<typeof useChatExecutionPreferences>["preferences"],
  models: ChatAvailableModels["models"] | undefined,
  allow: (gatewayId: string | undefined) => boolean,
): ModelRef | undefined {
  if (!preferences) return undefined;
  const candidates = preferenceKey === PROJECT_MAIN_PREFERENCE_KEY
    ? [preferences.runtimeModels?.[PROJECT_MAIN_PREFERENCE_KEY]]
    : [
      runtimeId ? preferences.runtimeModels?.[runtimeId] : undefined,
      preferences.defaultModelRef,
    ];
  for (const candidate of candidates) {
    if (!validChatModel(candidate) || !allow(candidate.gatewayId)) continue;
    if (!models || models.some(item => chatModelKey(item.modelRef) === chatModelKey(candidate))) {
      return candidate;
    }
  }
  return undefined;
}

export function useChatModelChoice(
  workspaceId: string,
  conversationId: string,
  conversationType: ChatConversationType,
  runtimeId?: string,
  turns?: ChatConversationTurn[],
  enabled = true,
  initialModel?: ModelRef,
  draftScope = "",
  environment?: ExecutionEnvironment,
  purpose?: "personal_skybot",
  allowSandboxSubscription = false,
  options?: ChatModelChoiceOptions,
) {
  const buildScope = (targetConversationId: string, targetRuntimeId = runtimeId) => {
    const selectionScope = [environment ?? currentExecutionEnvironment(), targetConversationId || draftScope, conversationType, targetRuntimeId];
    // 原会话的本机订阅与更早的平台偏好都不代表用户已选定 Sandbox 模型。
    const hasLegacySubscription = turns?.some(turn => turn.model?.source === "subscription");
    return JSON.stringify(hasLegacySubscription ? [...selectionScope, "sandbox"] : selectionScope);
  };
  const scope = buildScope(conversationId);
  const { t } = useI18n();
  const choice = useChatModelSelection(workspaceId, scope);
  const assistantCatalog = useQuery({
    queryKey: ["chat-models", workspaceId, conversationType],
    queryFn: () => listChatModels(workspaceId, conversationType),
    enabled: enabled && Boolean(workspaceId && conversationType === "assistant_chat"),
    staleTime: 30_000,
    retry: false,
  });
  const configuration = useChatConfiguration({ workspaceId, runtimeId, environment, purpose,
    enabled: enabled && conversationType === "agent_session" });
  const internalPreferences = useChatExecutionPreferences(
    workspaceId,
    !options?.controller && conversationType === "agent_session" ? configuration.data?.executionPreferences : undefined,
  );
  const executionPreferences = options?.controller ?? internalPreferences;
  const available = configuration.data?.availableModels;
  const catalog = conversationType === "agent_session" ? { ...configuration, data: available && {
    ...available,
    models: available.models.map(item => ({ ...item, displayName: formatChatModelDisplayName(item, t) }))
      .filter(item => allowSandboxSubscription || !isSandboxSubscriptionGateway(item.modelRef.gatewayId)),
  } } : assistantCatalog;
  const runtimeCatalog = { ...configuration, data: configuration.data?.runtimes };
  const runtimeAvailability: Record<string, boolean> = {};
  for (const runtimeConfig of configuration.data?.runtimeConfigurations ?? []) {
    const models = runtimeConfig.availableModels?.models ?? [];
    runtimeAvailability[runtimeConfig.runtimeId] = models.some(
      item => (allowSandboxSubscription || !isSandboxSubscriptionGateway(item.modelRef.gatewayId)),
    );
  }
  const allowedHistoryModel = (gatewayId: string | undefined) => allowChatModel(gatewayId, purpose, allowSandboxSubscription);
  const latest = turns?.slice().reverse().find(turn => allowedHistoryModel(turn.model?.gatewayId) && validChatModel(turn.model && { gatewayId: turn.model.gatewayId, model: turn.model.logicalModel }))?.model;
  const initial = allowedHistoryModel(initialModel?.gatewayId) && validChatModel(initialModel) ? initialModel : undefined;
  const selectedChoice = allowedHistoryModel(choice.model?.gatewayId) ? choice.model : undefined;
  const needsSandboxModel = conversationType === "agent_session" && turns?.at(-1)?.model?.source === "subscription" && !selectedChoice;
  const userPreferred = conversationType === "agent_session" && options?.applyUserPreference
    ? resolvePreferredModel(options?.preferenceKey ?? runtimeId, runtimeId, executionPreferences.preferences, catalog.data?.models, allowedHistoryModel)
    : undefined;
  const defaultModel = isSandboxSubscriptionGateway(catalog.data?.defaultModelRef?.gatewayId) ? undefined : catalog.data?.defaultModelRef;
  const previousModel = latest ? { gatewayId: latest.gatewayId, model: latest.logicalModel } : initial ?? userPreferred ?? defaultModel;
  const preferred = conversationType === "assistant_chat" ? catalog.data?.defaultModelRef : selectedChoice ?? (needsSandboxModel ? undefined : previousModel);
  const model = conversationType === "agent_session" && runtimeId && !selectedChoice && !latest && !initial && !needsSandboxModel && !catalog.data?.models.some((item) => chatModelKey(item.modelRef) === chatModelKey(preferred))
    ? catalog.data?.models.find(item => !isPersonalProviderGateway(item.modelRef.gatewayId) && !isSandboxSubscriptionGateway(item.modelRef.gatewayId))?.modelRef
    : preferred;
  const unavailable = !model || !catalog.data?.models.some((item) => chatModelKey(item.modelRef) === chatModelKey(model));
  const onChange = (value: ModelRef) => {
    choice.onChange(value);
  };
  const moveSelectionToConversation = (targetConversationId: string) => {
    if (!targetConversationId) return;
    choice.transfer(buildScope(targetConversationId));
  };
  const copySelectionToRuntime = (targetRuntimeId: string) => {
    if (!targetRuntimeId || !selectedChoice) return;
    choice.transfer(buildScope(conversationId, targetRuntimeId));
  };
  return {
    catalog,
    runtimeCatalog,
    runtimeAvailability,
    executionPreferences,
    model,
    unavailable,
    needsSandboxModel,
    hasExplicitSelection: Boolean(selectedChoice),
    onChange,
    moveSelectionToConversation,
    copySelectionToRuntime,
  };
}

export function ChatModelPicker({ catalog, model, assistant, loading, failed, disabled, onChange, onRetry }: {
  catalog?: ChatAvailableModels;
  model?: ModelRef;
  assistant: boolean;
  loading: boolean;
  failed: boolean;
  disabled?: boolean;
  onChange: (model: ModelRef) => void;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  const selected = catalog?.models.find((item) => chatModelKey(item.modelRef) === chatModelKey(model));
  const [open, setOpen] = useState(false);
  if (failed) return <Button type="button" variant="ghost" size="sm" onClick={onRetry}>{t("chat.chatModelPicker.unableToLoadModelsRetry")}</Button>;
  if (assistant) return <span className="inline-flex min-w-0 max-w-64 items-center gap-2 px-2 text-xs text-muted-foreground" aria-label={t("chat.chatModelPicker.platformModel")} title={t("chat.chatModelPicker.theSmartAssistantUsesAFixedModel")}>
    {!loading && selected && <ModelIcon modelId={selected.modelId} iconBrand={selected.iconBrand} />}<span className="truncate">{loading ? t("chat.chatModelPicker.loadingModels") : selected?.displayName ?? t("chat.chatModelPicker.platformModelIsNotConfigured")}</span>
  </span>;
  return <SelectionPopover open={open} onOpenChange={setOpen}>
    <PopoverTrigger asChild><Button type="button" variant="ghost" size="sm" disabled={disabled || loading} aria-label={t("chat.chatModelPicker.selectSessionModel")} className="max-w-64 min-w-0 shrink gap-1.5">
      {selected && <ModelIcon modelId={selected.modelId} iconBrand={selected.iconBrand} />}<span className="truncate">{loading ? t("chat.chatModelPicker.loadingModels") : selected?.displayName ?? (model ? t("chat.chatModelPicker.notAvailable", { value1: model.model }) : t("chat.chatModelPicker.noModelAvailable"))}</span><ChevronDown className="size-3.5 shrink-0" />
    </Button></PopoverTrigger>
    <SelectionPopoverContent side="top" align="end" className="flex w-72 flex-col overflow-hidden p-1.5"><ChatModelOptions models={catalog?.models ?? []} model={model} onChange={value => { onChange(value); setOpen(false); }} /></SelectionPopoverContent>
  </SelectionPopover>;
}
