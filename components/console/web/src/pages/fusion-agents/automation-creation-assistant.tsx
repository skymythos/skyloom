import { useMemo, useRef, useState, type ReactNode } from "react";
import { CreationModeCapsule, StandaloneCreationStageOne } from "../../components/resource-creation-stage-one";
import { TaskCreationAssistant } from "../../components/task-creation-assistant";
import { useHasTaskCreationStageOneHost } from "../../components/task-creation-context";
import { PageBackLink } from "../../components/product/page";
import { useAgentsScope, useConnectorEventCatalog, useDeliveryTargets, useEnvironments, useEventConnectors } from "../../lib/fusion-agents/api-context";
import { listPublishedManagedAgents, usePublishedManagedAgents } from "../../lib/autopilot/queries";
import { automationCreationPatch, parseAutomationCreationSource } from "../../lib/fusion-agents/automation-creation";
import { validateAutomationConfiguration } from "../../lib/fusion-agents/automation-creation-config";
import { flowEnvironments, flowIssues } from "../../lib/fusion-agents/flow-rules";
import { browserTimeZone, newSchedule } from "../../lib/fusion-agents/schedule";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { useI18n } from "../../components/use-i18n";
import { LocalizedError } from "../../lib/i18n-errors";
import { useOnboardingScope } from "../use-onboarding-scope";
import type { AssistantCreationStageOneConfig } from "../workspace-chat-page";
import type { NewFlowCreationStage } from "./flow-draft";

/** 与左侧草稿共享上下文；Stage 1 默认由 Assistant 对话优先引导，切到表单后不再展示胶囊。 */
export function AutomationCreationAssistant({
  flow,
  disabled,
  stage = "form",
  backTo,
  onEnterManual,
  onReturnToAssistant,
  onApplied,
  update,
  children,
}: {
  flow: FlowDefinition;
  disabled: boolean;
  stage?: NewFlowCreationStage;
  backTo?: string;
  onEnterManual?: () => void;
  onReturnToAssistant?: () => void;
  onApplied?: () => void;
  update: (patch: Partial<FlowDefinition>) => void;
  children: ReactNode;
}) {
  const { api } = useAgentsScope();
  const { t } = useI18n();
  const hasStageOneHost = useHasTaskCreationStageOneHost();
  const [stageOneElement, setStageOneElement] = useState<HTMLElement | null>(null);
  const configurationInventory = useAutomationConfiguration(flow);
  const bind = useOnboardingScope(`${flow.workspaceId}:${flow.id}:automation-creation`);
  const source = JSON.stringify({
    authoringVersion: 2,
    name: flow.name,
    description: flow.description,
    mode: flow.mode,
    steps: flow.steps.map(({ id, name, task, managedAgentRef, dependsOn }) => ({ id, name, task, managedAgentRef, dependsOn })),
    environmentId: flow.environmentId,
    trigger: flow.trigger,
    deliverTo: flow.deliverTo,
    policy: flow.policy,
  });
  const fingerprint = JSON.stringify({ id: flow.id, workspaceId: flow.workspaceId, name: flow.name, description: flow.description, mode: flow.mode, steps: flow.steps, environmentId: flow.environmentId, trigger: flow.trigger, deliverTo: flow.deliverTo, policy: flow.policy, notifications: flow.notifications, repositories: flow.repositories, stateBinding: flow.stateBinding, notifyOnProgressOnly: flow.notifyOnProgressOnly });
  const current = useRef({ fingerprint, flow }); current.current = { fingerprint, flow };

  const apply = async (value: string) => {
    const guard = bind();
    const expected = current.current.fingerprint;
    const plan = parseAutomationCreationSource(value);
    const agents = plan.steps.some((step) => step.managedAgentRef) ? await listPublishedManagedAgents(flow.workspaceId) : [];
    guard();
    if (current.current.fingerprint !== expected) throw new LocalizedError("taskCreation.stale");
    const patch = automationCreationPatch(plan, agents, current.current.flow.steps);
    if (plan.environmentId !== undefined || plan.trigger !== undefined || plan.deliverTo !== undefined) {
      const event = plan.trigger?.kind === "event";
      const capabilities = await api.listCapabilities([]);
      const [environments, targets, connectors, catalog] = await Promise.all([
        api.listEnvironments(capabilities), plan.deliverTo ? api.listDeliveryTargets() : Promise.resolve([]),
        event ? api.listEventConnectors() : Promise.resolve([]), event ? api.getConnectorEventCatalog() : Promise.resolve(undefined),
      ]);
      guard();
      if (current.current.fingerprint !== expected) throw new LocalizedError("taskCreation.stale");
      const available = flowEnvironments(environments, flow.workspaceId);
      validateAutomationConfiguration(plan, { environments: available, deliveryTargets: targets, eventConnectors: connectors, eventCatalog: catalog });
      const issues = flowIssues({ ...current.current.flow, ...patch }, available, capabilities, t);
      const issuesWithBindings = issues.filter((issue) => !issue.stepId || patch.steps.find((step) => step.id === issue.stepId)?.managedAgentRef);
      if (issuesWithBindings.length) throw new LocalizedError("taskCreation.configurationIssue", { reason: issuesWithBindings[0].message });
    }
    update(patch);
  };

  const stageOneConfig = useMemo<AssistantCreationStageOneConfig | undefined>(() => {
    if (stage !== "assistant" || !onEnterManual) return undefined;
    return {
      title: t("agents.flows.creationStageOneTitle"),
      subtitle: t("agents.flows.creationStageOneSubtitle"),
      composerHeader: <CreationModeCapsule onManualCreate={onEnterManual} />,
      suggestions: [
        t("agents.flows.creationSuggestion1"),
        t("agents.flows.creationSuggestion2"),
        t("agents.flows.creationSuggestion3"),
      ],
      manualLabel: t("agents.flows.creationModeForm"),
      hideManualFooter: true,
      onManualCreate: onEnterManual,
    };
  }, [stage, onEnterManual, t]);

  const stageOneSurface = stageOneConfig ? (
    hasStageOneHost ? (
      <div className="flex min-h-0 flex-1 flex-col">
        {backTo && (
          <div className="mb-2">
            <PageBackLink to={backTo}>{t("agents.flows.productName")}</PageBackLink>
          </div>
        )}
        <div ref={setStageOneElement} data-slot="resource-creation-stage-one" className="flex min-h-96 min-w-0 flex-1 flex-col" />
      </div>
    ) : (
      <StandaloneCreationStageOne
        config={stageOneConfig}
        back={{ label: t("agents.flows.productName"), to: backTo ?? ".." }}
        placeholder={t("agents.flows.creationStandaloneHint")}
      />
    )
  ) : (
    <>
      {onReturnToAssistant && (
        <div className="mb-3 flex justify-end" data-slot="automation-form-mode-capsule">
          <CreationModeCapsule value="form" onValueChange={(next) => { if (next === "assistant") onReturnToAssistant(); }} />
        </div>
      )}
      {children}
    </>
  );

  return (
    <TaskCreationAssistant
      key={flow.id}
      workspaceId={flow.workspaceId}
      kind="automation"
      draftKey={flow.id}
      source={source}
      revisionFingerprint={fingerprint}
      configurationInventory={configurationInventory}
      scope="workspace_private"
      disabled={disabled}
      stageOneElement={stageOneElement}
      stageOneConfig={stageOneConfig}
      onApplied={onApplied}
      onSource={apply}
    >
      {stageOneSurface}
    </TaskCreationAssistant>
  );
}

/** 只交给助手可选择的名称和标识，不包含环境值、Webhook密钥或授权凭据。 */
function useAutomationConfiguration(flow: FlowDefinition) {
  const environments = useEnvironments();
  const targets = useDeliveryTargets();
  const connectors = useEventConnectors();
  const catalog = useConnectorEventCatalog();
  const published = usePublishedManagedAgents(flow.workspaceId);
  const timezone = flow.trigger.kind === "schedule" ? flow.trigger.timezone : browserTimeZone();
  return {
    publishedAgents: { status: published.status, items: (published.data ?? [])
      .filter((item) => item.compatibility === "available")
      .map(({ agentId, version, name, environmentId }) => ({ agentId, version, name, environmentId })) },
    timezone, scheduleDefaults: newSchedule(timezone), repositories: flow.repositories ?? [],
    environments: { status: environments.status, items: flowEnvironments(environments.data ?? [], flow.workspaceId).map(({ id, name, scope, workspaceId }) => ({ id, name, scope, workspaceId })) },
    deliveryTargets: { status: targets.status, items: targets.data ?? [] },
    eventConnectors: { status: connectors.status, items: connectors.data ?? [] },
    eventCatalog: { status: catalog.status, providers: catalog.data?.providers ?? [] },
  };
}
