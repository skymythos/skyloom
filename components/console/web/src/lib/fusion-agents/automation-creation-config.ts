import type { ConnectorEventCatalog } from "../../api/generated/models";
import { LocalizedError } from "../i18n-errors";
import type { DeliveryTarget, EventConnector, EventTrigger, RunEnvironment, ScheduleTrigger } from "./contract";
import { catalogEvents, eventMappingFields } from "./event-rules";
import { cronIssue, scheduleToCron } from "./schedule";

export type AutomationCreationConfiguration = { environmentId?: string; deliverTo?: string | null; trigger?: { kind: "manual" } | ScheduleTrigger | EventTrigger };
export type AutomationConfigurationInventory = { environments: RunEnvironment[]; deliveryTargets: DeliveryTarget[]; eventConnectors: EventConnector[]; eventCatalog?: ConnectorEventCatalog };
const object = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);
const text = (value: unknown): value is string => typeof value === "string" && !!value.trim();
const only = (value: Record<string, unknown>, keys: string[]) => Object.keys(value).every(key => keys.includes(key));
const invalid = () => new LocalizedError("taskCreation.configurationInvalid");
const stringMap = (value: unknown) => object(value) && Object.entries(value).every(([key, item]) => text(key) && text(item));

function schedule(value: Record<string, unknown>): ScheduleTrigger {
  if (!only(value, ["kind", "frequency", "minute", "time", "days", "cron", "timezone"])) throw invalid();
  if (typeof value.frequency !== "string" || !["minute", "hourly", "daily", "weekdays", "weekly", "custom"].includes(value.frequency)) throw invalid();
  if (!Number.isInteger(value.minute) || Number(value.minute) < 0 || Number(value.minute) > 59) throw invalid();
  if (typeof value.time !== "string" || !/^(?:[01]\d|2[0-3]):[0-5]\d$/.test(value.time)) throw invalid();
  if (!Array.isArray(value.days) || !value.days.every(day => Number.isInteger(day) && day >= 0 && day <= 6)) throw invalid();
  if (value.frequency === "weekly" && !value.days.length) throw invalid();
  if (!text(value.timezone) || typeof value.cron !== "string") throw invalid();
  try { new Intl.DateTimeFormat(undefined, { timeZone: value.timezone }); } catch { throw invalid(); }
  const trigger = value as unknown as ScheduleTrigger;
  const cron = scheduleToCron(trigger);
  if (cronIssue(cron)) throw invalid();
  return { ...trigger, cron };
}

function event(value: Record<string, unknown>): EventTrigger {
  if (!only(value, ["kind", "connectorId", "eventTypes", "subject", "filters", "mapping"]) || !text(value.connectorId)) throw invalid();
  if (!Array.isArray(value.eventTypes) || !value.eventTypes.length || !value.eventTypes.every(text)) throw invalid();
  if (new Set(value.eventTypes).size !== value.eventTypes.length) throw invalid();
  if (value.subject !== undefined && typeof value.subject !== "string") throw invalid();
  if (value.filters !== undefined && (!stringMap(value.filters) || !only(value.filters as Record<string, unknown>, ["branch", "label"]))) throw invalid();
  if (value.mapping !== undefined && !stringMap(value.mapping)) throw invalid();
  return value as unknown as EventTrigger;
}

/** 仅允许创建页面已有的触发类型，禁止模型生成入口密钥或未知合同。 */
export function parseAutomationConfiguration(value: Record<string, unknown>): AutomationCreationConfiguration {
  const result: AutomationCreationConfiguration = {};
  if (value.environmentId !== undefined) {
    if (!text(value.environmentId)) throw invalid();
    result.environmentId = value.environmentId;
  }
  if (value.deliverTo !== undefined) {
    if (value.deliverTo !== null && !text(value.deliverTo)) throw invalid();
    result.deliverTo = value.deliverTo as string | null;
  }
  if (value.trigger !== undefined) {
    if (!object(value.trigger)) throw invalid();
    switch (value.trigger.kind) {
      case "manual": if (!only(value.trigger, ["kind"])) throw invalid(); result.trigger = { kind: "manual" }; break;
      case "schedule": result.trigger = schedule(value.trigger); break;
      case "event": result.trigger = event(value.trigger); break;
      default: throw invalid();
    }
  }
  return result;
}

/** 目录事实必须重新读取；无法读取和目录中没有权限均不能被模型候选绕过。 */
export function validateAutomationConfiguration(plan: AutomationCreationConfiguration, inventory: AutomationConfigurationInventory) {
  if (plan.environmentId && !inventory.environments.some(item => item.id === plan.environmentId)) throw invalid();
  if (plan.deliverTo && !inventory.deliveryTargets.some(item => item.value === plan.deliverTo)) throw invalid();
  const trigger = plan.trigger;
  if (trigger?.kind !== "event") return;
  const connector = inventory.eventConnectors.find(item => item.id === trigger.connectorId && item.ready);
  if (!connector) throw invalid();
  const events = catalogEvents(inventory.eventCatalog, connector.provider);
  if (!trigger.eventTypes.every(type => events.some(item => item.type === type))) throw invalid();
  const fields = new Set(eventMappingFields(events, trigger.eventTypes).map(field => field.name));
  if (Object.values(trigger.mapping ?? {}).some(field => !fields.has(field))) throw invalid();
}
