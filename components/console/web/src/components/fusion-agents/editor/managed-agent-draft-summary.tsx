import type { AutopilotManagedAgent } from "../../../api/generated/models";
import { useI18n } from "../../use-i18n";

export function ManagedAgentDraftSummary({ draft }: { draft: AutopilotManagedAgent }) {
  const { t } = useI18n();
  const activeChannelLabels = [
    ...(draft.channels.openApiEnabled ? [t("autopilot.agents.channelOpenAPI")] : []),
    ...(draft.channels.imBindings ?? []).filter((b) => b.enabled).map((b) => b.provider),
  ];

  return (
    <span className="text-xs text-muted-foreground">
      {t("autopilot.editor.footerSummary", {
        skills: draft.skills?.length ?? 0,
        mcps: draft.mcpBindings?.length ?? 0,
        channels: activeChannelLabels.join(" / ") || t("autopilot.agents.channelNone"),
      })}
    </span>
  );
}
