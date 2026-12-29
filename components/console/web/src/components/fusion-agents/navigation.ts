import { Bot, Layers3, LayoutDashboard, MessageSquare } from "lucide-react";
import type { Translator } from "../../lib/i18n";
import type { ContextNavigationGroup } from "../product-shell";

export const fusionAgentsNavigation = (t: Translator): ContextNavigationGroup[] => [
  {
    label: t("autopilot.nav.managedGroup"),
    labelEn: t("autopilot.nav.managedGroup"),
    description: t("autopilot.nav.managedGroupHint"),
    descriptionEn: t("autopilot.nav.managedGroupHint"),
    items: [
      { id: "agents-managed", label: t("autopilot.nav.managedAgents"), labelEn: t("autopilot.nav.managedAgents"), path: "agents/managed", icon: Bot },
      { id: "agents-sessions", label: t("autopilot.nav.sessions"), labelEn: t("autopilot.nav.sessions"), path: "agents/sessions", icon: MessageSquare },
    ],
  },
  {
    label: t("autopilot.nav.sharedGroup"),
    labelEn: t("autopilot.nav.sharedGroup"),
    description: t("autopilot.nav.sharedGroupHint"),
    descriptionEn: t("autopilot.nav.sharedGroupHint"),
    items: [
      { id: "cowork-dashboard", label: t("agents.term.usage"), labelEn: t("agents.term.usage"), path: "cowork/dashboard", icon: LayoutDashboard },
      { id: "agents-environments", label: t("agents.term.environments"), labelEn: t("agents.term.environments"), path: "agents/environments", icon: Layers3 },
    ],
  },
];
