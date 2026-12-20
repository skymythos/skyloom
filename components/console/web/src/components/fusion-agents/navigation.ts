import { Activity, Bot, Layers3, LayoutDashboard, MessageSquare, PlugZap, Workflow } from "lucide-react";
import type { Translator } from "../../lib/i18n";
import type { ContextNavigationGroup } from "../product-shell";

/** Autopilot 的侧边导航，分为 Managed Agents、Automation 与共享资源三大类。 */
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
    label: t("autopilot.nav.automationGroup"),
    labelEn: t("autopilot.nav.automationGroup"),
    description: t("autopilot.nav.automationGroupHint"),
    descriptionEn: t("autopilot.nav.automationGroupHint"),
    items: [
      { id: "agents-flows", label: t("autopilot.nav.automations"), labelEn: t("autopilot.nav.automations"), path: "agents/flows", icon: Workflow },
      { id: "agents-runs", label: t("agents.term.runs"), labelEn: t("agents.term.runs"), path: "agents/runs", icon: Activity },
    ],
  },
  {
    label: t("autopilot.nav.observeGroup"),
    labelEn: t("autopilot.nav.observeGroup"),
    description: t("autopilot.nav.observeGroupHint"),
    descriptionEn: t("autopilot.nav.observeGroupHint"),
    items: [
      { id: "cowork-dashboard", label: t("agents.term.usage"), labelEn: t("agents.term.usage"), path: "cowork/dashboard", icon: LayoutDashboard },
    ],
  },
  {
    label: t("autopilot.nav.sharedGroup"),
    labelEn: t("autopilot.nav.sharedGroup"),
    description: t("autopilot.nav.sharedGroupHint"),
    descriptionEn: t("autopilot.nav.sharedGroupHint"),
    items: [
      { id: "agents-environments", label: t("agents.term.environments"), labelEn: t("agents.term.environments"), path: "agents/environments", icon: Layers3 },
      { id: "agents-connections", label: t("automation.notify.connections"), labelEn: t("automation.notify.connections"), path: "agents/connections", icon: PlugZap },
    ],
  },
];
