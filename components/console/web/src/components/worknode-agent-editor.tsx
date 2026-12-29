import { useEffect, useRef, useState, type ReactNode } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { Fingerprint, ShieldCheck, UserRound } from "lucide-react";
import { getEmployeeWorkNodeDefinition, type EmployeeWorkNodeDefinition } from "../lib/http-api";
import { HTTPClientError } from "../lib/http-error";
import { useCurrentIdentity } from "../lib/auth-api";
import type { AgentRuntimeDescriptor, ModelProfile, WorkNodeSubagentSpec } from "../lib/types";
import { employeeCreationHref } from "../lib/employee-creation-return";
import { useI18n } from "./use-i18n";
import { PageField, PageFormGrid, PageSection, PageState } from "./product/page";
import { Button } from "./ui/button";
import { WorkNodeAgentPicker } from "./worknode-agent-picker";

export type WorkNodeAgentValue = {
  employee?: { id: string };
  prompt: string;
  model: string;
  agentRuntime: string;
  skills: string[];
  mcp: string[];
  mcpAllowedTools?: Record<string, string[]>;
  allowSubagents?: boolean;
  subagents?: WorkNodeSubagentSpec[];
  hooks?: unknown[];
  attemptBudget?: Record<string, unknown>;
  interaction?: Record<string, unknown>;
  environment?: unknown[];
  caches?: unknown[];
};

export function hiredAgentPatch(id: string): Partial<WorkNodeAgentValue> {
  return {
    employee: { id },
    prompt: "",
    model: "",
    agentRuntime: "",
    skills: [],
    mcp: [],
    mcpAllowedTools: undefined,
    allowSubagents: false,
    subagents: [],
    hooks: undefined,
    attemptBudget: undefined,
    interaction: undefined,
    environment: [],
    caches: [],
  };
}

export function WorkNodeAgentEditor({
  workspaceId,
  value,
  disabled = false,
  onChange,
  creationKey = "worknode",
  showAgentHeading = true,
}: {
  workspaceId: string;
  value: WorkNodeAgentValue;
  disabled?: boolean;
  requireRuntime?: boolean;
  showAgentHeading?: boolean;
  onChange: (patch: Partial<WorkNodeAgentValue>) => void;
  children?: ReactNode;
  creationKey?: string;
  models?: ModelProfile[];
  runtimes?: AgentRuntimeDescriptor[];
}) {
  const { t } = useI18n();
  const [picker, setPicker] = useState(false);
  const navigate = useNavigate();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const identity = useCurrentIdentity();
  const employeeId = value.employee?.id;

  const employee = useQuery({
    queryKey: ["worknode-employee-definition", identity.data?.userId, workspaceId, employeeId],
    queryFn: () => getEmployeeWorkNodeDefinition(workspaceId, employeeId!),
    enabled: Boolean(employeeId && identity.data),
    retry: false,
  });

  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  const handledCreation = useRef("");
  const created = params.get("createdEmployee");
  const target = params.get("employeeTarget");

  useEffect(() => {
    if (disabled || !created || target !== creationKey) return;
    const intent = JSON.stringify([workspaceId, creationKey, created]);
    if (handledCreation.current === intent) return;
    handledCreation.current = intent;
    onChangeRef.current(hiredAgentPatch(created));
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous);
        for (const key of ["createdEmployee", "createdEmployeeRevision", "employeeTarget"]) next.delete(key);
        return next;
      },
      { replace: true },
    );
  }, [created, target, creationKey, disabled, workspaceId, setParams]);

  const unavailableEmployee =
    employee.error instanceof HTTPClientError &&
    (employee.error.status === 404 ||
      employee.error.status === 409 ||
      employee.error.status === 403 ||
      ["employee.not_found", "employee.not_ready", "auth.forbidden"].includes(employee.error.code));

  const hasLegacyInlineSpec = !employeeId && Boolean(value.prompt.trim());

  return (
    <div className="grid min-w-0 gap-5" data-slot="worknode-agent-editor">
      <PageSection
        title={showAgentHeading ? t("workflow.agent.employee") : undefined}
        actions={
          !disabled ? (
            <div className="flex gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => navigate(employeeCreationHref(workspaceId, location.pathname + location.search, creationKey))}
              >
                {t("automation.hub.create")}
              </Button>
              <Button type="button" size="sm" variant="outline" onClick={() => setPicker(true)}>
                {t(employeeId ? "workflow.agent.change" : "automation.hub.select")}
              </Button>
            </div>
          ) : undefined
        }
      >
        {employeeId ? (
          <>
            {employee.isPending || identity.isPending ? (
              <PageState kind="loading" title={t("workflow.agent.loading")} />
            ) : employee.isError && unavailableEmployee ? (
              <PageState
                kind="error"
                title={t("workflow.agent.unavailableTitle")}
                description={t("workflow.agent.unavailableDescription")}
                action={
                  !disabled ? (
                    <Button type="button" variant="outline" onClick={() => setPicker(true)}>
                      {t("workflow.agent.change")}
                    </Button>
                  ) : undefined
                }
              />
            ) : employee.isError || identity.isError ? (
              <PageState
                kind="error"
                title={t("workflow.agent.loadFailure")}
                action={
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() => {
                      void identity.refetch();
                      void employee.refetch();
                    }}
                  >
                    {t("workflow.agent.retry")}
                  </Button>
                }
              />
            ) : (
              employee.data && <EmployeeDefinition definition={employee.data} />
            )}
            <p className="mt-4 flex gap-2 text-xs leading-5 text-muted-foreground">
              <ShieldCheck className="mt-0.5 size-4 shrink-0" />
              {t("workflow.agent.readOnly")}
            </p>
          </>
        ) : hasLegacyInlineSpec ? (
          <div className="grid gap-3">
            {!disabled && (
              <p className="text-xs text-muted-foreground">{t("workflow.agent.legacyInlineHint")}</p>
            )}
            <PageFormGrid columns={1}>
              <PageField label={t("workflow.interface.model")}>{value.model}</PageField>
              <PageField label={t("automation.hub.instructions")}>
                <p className="whitespace-pre-wrap text-xs">{value.prompt}</p>
              </PageField>
            </PageFormGrid>
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">{t("workflow.agent.employeeHint")}</p>
        )}
      </PageSection>

      {picker && (
        <WorkNodeAgentPicker
          workspaceId={workspaceId}
          current={employeeId}
          onClose={() => setPicker(false)}
          onAssign={(id) => {
            if (!disabled) {
              onChange(hiredAgentPatch(id));
              setPicker(false);
            }
          }}
        />
      )}
    </div>
  );
}

function EmployeeDefinition({ definition }: { definition: EmployeeWorkNodeDefinition }) {
  const { t } = useI18n();
  return (
    <div className="grid min-w-0 gap-3">
      <div className="flex items-center gap-3">
        <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-muted">
          <UserRound className="size-5 text-muted-foreground" />
        </span>
        <strong className="min-w-0 break-words text-sm">{definition.displayName}</strong>
      </div>
      <PageFormGrid>
        <PageField label={t("workflow.interface.model")}>
          <code className="break-all text-xs">{definition.spec.model}</code>
        </PageField>
        <PageField label="Agent CLI">
          <code className="text-xs">{definition.spec.agentRuntime}</code>
        </PageField>
      </PageFormGrid>
      <div className="flex flex-wrap gap-1.5">
        {[...definition.spec.skills, ...definition.spec.mcp].map((reference) => (
          <span key={reference} className="max-w-full break-all rounded bg-muted px-2 py-1 text-3xs text-muted-foreground">
            {reference}
          </span>
        ))}
      </div>
      <p className="flex items-start gap-1.5 text-3xs leading-5 text-muted-foreground">
        <Fingerprint className="mt-0.5 size-3 shrink-0" />
        {t("workflow.agent.frozen", {})}
      </p>
    </div>
  );
}
