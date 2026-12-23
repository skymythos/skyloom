import type { Translator } from "../lib/i18n";
import { useI18n } from "./use-i18n";
import type { LucideIcon } from "lucide-react";
import { CheckCircle2, CircleHelp, CirclePlus, CircleStop, LoaderCircle, RotateCcw, TriangleAlert } from "lucide-react";
import type { DevelopmentEnvironment, ManagedDevelopmentService } from "../lib/types";

type SandboxHealth = "healthy" | "abnormal" | "checking" | "unknown" | "stopped" | "uncreated" | "recovering";

type HealthPresentation = {
  state: SandboxHealth;
  shortLabel: [string, string];
  fullLabel: [string, string];
  Icon: LucideIcon;
  className: string;
  dotClassName: string;
};

const presentations: (t: Translator) => Record<SandboxHealth, HealthPresentation> = (t: Translator) => ({
  healthy: { state: "healthy", shortLabel: [t("catalog.sandboxHealthIndicator.healthy"), "Healthy"], fullLabel: [t("catalog.sandboxHealthIndicator.sandboxHealth"), "Sandbox is healthy"], Icon: CheckCircle2, className: "bg-success-soft text-foreground", dotClassName: "bg-success" },
  abnormal: { state: "abnormal", shortLabel: [t("catalog.sandboxHealthIndicator.error"), "Issue"], fullLabel: [t("catalog.sandboxHealthIndicator.sandboxStatusError"), "Sandbox has an issue"], Icon: TriangleAlert, className: "bg-destructive-soft text-destructive", dotClassName: "bg-destructive" },
  checking: { state: "checking", shortLabel: [t("catalog.sandboxHealthIndicator.checking"), "Checking"], fullLabel: [t("catalog.sandboxHealthIndicator.checkingSandboxStatus"), "Sandbox status is being checked"], Icon: LoaderCircle, className: "bg-warning-soft text-foreground", dotClassName: "bg-warning motion-safe:animate-pulse" },
  unknown: { state: "unknown", shortLabel: [t("catalog.sandboxHealthIndicator.unknown"), "Unknown"], fullLabel: [t("catalog.sandboxHealthIndicator.sandboxStatusUnknown"), "Sandbox status is unknown"], Icon: CircleHelp, className: "bg-muted text-muted-foreground", dotClassName: "bg-muted-foreground" },
  stopped: { state: "stopped", shortLabel: [t("catalog.sandboxHealthIndicator.stopped"), "Stopped"], fullLabel: [t("catalog.sandboxHealthIndicator.sandboxStopped"), "Sandbox is stopped"], Icon: CircleStop, className: "bg-muted text-muted-foreground", dotClassName: "bg-muted-foreground" },
  uncreated: { state: "uncreated", shortLabel: [t("catalog.sandboxHealthIndicator.notCreated"), "Not created"], fullLabel: [t("catalog.sandboxHealthIndicator.sandboxNotCreatedYet"), "Sandbox has not been created"], Icon: CirclePlus, className: "bg-muted text-muted-foreground", dotClassName: "bg-muted-foreground" },
  recovering: { state: "recovering", shortLabel: [t("catalog.sandboxHealthIndicator.recovering"), "Recovering"], fullLabel: [t("catalog.sandboxHealthIndicator.sandboxIsRecovering"), "Sandbox is in its recovery period"], Icon: RotateCcw, className: "bg-muted text-muted-foreground", dotClassName: "bg-warning" },
});

const freshnessWindowMs = 45_000;

function isFresh(value: string | undefined, now: number) {
  if (!value) return false;
  const checkedAt = Date.parse(value);
  return Number.isFinite(checkedAt) && checkedAt <= now && now - checkedAt <= freshnessWindowMs;
}

function requiredServices(environment: DevelopmentEnvironment) {
  const byID = new Map((environment.managedServices ?? []).map((service) => [service.id, service]));
  const ids: Array<"workspace-api" | "terminal"> = ["workspace-api", "terminal"];
  return ids.map((id) => byID.get(id));
}

export function resolveSandboxHealth(environment: DevelopmentEnvironment | undefined, pending: boolean, failed: boolean, now = Date.now()): SandboxHealth {
  if (failed) return "unknown";
  if (pending && !environment) return "checking";
  if (!environment) return "uncreated";
  if (environment.deletedAt || environment.status === "deleted") return "recovering";
  if (["failed", "recovery_failed", "legacy_unrecoverable"].includes(environment.status)) return "abnormal";
  if (environment.desiredState === "stopped" || environment.status === "stopped") return "stopped";
  if (!environment.ready) return ["pending", "creating", "starting"].includes(environment.status) ? "checking" : "unknown";

  const services = requiredServices(environment);
  const presentServices = services.filter((service): service is ManagedDevelopmentService => Boolean(service));
  if (presentServices.some((service) => service.health.state === "unhealthy" && isFresh(service.health.checkedAt, now))) return "abnormal";
  if (services.some((service) => !service)) return "unknown";
  if (presentServices.every((service) => service.health.state === "healthy" && isFresh(service.health.checkedAt, now))) return "healthy";
  if (presentServices.some((service) => service.health.state === "checking" && isFresh(service.health.checkedAt, now))) return "checking";
  return "unknown";
}

export function SandboxHealthIndicator({ environment, pending, failed, en, variant = "badge" }: { environment?: DevelopmentEnvironment; pending: boolean; failed: boolean; en: boolean; variant?: "badge" | "dot" }) { const { t } = useI18n();
  const presentation = presentations(t)[resolveSandboxHealth(environment, pending, failed)];
  const index = en ? 1 : 0;
  const { Icon } = presentation;
  const fullLabel = presentation.fullLabel[index];

  if (variant === "dot") {
    return (
      <span data-slot="sandbox-health-indicator" role="img" aria-label={fullLabel} title={fullLabel} className="ml-auto inline-flex shrink-0 items-center gap-1.5 text-2xs font-normal leading-none text-muted-foreground">
        <span aria-hidden="true" className={`size-1.5 rounded-full ${presentation.dotClassName}`} />
        <span>{presentation.shortLabel[index]}</span>
      </span>
    );
  }

  return <span data-slot="sandbox-health-indicator" role="img" aria-label={fullLabel} title={fullLabel} className={`ml-auto inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-1 text-2xs font-medium leading-none ${presentation.className}`}><Icon size={12} aria-hidden="true" className={presentation.state === "checking" ? "text-warning motion-safe:animate-spin" : presentation.state === "healthy" ? "text-success" : undefined} /><span>{presentation.shortLabel[index]}</span></span>;
}
