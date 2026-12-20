import { LocalizedError } from "../i18n-errors";
import type { FlowDefinition, FlowStep, ManagedAgentReference } from "./contract";

export interface PublishedAgentVersionSummary {
  agentId: string;
  name: string;
  version: number;
  executionDigest?: string;
  compatibility?: string;
}
import { bindSteps, newStep } from "./flow-rules";
import { parseAutomationConfiguration, type AutomationCreationConfiguration } from "./automation-creation-config";

type PlannedStep = {
  id: string;
  name: string;
  task: string;
  managedAgentRef?: ManagedAgentReference;
  dependsOn: string[];
};
export type AutomationCreationPlan = { name: string; description?: string; mode: "single" | "multi"; steps: PlannedStep[] } & AutomationCreationConfiguration;
const object = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);
const text = (value: unknown): value is string => typeof value === "string" && !!value.trim();
const only = (value: Record<string, unknown>, keys: string[]) => Object.keys(value).every(key => keys.includes(key));
const invalid = () => new LocalizedError("taskCreation.invalidSuggestion");
function plannedStep(value: unknown): PlannedStep {
  if (!object(value) || !only(value, ["id", "name", "task", "managedAgentRef", "dependsOn"])) throw invalid();
  if (!text(value.id) || !/^[a-zA-Z][a-zA-Z0-9_-]{0,63}$/.test(value.id) || !text(value.name) || !text(value.task)) throw invalid();
  if (!Array.isArray(value.dependsOn) || !value.dependsOn.every(text) || new Set(value.dependsOn).size !== value.dependsOn.length) throw invalid();
  const ref = value.managedAgentRef;
  if (ref !== undefined && (!object(ref) || !only(ref, ["agentId", "version"]) || !text(ref.agentId) || !Number.isSafeInteger(ref.version) || Number(ref.version) < 1)) throw invalid();
  const managedAgentRef = object(ref) && typeof ref.agentId === "string" && typeof ref.version === "number"
    ? { agentId: ref.agentId, version: ref.version }
    : undefined;
  return { id: value.id, name: value.name, task: value.task, managedAgentRef, dependsOn: value.dependsOn };
}

function validateGraph(steps: PlannedStep[]) {
  const ids = new Set(steps.map(step => step.id));
  if (ids.size !== steps.length || new Set(steps.map(step => step.name)).size !== steps.length) throw invalid();
  if (steps.some(step => step.dependsOn.some(id => !ids.has(id) || id === step.id))) throw invalid();
  const visited = new Set<string>();
  while (visited.size < steps.length) {
    const next = steps.filter(step => !visited.has(step.id) && step.dependsOn.every(id => visited.has(id)));
    if (!next.length) throw invalid();
    next.forEach(step => visited.add(step.id));
  }
}

export function parseAutomationCreationSource(source: string): AutomationCreationPlan {
  let value: unknown;
  try { value = JSON.parse(source); } catch { throw invalid(); }
  if (!object(value) || !only(value, ["authoringVersion", "name", "description", "mode", "steps", "environmentId", "trigger", "deliverTo"]) || !text(value.name)) throw invalid();
  if (value.authoringVersion !== undefined && value.authoringVersion !== 2) throw invalid();
  if (value.description !== undefined && typeof value.description !== "string") throw invalid();
  if ((value.mode !== "single" && value.mode !== "multi") || !Array.isArray(value.steps) || !value.steps.length || value.steps.length > 100) throw invalid();
  const steps = value.steps.map(plannedStep);
  if ((value.mode === "single") !== (steps.length === 1)) throw invalid();
  validateGraph(steps);
  return { name: value.name, ...(typeof value.description === "string" ? { description: value.description } : {}), mode: value.mode, steps, ...parseAutomationConfiguration(value) };
}

export function automationCreationPatch(
  plan: AutomationCreationPlan,
  agents: readonly PublishedAgentVersionSummary[],
  previous: readonly FlowStep[] = [],
): Pick<FlowDefinition, "authoringVersion" | "name" | "mode" | "steps"> & { description?: string } & AutomationCreationConfiguration {
  const steps = plan.steps.map(({ id, name, task, dependsOn, managedAgentRef }) => {
    const prev = previous.find((item) => item.id === id);
    const agent = managedAgentRef && agents.find((item) =>
      item.agentId === managedAgentRef.agentId && item.version === managedAgentRef.version && item.compatibility === "available",
    );
    if (managedAgentRef && !agent) throw new LocalizedError("automation.managedAgent.unavailable");
    return newStep(id, name, {
      ...prev,
      name,
      task,
      dependsOn,
      managedAgentRef,
      agentName: agent?.name,
    });
  });
  return {
    authoringVersion: 2,
    name: plan.name,
    ...(plan.description !== undefined ? { description: plan.description } : {}),
    mode: plan.mode,
    steps: bindSteps(steps),
    ...parseAutomationConfiguration(plan),
  };
}
