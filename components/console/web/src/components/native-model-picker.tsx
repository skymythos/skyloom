import type { ExecutionEnvironment } from "../lib/execution-environment";
import { useEffect, useState } from "react";
import { useChatConfiguration } from "./use-chat-configuration";
import { ChevronDown, Lock, RotateCcw, Zap } from "lucide-react";
import type { AgentRuntimeDescriptor, ChatAvailableModels, ModelRef } from "../lib/types";
import type { NativeConfiguration, ThinkingConfiguration, ThinkingSelection } from "../lib/composer-types";
import { ChatRuntimeIcon, chatModelKey, formatRuntimeDisplayName } from "./chat-model-picker";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { ChatModelOptions } from "./chat-model-options";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "./ui/popover";
import { Slider } from "./ui/slider";
import { ModelIcon } from "./model-icon";
import { cn } from "../lib/utils";

export interface NativeModelPickerRuntimeConfig {
  runtimes?: Array<Pick<AgentRuntimeDescriptor, "runtimeId" | "displayName">>;
  runtimeId?: string;
  frozen?: boolean;
  loading?: boolean;
  failed?: boolean;
  disabled?: boolean;
  availability?: Record<string, boolean>;
  onChange?: (runtimeId: string) => void;
  onRetry?: () => void;
}

export function useNativeThinking(input: { workspaceId: string; conversationId: string; runtimeId?: string; model?: ModelRef; environment?: ExecutionEnvironment; purpose?: "personal_skybot"; previous?: ThinkingSelection; enabled: boolean; reader?: () => Promise<NativeConfiguration>; extraScope?: string; eager?: boolean }) {
  const scope = JSON.stringify([input.workspaceId, input.conversationId, input.runtimeId, chatModelKey(input.model), input.environment, input.extraScope]);
  const [choices, setChoices] = useState<Record<string, ThinkingSelection>>({});
  const [open, setOpen] = useState(false);
  const query = useChatConfiguration({ workspaceId: input.workspaceId, runtimeId: input.runtimeId, model: input.model, environment: input.environment,
    purpose: input.purpose,
    reader: input.reader, readerScope: input.reader ? input.extraScope ?? input.conversationId : undefined,
    enabled: input.enabled && (open || Boolean(input.eager)) && Boolean(input.runtimeId && (input.model || input.reader)) });
  const native = query.data?.thinking;
  const preferred = choices[scope] ?? input.previous;
  const confirmed = query.data && !query.data.configurationError;
  const selected = preferred && (!confirmed || native && preferred.configId === native.configId && native.options.some(option => option.value === preferred.value)) ? preferred
    : native ? { configId: native.configId, value: native.defaultValue, default: true } : undefined;
  return { open, setOpen, query, selected, refreshesCatalog: !input.reader, onChange: (value: ThinkingSelection) => setChoices(current => ({ ...current, [scope]: value })) };
}

export function NativeModelPicker({ catalog, model, disabled, readOnly, label, loading, failed, onChange, onRetry, thinking, runtime }: {
  catalog?: ChatAvailableModels; model?: ModelRef; disabled?: boolean; readOnly?: boolean; label?: string; loading: boolean; failed: boolean;
  onChange: (value: ModelRef) => void; onRetry: () => void; thinking: ReturnType<typeof useNativeThinking>;
  runtime?: NativeModelPickerRuntimeConfig;
}) {
  const { t } = useI18n();
  const catalogFailed = failed && !catalog;
  const hasRetryableError = catalogFailed || Boolean(runtime?.failed);
  const triggerDisabled = Boolean(disabled || (loading && !hasRetryableError));
  useEffect(() => { if (triggerDisabled) thinking.setOpen(false); }, [triggerDisabled, thinking.setOpen]);
  const selected = catalog?.models.find(item => chatModelKey(item.modelRef) === chatModelKey(model));
  const configurationFailed = thinking.query.isError || Boolean(thinking.query.data?.configurationError);
  const depth = thinking.query.data?.thinking?.options.find(item => item.value === thinking.selected?.value);

  const runtimeOptions = (() => {
    if (!runtime) return [];
    const list = [...(runtime.runtimes ?? [])];
    if (runtime.runtimeId && !list.some(item => item.runtimeId === runtime.runtimeId)) {
      list.push({ runtimeId: runtime.runtimeId, displayName: formatRuntimeDisplayName(runtime.runtimeId) });
    }
    return list;
  })();
  const selectedRuntime = runtimeOptions.find(item => item.runtimeId === runtime?.runtimeId);
  const runtimeLabel = runtime?.runtimeId ? formatRuntimeDisplayName(runtime.runtimeId, selectedRuntime?.displayName) : "";
  const modelText = loading
    ? t("chat.chatModelPicker.loadingModels")
    : catalogFailed
      ? t("chat.chatModelPicker.unableToLoadModelsRetry")
      : <>{selected?.displayName ?? (!readOnly && catalog && model ? t("chat.composer.unavailableModel", { name: model.model }) : model?.model ?? label ?? t("chat.chatModelPicker.noModelAvailable"))}{depth ? ` · ${depth.name}` : ""}</>;
  const activeModelSubtitle = selected?.modelId || model?.model || label;
  const runtimeLockedOrDisabled = Boolean(runtime?.frozen || runtime?.disabled || runtime?.loading);

  return <SelectionPopover open={thinking.open && !triggerDisabled} onOpenChange={open => thinking.setOpen(open && !triggerDisabled)}>
    <PopoverTrigger asChild><Button type="button" variant="ghost" size="sm" disabled={triggerDisabled} aria-label={t("chat.composer.modelSettings")} className="min-w-0 max-w-72 shrink gap-1.5">
      {runtime?.runtimeId && <>
        <ChatRuntimeIcon runtimeId={runtime.runtimeId} />
        <span className="truncate font-medium">{runtimeLabel}</span>
        <span aria-hidden="true" className="text-muted-foreground">/</span>
      </>}
      <ModelIcon modelId={selected?.modelId} iconBrand={selected?.iconBrand} />
      <span className="truncate">{modelText}</span>
      <ChevronDown className="size-3.5 shrink-0" />
    </Button></PopoverTrigger>
    <SelectionPopoverContent side="top" align="end" showArrow className="flex w-96 flex-col p-0" aria-label={t("chat.composer.modelSettings")}>
      {runtime && (
        <div className="shrink-0 border-b border-border px-3 py-2.5" data-slot="runtime-selector-section">
          <div className="mb-2 flex items-center justify-between gap-2">
            <span className="text-2xs font-medium text-muted-foreground">{t("chat.composer.executionEngineCli")}</span>
            {runtime.frozen && (
              <span
                aria-label={t("chat.chatModelPicker.runtimeFrozen")}
                title={t("chat.chatModelPicker.theRuntimeCannotChangeAfterSessionCreation")}
                className="inline-flex items-center gap-1 text-2xs text-muted-foreground"
              >
                <Lock aria-hidden="true" className="size-3 shrink-0" />
                <span>{t("chat.composer.cliLockedInSession")}</span>
              </span>
            )}
          </div>
          {runtime.failed ? (
            <Button type="button" variant="ghost" size="sm" onClick={runtime.onRetry}>{t("chat.chatModelPicker.unableToLoadRuntimesRetry")}</Button>
          ) : runtime.loading && runtimeOptions.length === 0 ? (
            <p role="status" className="text-xs text-muted-foreground">{t("chat.chatModelPicker.loadingRuntimes")}</p>
          ) : runtimeOptions.length === 0 ? (
            <p role="status" className="text-xs text-muted-foreground">{t("chat.chatModelPicker.noRuntimeAvailable")}</p>
          ) : (
            <div
              role="group"
              aria-label={t("chat.chatModelPicker.selectAgentRuntime")}
              className={cn(
                "gap-1.5",
                runtimeOptions.length >= 3
                  ? "grid grid-cols-3"
                  : runtimeOptions.length === 2
                    ? "grid grid-cols-2"
                    : "flex flex-wrap",
              )}
            >
              {runtimeOptions.map(item => {
                const active = item.runtimeId === runtime.runtimeId;
                const hasAvailability = runtime.availability && item.runtimeId in runtime.availability;
                const available = hasAvailability ? runtime.availability![item.runtimeId] : true;
                const itemLabel = formatRuntimeDisplayName(item.runtimeId, item.displayName);
                return (
                  <Button
                    key={item.runtimeId}
                    type="button"
                    variant="ghost"
                    size="sm"
                    aria-pressed={active}
                    disabled={runtimeLockedOrDisabled}
                    onClick={() => {
                      if (runtimeLockedOrDisabled || active) return;
                      runtime.onChange?.(item.runtimeId);
                    }}
                    className={cn(
                      "h-8 min-h-8 min-w-0 justify-between gap-1 rounded-lg px-2 text-xs font-medium",
                      active
                        ? "bg-primary text-primary-foreground hover:bg-primary hover:text-primary-foreground aria-pressed:bg-primary aria-pressed:text-primary-foreground aria-pressed:ring-0 aria-pressed:hover:bg-primary disabled:opacity-90"
                        : "bg-surface-subtle text-foreground hover:bg-surface-hover disabled:opacity-45",
                    )}
                  >
                    <span className="flex min-w-0 items-center gap-1">
                      <ChatRuntimeIcon runtimeId={item.runtimeId} />
                      <span className="truncate">{itemLabel}</span>
                    </span>
                    <span
                      aria-hidden="true"
                      data-slot="runtime-status-dot"
                      data-available={available ? "true" : "false"}
                      className={cn("size-1.5 shrink-0 rounded-full", available ? "bg-success" : "bg-muted-foreground/40")}
                    />
                  </Button>
                );
              })}
            </div>
          )}
        </div>
      )}
      <div className="shrink-0 border-b border-border px-3 py-2.5" data-slot="thinking-depth-section">
        {(configurationFailed || failed && catalog) && <p role="alert" className="mb-2 text-xs text-destructive">{t("chat.composer.configurationRefreshFailed")}</p>}
        {thinking.query.data?.thinking ? <ThinkingDepth configuration={thinking.query.data.thinking} value={thinking.selected} modelLabel={activeModelSubtitle} onChange={thinking.onChange} />
          : thinking.query.isFetching ? <p className="text-xs text-muted-foreground" role="status">{t("chat.composer.thinkingLoading")}</p>
            : !configurationFailed && <p className="text-xs text-muted-foreground">{t("chat.composer.thinkingManaged")}</p>}
      </div>
      <div className="flex min-h-0 flex-1 flex-col px-2 pb-2 pt-2" data-slot="model-list-section">
        <div className="mb-1 flex shrink-0 items-center justify-between gap-2 px-1">
          <span className="text-2xs font-medium text-muted-foreground">
            {runtimeLabel ? t("chat.composer.runtimeModels", { runtime: runtimeLabel }) : t("chat.composer.models")}
          </span>
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={thinking.query.isFetching}
            aria-busy={thinking.query.isFetching}
            onClick={() => {
              if (!thinking.refreshesCatalog) onRetry();
              if (runtime?.failed) runtime.onRetry?.();
              void thinking.query.refetch({ cancelRefetch: false });
            }}
          >
            <RotateCcw aria-hidden="true" className={thinking.query.isFetching ? "size-3 animate-spin" : "size-3"} />
            {t(thinking.query.isFetching ? "chat.composer.refreshingConfiguration" : "chat.composer.refreshConfiguration")}
          </Button>
        </div>
        {readOnly && (!catalog || catalog.models.length === 0) ? <p className="px-2 py-2 text-xs font-medium">{label ?? model?.model}</p>
          : catalogFailed ? <Button type="button" variant="ghost" size="sm" onClick={onRetry}>{t("chat.chatModelPicker.unableToLoadModelsRetry")}</Button>
            : <ChatModelOptions models={catalog?.models ?? []} model={model} defaultModelRef={catalog?.defaultModelRef} disabled={readOnly} onChange={onChange} />}
      </div>
    </SelectionPopoverContent>
  </SelectionPopover>;
}

export function ThinkingDepth({ configuration, value, modelLabel, onChange }: { configuration: ThinkingConfiguration; value?: ThinkingSelection; modelLabel?: string; onChange: (value: ThinkingSelection) => void }) {
  const { t } = useI18n();
  const options = configuration.options;
  const index = Math.max(0, options.findIndex(option => option.value === (value?.value ?? configuration.defaultValue)));
  const selected = options[index];
  if (!selected) return null;
  if (options.length <= 1) {
    return <div>
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-medium">{configuration.name} · {selected.name}</span>
        <Button type="button" variant="ghost" size="icon" className="size-6 min-h-6" aria-label={t("chat.composer.resetReasoning")} title={t("chat.composer.resetReasoning")} onClick={() => onChange({ configId: configuration.configId, value: configuration.defaultValue, default: true })}><RotateCcw className="size-3.5" /></Button>
      </div>
      {modelLabel && <p className="mt-1 truncate font-mono text-2xs text-muted-foreground">{modelLabel}</p>}
      {selected.description && <p className="mt-2 text-xs text-muted-foreground">{selected.description}</p>}
    </div>;
  }
  return <div>
    <div className="mb-2 flex items-center justify-between gap-2">
      <Zap aria-hidden="true" className="size-4 shrink-0 text-console-action" />
      <div className="min-w-0 flex-1 text-center">
        <div className="truncate text-sm font-semibold text-console-action">{selected.name}</div>
        {modelLabel && <div className="truncate font-mono text-2xs text-muted-foreground">{modelLabel}</div>}
      </div>
      <Button type="button" variant="ghost" size="icon" className="size-6 min-h-6" aria-label={t("chat.composer.resetReasoning")} title={t("chat.composer.resetReasoning")} onClick={() => onChange({ configId: configuration.configId, value: configuration.defaultValue, default: true })}><RotateCcw className="size-3.5" /></Button>
    </div>
    <Slider variant="pill" marks min={0} max={options.length - 1} step={1} value={[index]} aria-label={t("chat.composer.reasoning")} aria-valuetext={selected.name} onValueChange={([position]) => onChange({ configId: configuration.configId, value: options[position].value })} />
    <div className="mt-1.5 flex items-center justify-between gap-2 text-3xs text-muted-foreground" aria-hidden="true">
      {options.map((option, optionIndex) => <span key={option.value} className={cn(optionIndex === index && "font-medium text-console-action")}>{option.name}</span>)}
    </div>
    {selected.description && <p className="mt-2 text-xs text-muted-foreground">{selected.description}</p>}
  </div>;
}
