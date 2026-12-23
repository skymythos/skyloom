import { ShieldCheck } from "lucide-react";
import { useI18n } from "../components/use-i18n";
import { PageSection } from "../components/product/page";
import {
  AgentCapabilitySelect,
  StackedCapabilitySelectors,
  capabilityReferenceKey,
  sameCapabilityReference,
  type CapabilitySelectionProps,
} from "../components/capability-multi-select";
import { useAgentCapabilityCatalog } from "./agent-capability-data";

export { AgentCapabilitySelect, capabilityReferenceKey, sameCapabilityReference };

export function AgentCreateCapabilities({ workspaceId, ...props }: CapabilitySelectionProps & { workspaceId: string }) {
  const { t } = useI18n();
  const catalog = useAgentCapabilityCatalog(workspaceId);
  const required = (catalog.data ?? []).filter(
    option =>
      option.personalParametersRequired &&
      option.reference &&
      props.value.some(ref => capabilityReferenceKey(ref) === capabilityReferenceKey(option.reference!)),
  );
  return (
    <PageSection
      title={
        <>
          {t("agentCreate.capabilities")} <span className="ml-2 text-xs font-normal text-muted-foreground">{t("agentCreate.optional")}</span>
        </>
      }
      description={t("agentCreate.capabilityDescription")}
    >
      <StackedCapabilitySelectors
        options={catalog.data ?? []}
        loading={catalog.isPending}
        failed={catalog.isError}
        onRetry={() => void catalog.refetch()}
        idPrefix="agent-capability"
        mcpHint={
          required.length > 0 ? (
            <span className="text-warning">
              {required.map(option => option.displayName).join("、")} · {t("agentCreate.parametersRequired")}
            </span>
          ) : undefined
        }
        {...props}
      />
      <p className="mt-4 flex items-start gap-1.5 text-2xs leading-5 text-muted-foreground">
        <ShieldCheck aria-hidden="true" className="mt-0.5 size-3 shrink-0" />
        {t("agentCreate.capabilityHint")}
      </p>
    </PageSection>
  );
}
