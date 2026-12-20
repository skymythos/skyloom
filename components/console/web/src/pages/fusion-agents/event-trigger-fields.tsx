// 事件触发面板：先选择就绪的 Connector，再配置过滤、事件类型和参数映射。
// 事件接入和密钥由 Connector 管理；流程页不读取或配置 Webhook。
import { ChevronDown, Plug } from "lucide-react";
import { ConnectorBrandIcon } from "../../assets/connectors";
import { useId, useMemo, useState } from "react";
import { DegradedHint, isDegraded } from "../../components/fusion-agents/degraded-hint";
import { PageFormField, PageFormGrid, PageSearch } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { Input } from "../../components/ui/input";
import { SelectControl, type SelectControlOption } from "../../components/ui/select";
import { Skeleton } from "../../components/ui/skeleton";
import { Popover, SelectionPopoverContent, PopoverTrigger } from "../../components/ui/popover";
import { useI18n } from "../../components/use-i18n";
import { useConnectorEventCatalog, useEventConnectors } from "../../lib/fusion-agents/api-context";
import type { ConnectorEventType } from "../../api/generated/models";
import type { EventConnector, EventTrigger, FlowDefinition } from "../../lib/fusion-agents/contract";
import { EVENT_PROVIDER_LABEL_KEY, catalogEvents, eventMappingFields, eventProvider, filterEventTypes, groupEventTypes, sameNameMapping, withoutEmptyMapping, type EventProvider } from "../../lib/fusion-agents/event-rules";
import { EventRepositoryField } from "./event-repository-field";
import type { GitRemoteRepository } from "../../lib/types";
import { MAX_EVENT_SUBJECT_LENGTH, MAX_EVENT_TYPES, flowInputs } from "../../lib/fusion-agents/flow-rules";
import type { MessageKey, Translator } from "../../lib/i18n";

/** 事件类型的 family 文案；目录新增 family 时补这里，否则显示原始 family。 */
const FAMILY_LABEL_KEY: Readonly<Record<string, MessageKey>> = {
  push: "agents.flows.eventFamilyPush",
  pull_request: "agents.flows.eventFamilyPullRequest",
  issues: "agents.flows.eventFamilyIssues",
  issue_comment: "agents.flows.eventFamilyIssueComment",
  workflow_run: "agents.flows.eventFamilyWorkflowRun",
  release: "agents.flows.eventFamilyRelease",
  pull_request_review: "agents.flows.eventFamilyPullRequestReview",
  check_run: "agents.flows.eventFamilyCheckRun",
  issue: "agents.flows.eventFamilyIssue",
  comment: "agents.flows.eventFamilyComment",
  project: "agents.flows.eventFamilyProject",
  cycle: "agents.flows.eventFamilyCycle",
  document: "agents.flows.eventFamilyDocument",
  issuelabel: "agents.flows.eventFamilyIssuelabel",
  attachment: "agents.flows.eventFamilyAttachment",
  issuelink: "agents.flows.eventFamilyIssuelink",
  worklog: "agents.flows.eventFamilyWorklog",
};

/** 主题过滤的语义随 provider 不同：GitHub 是仓库，Linear 是团队，Jira 是项目。 */
const SUBJECT_LABEL_KEY: Readonly<Record<EventProvider, MessageKey>> = {
  github: "agents.flows.eventSubjectGithub",
  linear: "agents.flows.eventSubjectLinear",
  jira: "agents.flows.eventSubjectJira",
};
const SUBJECT_PLACEHOLDER_KEY: Readonly<Record<EventProvider, MessageKey>> = {
  github: "agents.flows.eventSubjectPlaceholderGithub",
  linear: "agents.flows.eventSubjectPlaceholderLinear",
  jira: "agents.flows.eventSubjectPlaceholderJira",
};
const SUBJECT_HINT_KEY: Readonly<Record<EventProvider, MessageKey>> = {
  github: "agents.flows.eventSubjectHintGithub",
  linear: "agents.flows.eventSubjectHintLinear",
  jira: "agents.flows.eventSubjectHintJira",
};

/** Radix Select 不允许空字符串选项，未映射用这个哨兵值。 */
const NO_MAPPING = "__none__";

type Change = (trigger: EventTrigger) => void;

function familyLabel(family: string, t: Translator): string {
  const key = FAMILY_LABEL_KEY[family];
  return key ? t(key) : family;
}

/** provider 的显示名称；目录出现未知 provider 时直接显示原值。 */
function providerLabel(provider: string, t: Translator): string {
  const key = EVENT_PROVIDER_LABEL_KEY[provider as EventProvider];
  return key ? t(key) : provider;
}

function connectorHint(connector: EventConnector, t: Translator): string {
  const key = connector.reason === "disabled" ? "agents.flows.eventConnectorDisabled"
    : connector.reason === "webhook_disabled" ? "connectors.webhook.disabled"
    : connector.reason === "not_configured" ? "agents.flows.eventConnectorUnverified"
    : "agents.flows.eventConnectorNotReady";
  return t(key);
}

function ConnectorSelect({ connectors, trigger, onChange }: { connectors: EventConnector[]; trigger: EventTrigger; onChange: Change }) {
  const { t } = useI18n();
  const options: SelectControlOption[] = connectors.map((connector) => {
    const provider = providerLabel(connector.provider, t);
    return {
      value: connector.id,
      label: connector.name,
      icon: <ConnectorBrandIcon provider={connector.provider} fallback={<Plug className="size-4" />} className="size-4" />,
      description: connector.ready
        ? connector.name.toLowerCase() === provider.toLowerCase() ? undefined : provider
        : connectorHint(connector, t),
      descriptionTone: connector.ready ? "muted" : "destructive",
      disabled: !connector.ready,
    };
  });
  if (trigger.connectorId && !connectors.some((connector) => connector.id === trigger.connectorId)) {
    options.push({ value: trigger.connectorId, label: t("agents.flows.eventConnectorUnavailable", { id: trigger.connectorId }), icon: <Plug className="size-4" />, description: t("agents.flows.eventConnectorUnavailableHint"), descriptionTone: "destructive", disabled: true });
  }
  const select = (connectorId: string) => {
    if (!connectors.some(connector => connector.id === connectorId && connector.ready)) return;
    onChange({ ...trigger, connectorId, subject: "", eventTypes: [], mapping: {}, filters: undefined });
  };
  return <SelectControl ariaLabel={t("agents.flows.eventConnector")} value={trigger.connectorId} placeholder={t("agents.flows.eventConnectorPlaceholder")} options={options} onChange={select} />;
}

/** 事件类型多选：按 family 分组，支持搜索；保存的是精确 type。 */
function EventTypePicker({ trigger, events, loading, failed, onRetry, onChange }: { trigger: EventTrigger; events: ConnectorEventType[]; loading: boolean; failed: boolean; onRetry: () => void; onChange: Change }) {
  const { t } = useI18n();
  const [search, setSearch] = useState("");
  const [open, setOpen] = useState(false);
  const selected = useMemo(() => new Set(trigger.eventTypes), [trigger.eventTypes]);
  if (loading) return <div className="grid gap-1.5"><Skeleton className="h-9 w-full" /><Skeleton className="h-24 w-full" /></div>;
  if (failed) return <DegradedHint active message={t("agents.flows.eventCatalogLoadFailed")} onRetry={onRetry} />;
  if (!events.length) return <p role="status" className="text-xs leading-5 text-muted-foreground">{t("agents.flows.eventTypesNone")}</p>;
  const visible = filterEventTypes(events, search);
  const toggle = (type: string, checked: boolean) => {
    if (checked) {
      if (selected.has(type) || trigger.eventTypes.length >= MAX_EVENT_TYPES) return;
      onChange({ ...trigger, eventTypes: [...trigger.eventTypes, type] });
      return;
    }
    onChange({ ...trigger, eventTypes: trigger.eventTypes.filter((item) => item !== type) });
  };
  return (
    <div className="grid gap-2">
      <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild><Button type="button" variant="outline" className="w-full justify-between" aria-label={t("automation.authoring.chooseEvents")}>
        <span className="min-w-0 truncate">{trigger.eventTypes.length ? trigger.eventTypes.join(t("agents.flows.listSeparator")) : t("automation.authoring.chooseEvents")}</span><ChevronDown className="size-4 shrink-0" aria-hidden="true" />
      </Button></PopoverTrigger>
      <SelectionPopoverContent align="start" role="dialog" aria-label={t("automation.authoring.chooseEvents")} className="w-[min(36rem,calc(100vw-2rem))] p-3">
      <PageSearch label={t("agents.flows.eventTypesSearch")} placeholder={t("agents.flows.eventTypesSearch")} value={search} onChange={(event) => setSearch(event.target.value)} className="w-full" />
      <div className="mt-2 max-h-72 overflow-y-auto overscroll-contain">
        {visible.length === 0
          ? <p role="status" className="p-1 text-xs text-muted-foreground">{t("agents.flows.eventTypesNoMatch")}</p>
          : groupEventTypes(visible).map((group) => (
            <div key={group.family} className="grid gap-1 py-1">
              <p className="text-xs font-medium text-foreground">{familyLabel(group.family, t)}</p>
              <div className="grid gap-1 @xl:grid-cols-2">
                {group.events.map((event) => {
                  const checked = selected.has(event.type);
                  return (
                    <label key={event.type} className="flex min-w-0 cursor-pointer items-center gap-2 rounded-sm p-1 text-xs hover:bg-muted">
                      <Checkbox checked={checked} disabled={!checked && trigger.eventTypes.length >= MAX_EVENT_TYPES} onCheckedChange={(value) => toggle(event.type, value === true)} />
                      <code className="truncate font-mono text-xs" title={event.type}>{event.type}</code>
                    </label>
                  );
                })}
              </div>
            </div>
          ))}
      </div>
      <div className="mt-3 flex justify-end"><Button type="button" size="sm" onClick={() => setOpen(false)}>{t("agents.steps.done")}</Button></div>
      </SelectionPopoverContent>
      </Popover>
    </div>
  );
}

/** 参数映射：每个流程参数选择事件字段；保存时只写已选择的项。 */
function MappingFields({ flow, trigger, events, onChange }: { flow: FlowDefinition; trigger: EventTrigger; events: ConnectorEventType[]; onChange: Change }) {
  const { t } = useI18n();
  const parameters = flowInputs(flow);
  const fields = eventMappingFields(events, trigger.eventTypes);
  const mapping = trigger.mapping ?? {};
  const names = new Set(parameters.map((parameter) => parameter.name));
  // 流程参数可能被改名或删除：不认识的映射键保留显示，让用户自己清除，不静默丢弃。
  const orphaned = Object.keys(mapping).filter((name) => !names.has(name));
  const setMapping = (name: string, value: string) => {
    const next = { ...mapping };
    if (value === NO_MAPPING) delete next[name];
    else next[name] = value;
    onChange({ ...trigger, mapping: withoutEmptyMapping(next) });
  };
  const autoMap = () => onChange({ ...trigger, mapping: withoutEmptyMapping(sameNameMapping(fields, parameters, mapping)) });
  const canAutoMap = parameters.some((parameter) => fields.some((field) => field.name === parameter.name));
  return (
    <div className="grid gap-3">
      {orphaned.length > 0 && (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-xs text-destructive">
          <span>{t("template.lifecycle.eventMappingIssue", { names: orphaned.join(t("agents.flows.listSeparator")) })}</span>
          <Button type="button" size="sm" variant="outline" onClick={() => onChange({ ...trigger, mapping: Object.fromEntries(Object.entries(mapping).filter(([name]) => names.has(name))) })}>{t("agents.flows.eventMappingClearOrphaned")}</Button>
        </div>
      )}
      {parameters.length === 0 && <p role="status" className="text-xs leading-5 text-muted-foreground">{t("agents.flows.eventMappingNoParams")}</p>}
      {parameters.length > 0 && fields.length === 0 && <p role="status" className="text-xs leading-5 text-muted-foreground">{t("agents.flows.eventMappingNoFields")}</p>}
      {parameters.length > 0 && fields.length > 0 && <>
        <PageFormGrid columns={2}>
          {parameters.map((parameter) => (
            <div key={parameter.name} className="grid min-w-0 gap-1">
              <span className="font-mono text-xs text-muted-foreground">{parameter.name}</span>
              <SelectControl
                ariaLabel={t("agents.flows.eventMappingParam", { name: parameter.name })}
                value={mapping[parameter.name] ?? NO_MAPPING}
                placeholder={t("agents.flows.eventMappingNone")}
                options={[{ value: NO_MAPPING, label: t("agents.flows.eventMappingNone") }, ...fields.map((field) => ({ value: field.name, label: field.name === "text" ? t("agents.flows.eventUserContent") : field.name, description: field.description }))]}
                onChange={(value) => setMapping(parameter.name, value)}
              />
            </div>
          ))}
        </PageFormGrid>
        <div>
          <Button type="button" size="sm" variant="outline" disabled={!canAutoMap} onClick={autoMap}>{t("agents.flows.eventAutoMap")}</Button>
          <p className="mt-1 text-xs text-muted-foreground">{t("agents.flows.eventAutoMapHint")}</p>
        </div>
      </>}
    </div>
  );
}

function ConnectorHint({ connectors, failed, trigger }: { connectors: EventConnector[]; failed: boolean; trigger: EventTrigger }) {
  const { t } = useI18n();
  if (failed) return null;
  if (!connectors.length && !trigger.connectorId) return <p role="status" className="text-xs leading-5 text-destructive">{t("agents.flows.eventConnectorEmpty")}</p>;
  if (!trigger.connectorId) return <p className="text-xs leading-5 text-muted-foreground">{t("agents.flows.eventConnectorChooseFirst")}</p>;
  const selected = connectors.find(connector => connector.id === trigger.connectorId);
  if (selected?.ready) return null;
  return <div className="grid gap-1 text-xs leading-5 text-destructive">
    <p>{selected ? connectorHint(selected, t) : t("agents.flows.eventConnectorUnavailableHint")}</p>
    <p>{t("agents.flows.eventConnectorPreserved")}</p>
  </div>;
}

/** 只有服务端确认就绪的来源才展示过滤、事件类型和参数映射；失效的订阅仍保留在草稿中。 */
export function EventTriggerFields({ flow, trigger, onChange, onSelectRepository }: { flow: FlowDefinition; trigger: EventTrigger; onChange: Change; onSelectRepository: (repository: GitRemoteRepository) => void }) {
  const { t } = useI18n();
  const connectors = useEventConnectors();
  const subjectId = useId();
  const list = connectors.data ?? [];
  const connector = list.find((item) => item.id === trigger.connectorId);
  // 旧来源不可用时仍保留原 provider 语义，不改写保存的订阅。
  const provider = eventProvider(connector?.provider, trigger.eventTypes);
  const ready = connector?.ready === true && !connectors.isError;
  const catalog = useConnectorEventCatalog(ready);
  const catalogFailed = isDegraded(catalog);
  const events = ready ? catalogEvents(catalog.data, provider) : [];
  return (
    <section aria-label={t("agents.flows.triggerEvent")}><PageFormGrid>
      <PageFormGrid>
        <PageFormField label={t("agents.flows.eventConnector")}>
          {connectors.data && !connectors.isError
            ? <ConnectorSelect connectors={list} trigger={trigger} onChange={onChange} />
            : connectors.isError ? <DegradedHint active message={t("agents.flows.eventConnectorLoadFailed")} onRetry={() => void connectors.refetch()} /> : <Skeleton className="h-9 w-full" />}
          <ConnectorHint connectors={list} failed={!connectors.data || connectors.isError} trigger={trigger} />
        </PageFormField>
        {ready && <PageFormField htmlFor={provider === "github" ? undefined : subjectId} label={<span id={`${subjectId}-label`}>{t(provider === "github" ? "agents.flows.eventBoundRepository" : SUBJECT_LABEL_KEY[provider])}</span>} hint={t(provider === "github" ? "agents.flows.eventBoundRepositoryHint" : SUBJECT_HINT_KEY[provider])}>
          {provider === "github"
            ? <EventRepositoryField key={trigger.connectorId} flow={flow} trigger={trigger} onSelectRepository={onSelectRepository} />
            : <Input id={subjectId} maxLength={MAX_EVENT_SUBJECT_LENGTH} placeholder={t(SUBJECT_PLACEHOLDER_KEY[provider])} value={trigger.subject ?? ""} onChange={(event) => onChange({ ...trigger, subject: event.target.value })} />}
        </PageFormField>}
      </PageFormGrid>
      {ready && provider === "github" && <PageFormGrid columns={2}>
        <PageFormField htmlFor={`${subjectId}-branch`} label={t("agents.flows.eventTargetBranch")}><Input id={`${subjectId}-branch`} value={trigger.filters?.branch ?? ""} onChange={event => onChange({ ...trigger, filters: { ...trigger.filters, branch: event.target.value } })} /></PageFormField>
        <PageFormField htmlFor={`${subjectId}-label-filter`} label={t("agents.flows.eventIncludedLabel")}><Input id={`${subjectId}-label-filter`} value={trigger.filters?.label ?? ""} onChange={event => onChange({ ...trigger, filters: { ...trigger.filters, label: event.target.value } })} /></PageFormField>
      </PageFormGrid>}
      {ready && <>
        <PageFormField label={t("agents.flows.eventTypes")} hint={t("agents.flows.eventTypesHint")}
          aside={<span role="status" className="text-xs text-muted-foreground">{t("agents.flows.eventTypesSelected", { count: trigger.eventTypes.length })}</span>}>
          <EventTypePicker key={trigger.connectorId} trigger={trigger} events={events} loading={!catalog.data && catalog.isPending} failed={catalogFailed}
            onRetry={() => void catalog.refetch()} onChange={onChange} />
        </PageFormField>
        <PageFormField label={t("agents.flows.eventMapping")} hint={t("agents.flows.eventMappingHint")}>
          <MappingFields flow={flow} trigger={trigger} events={events} onChange={onChange} />
        </PageFormField>
      </>}
    </PageFormGrid></section>
  );
}
