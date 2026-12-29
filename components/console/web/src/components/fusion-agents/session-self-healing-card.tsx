import { AlertTriangle, ExternalLink, RotateCcw } from "lucide-react";
import { Link } from "react-router-dom";
import type { SessionSelfHealingDiagnosis } from "../../lib/autopilot/session-error";
import { Button } from "../ui/button";
import { useI18n } from "../use-i18n";

export function SessionSelfHealingCard({
  workspaceId,
  diagnosis,
  resolvedEmployeeId,
  currentSessionHref,
  canRetry,
  retryPending,
  onRetry,
}: {
  workspaceId: string;
  diagnosis: SessionSelfHealingDiagnosis;
  resolvedEmployeeId: string;
  currentSessionHref: string;
  canRetry: boolean;
  retryPending: boolean;
  onRetry: () => void;
}) {
  const { t } = useI18n();

  return (
    <section
      role="alert"
      data-slot="session-self-healing-card"
      className="grid gap-3 rounded-lg border border-warning/40 bg-warning-soft p-4"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
            <AlertTriangle className="size-4 shrink-0 text-warning" aria-hidden="true" />
            <span>{t("autopilot.sessionDetail.healTitle")}</span>
          </div>
          <p className="text-xs leading-5 text-foreground">
            {diagnosis.kind === "employee_unauthorized"
              ? t("autopilot.sessionDetail.healEmployeeUnauthorizedDesc", {
                  keys: diagnosis.keys.length > 0 ? ` (${diagnosis.keys.join(", ")})` : "",
                })
              : diagnosis.kind === "shared_key_missing"
                ? t("autopilot.sessionDetail.healSharedKeyMissingDesc", {
                    keys: diagnosis.keys.length > 0 ? ` (${diagnosis.keys.join(", ")})` : "",
                  })
                : diagnosis.kind === "personal_oauth_required"
                  ? t("autopilot.sessionDetail.healPersonalOAuthDesc")
                  : t("autopilot.sessionDetail.healSkillScriptDesc", {
                      script: diagnosis.scriptName ?? "script",
                      exitCode: diagnosis.exitCode ? ` (exit ${diagnosis.exitCode})` : "",
                    })}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {(diagnosis.kind === "employee_unauthorized" || diagnosis.kind === "shared_key_missing") && (
            <Button asChild size="sm">
              <Link
                to={`/w/${encodeURIComponent(workspaceId)}/connectors?scope=shared${
                  resolvedEmployeeId ? `&employeeId=${encodeURIComponent(resolvedEmployeeId)}` : ""
                }&returnTo=${encodeURIComponent(currentSessionHref)}`}
              >
                <span>{t("autopilot.sessionDetail.healGoSharedConnectors")}</span>
                <ExternalLink className="size-3.5" aria-hidden="true" />
              </Link>
            </Button>
          )}
          {diagnosis.kind === "personal_oauth_required" && (
            <Button asChild size="sm">
              <Link
                to={`/w/${encodeURIComponent(workspaceId)}/connectors?scope=personal&returnTo=${encodeURIComponent(currentSessionHref)}`}
              >
                <span>{t("autopilot.sessionDetail.healGoPersonalConnectors")}</span>
                <ExternalLink className="size-3.5" aria-hidden="true" />
              </Link>
            </Button>
          )}
          {diagnosis.kind === "skill_script_failed" && (
            <Button asChild size="sm" variant="outline">
              <Link
                to={
                  resolvedEmployeeId
                    ? `/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(resolvedEmployeeId)}`
                    : `/w/${encodeURIComponent(workspaceId)}/marketplace?type=skill`
                }
              >
                <span>{t("autopilot.sessionDetail.healGoEmployeeSkill")}</span>
                <ExternalLink className="size-3.5" aria-hidden="true" />
              </Link>
            </Button>
          )}
          {canRetry && (
            <Button type="button" size="sm" variant="outline" disabled={retryPending} onClick={onRetry}>
              <RotateCcw className="size-3.5" aria-hidden="true" />
              <span>{t("autopilot.sessionDetail.healRetryTurn")}</span>
            </Button>
          )}
        </div>
      </div>
      <details className="text-xs text-muted-foreground">
        <summary className="cursor-pointer select-none hover:text-foreground">
          {t("autopilot.sessionDetail.errorTechnicalDetails")}
        </summary>
        <pre className="mt-1.5 whitespace-pre-wrap break-all rounded border border-border bg-background/80 p-2 font-mono text-xs text-muted-foreground">
          {diagnosis.technical}
        </pre>
      </details>
    </section>
  );
}
