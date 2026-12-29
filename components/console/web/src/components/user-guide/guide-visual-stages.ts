import type { MessageKey, Translator } from "../../lib/i18n";
import type { AnimationScene, GuideRouteKey, GuideStepBlueprint } from "./guide-catalog";

export type VisualStageKind =
  | "managed"
  | "personalSched"
  | "multiStepTasks"
  | "employees"
  | "marketplace";

export type VisualStageIconKind = "feishu" | "schedule" | "webhook" | "employee" | "mcp" | "skill";

export interface VisualStageFrameSpec {
  icon: VisualStageIconKind;
  source: string;
  output: string;
}

export interface VisualStageConfig {
  centerTitle: string;
  centerBadge: string;
  frames: [VisualStageFrameSpec, VisualStageFrameSpec, VisualStageFrameSpec];
}

export const FIRST_VISIT_AUTO_GUIDE_ROUTES = new Set<GuideRouteKey>([
  "managed-agents-list",
  "skybot-schedules",
  "tasks-hub",
  "employees-detail",
  "marketplace-hub",
]);

export type SectionGuideId =
  | "chat-modes"
  | "flow-task"
  | "flow-place"
  | "flow-trigger"
  | "flow-policy";

export interface SectionGuideSpec {
  id: SectionGuideId;
  title: string;
  summary: string;
  scene: AnimationScene;
  initialFrame: number;
  steps: GuideStepBlueprint[];
}

const VISUAL_STAGE_ICONS: Record<VisualStageKind, [VisualStageIconKind, VisualStageIconKind, VisualStageIconKind]> = {
  managed: ["feishu", "schedule", "webhook"],
  personalSched: ["schedule", "schedule", "schedule"],
  multiStepTasks: ["employee", "employee", "skill"],
  employees: ["employee", "skill", "mcp"],
  marketplace: ["mcp", "skill", "employee"],
};

export function getVisualStageConfig(stage: VisualStageKind, t: Translator): VisualStageConfig {
  const icons = VISUAL_STAGE_ICONS[stage];
  return {
    centerTitle: t(`userGuide.visual.${stage}.center` as MessageKey),
    centerBadge: t(`userGuide.visual.${stage}.badge` as MessageKey),
    frames: [0, 1, 2].map((idx) => ({
      icon: icons[idx],
      source: t(`userGuide.visual.${stage}.f${idx + 1}.src` as MessageKey),
      output: t(`userGuide.visual.${stage}.f${idx + 1}.out` as MessageKey),
    })) as [VisualStageFrameSpec, VisualStageFrameSpec, VisualStageFrameSpec],
  };
}

export const PLATFORM_TOUR_BLUEPRINTS: readonly GuideStepBlueprint[] = [
  {
    selector: "",
    mode: "dialog",
    placement: "center",
    titleKey: "userGuide.platform.step1.title",
    descKey: "userGuide.platform.step1.desc",
    scene: "platform-overview",
    initialFrame: 0,
  },
  {
    selector: '[data-slot="primary-navigation"] a[href*="/chat"], [data-slot="primary-navigation"] a',
    mode: "popup",
    placement: "bottom",
    highlightPadding: 6,
    titleKey: "userGuide.platform.step2.title",
    descKey: "userGuide.platform.step2.desc",
    scene: "chat",
    initialFrame: 0,
    cues: ["userGuide.cue.chatSlash", "userGuide.cue.chatMention", "userGuide.cue.chatProjects"],
  },
  {
    selector: '[data-slot="primary-navigation"] a[href*="/my-ai"], [data-slot="primary-navigation"] a',
    mode: "popup",
    placement: "bottom",
    highlightPadding: 6,
    titleKey: "userGuide.platform.step3.title",
    descKey: "userGuide.platform.step3.desc",
    scene: "employees",
    initialFrame: 0,
    cues: ["userGuide.cue.skybotRoot", "userGuide.cue.employeesHired", "userGuide.cue.employeesMarket"],
  },
  {
    selector: '[data-slot="primary-navigation"] a[href*="/agents"], [data-slot="primary-navigation"] a',
    mode: "popup",
    placement: "bottom",
    highlightPadding: 6,
    titleKey: "userGuide.platform.step4.title",
    descKey: "userGuide.platform.step4.desc",
    scene: "flow-editor",
    initialFrame: 1,
    cues: ["userGuide.cue.flowModes", "userGuide.cue.flowTriggers", "userGuide.cue.flowSavePublish"],
  },
  {
    selector: '[data-slot="primary-navigation"] a[href*="/knowledge"], [data-slot="primary-navigation"] a[href*="/marketplace"]',
    mode: "popup",
    placement: "bottom",
    highlightPadding: 6,
    titleKey: "userGuide.platform.step5.title",
    descKey: "userGuide.platform.step5.desc",
    scene: "knowledge",
    initialFrame: 0,
    cues: ["userGuide.cue.knowledgeSearch", "userGuide.cue.marketplaceCatalog"],
  },
  {
    selector: '[data-slot="shell-account-trigger"], [data-tour="sandbox"], [data-guide-toggle="page"]',
    mode: "popup",
    placement: "right-bottom",
    highlightPadding: 6,
    titleKey: "userGuide.platform.step6.title",
    descKey: "userGuide.platform.step6.desc",
    scene: "sandbox",
    initialFrame: 0,
    cues: ["userGuide.cue.shellQuickAccess", "userGuide.cue.pageGuideBtn"],
  },
];

export function getSectionGuideSpec(sectionId: SectionGuideId, t: Translator): SectionGuideSpec {
  const map: Record<SectionGuideId, SectionGuideSpec> = {
    "chat-modes": {
      id: "chat-modes",
      title: t("userGuide.section.chatModes.title"),
      summary: t("userGuide.section.chatModes.summary"),
      scene: "chat",
      initialFrame: 0,
      steps: [
        {
          selector: '[data-slot="chat-composer"], [data-slot="workspace-chat-empty-composer"], [data-slot="chat-composer-dock"]',
          mode: "popup",
          placement: "top",
          highlightPadding: 8,
          titleKey: "userGuide.section.chatModes.s1.title",
          descKey: "userGuide.section.chatModes.s1.desc",
          scene: "chat",
          initialFrame: 0,
          cues: ["userGuide.cue.chatSlash", "userGuide.cue.chatMention", "userGuide.cue.chatApprovalMode"],
        },
        {
          selector: '[data-slot="chat-header-tools"], [data-slot="chat-header"]',
          mode: "popup",
          placement: "bottom-right",
          highlightPadding: 6,
          titleKey: "userGuide.section.chatModes.s2.title",
          descKey: "userGuide.section.chatModes.s2.desc",
          scene: "chat",
          initialFrame: 2,
          cues: ["userGuide.cue.chatLive", "userGuide.cue.chatCollabWorkspace"],
        },
      ],
    },
    "flow-task": {
      id: "flow-task",
      title: t("userGuide.section.flowTask.title"),
      summary: t("userGuide.section.flowTask.summary"),
      scene: "flow-editor",
      initialFrame: 1,
      steps: [
        {
          selector: '[data-section-id="flow-task"]',
          mode: "popup",
          placement: "bottom-left",
          highlightPadding: 6,
          titleKey: "userGuide.section.flowTask.s1.title",
          descKey: "userGuide.section.flowTask.s1.desc",
          scene: "flow-editor",
          initialFrame: 0,
          cues: ["userGuide.cue.flowModes"],
        },
        {
          whenSelector: '[data-coach-target="add-step"]',
          selector: '[data-coach-target="add-step"], [data-slot="flow-canvas"]',
          mode: "popup",
          placement: "left",
          highlightPadding: 8,
          titleKey: "userGuide.section.flowTask.s2.title",
          descKey: "userGuide.section.flowTask.s2.desc",
          scene: "flow-editor",
          initialFrame: 1,
        },
      ],
    },
    "flow-place": {
      id: "flow-place",
      title: t("userGuide.section.flowPlace.title"),
      summary: t("userGuide.section.flowPlace.summary"),
      scene: "sandbox",
      initialFrame: 0,
      steps: [
        {
          selector: '[data-section-id="flow-place"]',
          mode: "popup",
          placement: "bottom-left",
          highlightPadding: 6,
          titleKey: "userGuide.section.flowPlace.s1.title",
          descKey: "userGuide.section.flowPlace.s1.desc",
          scene: "sandbox",
          initialFrame: 0,
        },
      ],
    },
    "flow-trigger": {
      id: "flow-trigger",
      title: t("userGuide.section.flowTrigger.title"),
      summary: t("userGuide.section.flowTrigger.summary"),
      scene: "flow-editor",
      initialFrame: 2,
      steps: [
        {
          selector: '[data-section-id="flow-trigger"]',
          mode: "popup",
          placement: "top-left",
          highlightPadding: 6,
          titleKey: "userGuide.section.flowTrigger.s1.title",
          descKey: "userGuide.section.flowTrigger.s1.desc",
          scene: "flow-editor",
          initialFrame: 2,
          cues: ["userGuide.cue.flowTriggers"],
        },
      ],
    },
    "flow-policy": {
      id: "flow-policy",
      title: t("userGuide.section.flowPolicy.title"),
      summary: t("userGuide.section.flowPolicy.summary"),
      scene: "tasks-obs",
      initialFrame: 2,
      steps: [
        {
          selector: '[data-section-id="flow-policy"]',
          mode: "popup",
          placement: "top-left",
          highlightPadding: 6,
          titleKey: "userGuide.section.flowPolicy.s1.title",
          descKey: "userGuide.section.flowPolicy.s1.desc",
          scene: "tasks-obs",
          initialFrame: 2,
        },
      ],
    },
  };
  return map[sectionId];
}
