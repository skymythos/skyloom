import { AgentRuntimeSelect } from "./agent-runtime-select";
import { ModelIcon } from "./model-icon";
import { useI18n } from "./use-i18n";
import { useEffect, useRef, useState } from "react";
import { listAgentRuntimeCatalog, listChatModels } from "../lib/http-api";
import type {
	AgentRuntimeDescriptor,
	ChatAvailableModels,
  RoleAgentExecutionBinding,
} from "../lib/types";
import { DisclosureRoot, DisclosureTrigger, DisclosureContent } from "./ui/disclosure";
import { Button } from "./ui/button";
import {
  Select,
  SelectControl,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "./ui/select";

export function RoleAgentRuntimeSelect({
  workspaceId,
  value,
  onChange,
  disabled,
  recommended,
  configuration = false,
  recommendations,
}: {
  workspaceId: string;
  value?: RoleAgentExecutionBinding;
  onChange: (value: RoleAgentExecutionBinding | undefined) => void;
  disabled?: boolean;
  recommended?: RoleAgentExecutionBinding;
  configuration?: boolean;
  recommendations?: RoleAgentExecutionBinding[];
}) {
  const { t } = useI18n();
  const options = recommendations ?? (recommended ? [recommended] : []);
  const [candidate, setCandidate] = useState(options[0]);
  const [selectedRuntime, setRuntime] = useState(value?.runtimeId ?? options[0]?.runtimeId ?? "");
  const edited = useRef(false);
  const [expanded, setExpanded] = useState(false);
  const [runtimes, setRuntimes] = useState<AgentRuntimeDescriptor[]>();
  const [runtimeFailed, setRuntimeFailed] = useState(false);
  const [runtimeRefresh, setRuntimeRefresh] = useState(0);
  // No CLI names or capabilities are duplicated here. A pre-existing frozen
  // binding is preserved; new selections come only from the runtime catalog.
  const runtime =
    value?.runtimeId ?? (selectedRuntime || runtimes?.[0]?.runtimeId || "");
  const [refresh, setRefresh] = useState(0);
  const [models, setModels] = useState<ChatAvailableModels>();
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let alive = true;
    setRuntimes(undefined);
    setRuntimeFailed(false);
    listAgentRuntimeCatalog(workspaceId)
      .then((result) => {
        if (alive) setRuntimes(result);
      })
      .catch(() => {
        if (alive) setRuntimeFailed(true);
      });
    return () => {
      alive = false;
    };
  }, [workspaceId, runtimeRefresh]);
  useEffect(() => {
    if (!runtime) {
      setModels(undefined);
      setFailed(false);
      return;
    }
    let alive = true;
    setModels(undefined);
    setFailed(false);
    listChatModels(workspaceId, "agent_session", runtime)
      .then((result) => {
        if (alive) setModels(result);
      })
      .catch(() => {
        if (alive) setFailed(true);
      });
    return () => {
      alive = false;
    };
  }, [workspaceId, runtime, refresh]);
  const availableRuntime = runtimes?.find((item) => item.runtimeId === runtime);
  const availableModel = models?.models.find((item) => value?.runtimeId === runtime && item.modelRef.gatewayId === value.gatewayId && item.modelRef.model === value.model);
  const validationCandidate = configuration ? value : candidate;
  const recommendedModel = models?.models.find((item) => validationCandidate?.runtimeId === runtime && item.modelRef.gatewayId === validationCandidate.gatewayId && item.modelRef.model === validationCandidate.model);
  useEffect(() => {
    if (!configuration && !edited.current && !value && candidate && availableRuntime && recommendedModel) {
      onChange({ ...candidate });
    }
  }, [configuration, value, candidate, availableRuntime, recommendedModel, onChange]);
  const invalidRecommendation = (configuration || !edited.current) && validationCandidate && ((!runtimeFailed && runtimes && !availableRuntime) || (!failed && models && !recommendedModel));
  const compact = !configuration && Boolean(options.length && availableRuntime && availableModel);
  return (
    <DisclosureRoot open={!compact || expanded} onOpenChange={setExpanded} className="min-w-0">
      {compact && <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <p className="min-w-0 break-words text-xs text-console-secondary">{availableRuntime?.displayName} · {availableModel?.displayName}</p>
        <DisclosureTrigger asChild><Button type="button" variant="ghost" size="sm" disabled={disabled}>{expanded ? t("chat.roleAgentRuntimeSelect.collapse") : t("chat.roleAgentRuntimeSelect.adjust")}</Button></DisclosureTrigger>
      </div>}
      <DisclosureContent>
    <div className="grid min-w-0 gap-2 grid-cols-2">
      {!configuration && options.length > 1 && <div className="grid min-w-0 gap-1 col-span-2">
        <span className="text-xs text-muted-foreground">{t("chat.roleAgentRuntimeSelect.recommendedRunningConfiguration")}</span>
        <SelectControl
          ariaLabel={t("chat.roleAgentRuntimeSelect.recommendedRunningConfiguration")}
          value={value && options.some((option) => bindingKey(option) === bindingKey(value)) ? bindingKey(value) : !edited.current && candidate ? bindingKey(candidate) : ""}
          placeholder={t("chat.roleAgentRuntimeSelect.customRunConfiguration")}
          disabled={disabled}
          options={options.map((option, index) => ({ value: bindingKey(option), label: t("chat.roleAgentRuntimeSelect.message", { value1: runtimes?.find((item) => item.runtimeId === option.runtimeId)?.displayName ?? option.runtimeId, value2: option.model, value3: index === 0 ? t("chat.roleAgentRuntimeSelect.default") : "" }) }))}
          onChange={(key) => {
            const selected = options.find((option) => bindingKey(option) === key);
            if (!selected) return;
            edited.current = false;
            setCandidate(selected);
            if (selected.runtimeId !== runtime) setModels(undefined);
            setRuntime(selected.runtimeId);
            onChange(undefined);
          }}
        />
      </div>}
      <div className="min-w-0">
        <span className="mb-1 block text-xs text-muted-foreground">
          {t("chat.roleAgentRuntimeSelect.standaloneRuntime")}</span>
        <AgentRuntimeSelect
          runtimes={runtimes} runtimeId={runtime} disabled={disabled || !runtimes?.length} loading={!runtimes && !runtimeFailed}
          ariaLabel={t("chat.roleAgentRuntimeSelect.memberRuntime")}
          onChange={id => { edited.current = true; setModels(undefined); setRuntime(id); onChange(undefined); }}
        />
      </div>
      <div className="min-w-0">
        <span className="mb-1 block text-xs text-muted-foreground">{t("chat.roleAgentRuntimeSelect.model")}</span>
        <Select
          disabled={disabled || !models?.models.length}
          value={
            value?.runtimeId === runtime
              ? JSON.stringify([value.gatewayId, value.model])
              : ""
          }
          onValueChange={(key) => {
            const model = models?.models.find(
              (item) =>
                JSON.stringify([
                  item.modelRef.gatewayId,
                  item.modelRef.model,
                ]) === key,
            );
            if (model) { edited.current = true; onChange({ runtimeId: runtime, ...model.modelRef }); }
          }}
        >
          <SelectTrigger aria-label={t("chat.roleAgentRuntimeSelect.memberModel")}>
            <SelectValue
              placeholder={
                failed
                  ? t("chat.roleAgentRuntimeSelect.modelLoadingFailed")
                  : !models
                    ? t("chat.roleAgentRuntimeSelect.loadingModel")
                    : !models.models.length
                      ? t("chat.roleAgentRuntimeSelect.noCompatibleModel")
                      : t("chat.roleAgentRuntimeSelect.selectModel")
              }
            />
          </SelectTrigger>
          <SelectContent>
            {value?.runtimeId === runtime && models && !availableModel && <SelectItem value={JSON.stringify([value.gatewayId, value.model])} disabled>{t("chat.roleAgentRuntimeSelect.notAvailable", { value1: value.model })}</SelectItem>}
            {models?.models.map((item) => (
              <SelectItem
                icon={<ModelIcon modelId={item.modelId} iconBrand={item.iconBrand} />}
                textValue={item.displayName}
                key={JSON.stringify([
                  item.modelRef.gatewayId,
                  item.modelRef.model,
                ])}
                value={JSON.stringify([
                  item.modelRef.gatewayId,
                  item.modelRef.model,
                ])}
              >
                {item.displayName}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      {invalidRecommendation && <p role="status" className="text-xs text-warning col-span-2">{configuration ? t("chat.roleAgentRuntimeSelect.theConfiguredAssistantRuntimeOrModelIs") : t("chat.roleAgentRuntimeSelect.theSuggestedRuntimeOrModelForThe")}</p>}
      {failed && (
        <Button
          variant="outline"
          size="sm"
          className="col-span-2"
          disabled={disabled}
          onClick={() => setRefresh((value) => value + 1)}
        >
          {t("chat.roleAgentRuntimeSelect.retryModelList")}</Button>
      )}
      {runtimeFailed && (
        <Button
          variant="outline"
          size="sm"
          className="col-span-2"
          disabled={disabled}
          onClick={() => setRuntimeRefresh((value) => value + 1)}
        >
          {t("chat.roleAgentRuntimeSelect.retryRuntimeList")}</Button>
      )}
      <p className="text-xs leading-5 text-muted-foreground col-span-2">
        {configuration ? t("chat.roleAgentRuntimeSelect.forAssistantMembersOnlyDoesNotInherit") : t("chat.roleAgentRuntimeSelect.theRuntimeAndModelAreFixedAfter")}
      </p>
    </div>
      </DisclosureContent>
    </DisclosureRoot>
  );
}

const bindingKey = (value: RoleAgentExecutionBinding) => JSON.stringify([value.runtimeId, value.gatewayId, value.model]);
