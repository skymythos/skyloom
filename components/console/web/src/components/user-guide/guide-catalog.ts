import type { GuideStep } from "../ui/guide";
import type { MessageKey, Translator } from "../../lib/i18n";
import type { VisualStageKind } from "./guide-visual-stages";

export {
  FIRST_VISIT_AUTO_GUIDE_ROUTES,
  PLATFORM_TOUR_BLUEPRINTS,
  getSectionGuideSpec,
  getVisualStageConfig,
  type SectionGuideId,
  type SectionGuideSpec,
  type VisualStageConfig,
  type VisualStageFrameSpec,
  type VisualStageIconKind,
  type VisualStageKind,
} from "./guide-visual-stages";

export type GuideRouteKey =
  | "skybot-chat"
  | "skybot-schedules"
  | "inbox-hub"
  | "tasks-hub"
  | "employees-skybot"
  | "employees-detail"
  | "employees-market"
  | "managed-agents-list"
  | "managed-agents-detail"
  | "automations-list"
  | "automations-editor"
  | "automations-runs"
  | "automations-environments"
  | "personal-sandbox"
  | "observability-hub"
  | "knowledge-hub"
  | "marketplace-hub"
  | "connectors-hub"
  | "workspace-settings"
  | "platform-settings"
  | "account-settings";

export type AnimationScene =
  | "platform-overview"
  | "chat"
  | "schedules"
  | "employees"
  | "flows-list"
  | "flow-editor"
  | "knowledge"
  | "marketplace"
  | "connectors"
  | "sandbox"
  | "tasks-obs";

export interface SceneFrameSpec {
  label: string;
  chip: string;
  caption: string;
}

export interface GuideStepBlueprint {
  selector: string;
  mode: "dialog" | "popup";
  placement: GuideStep["placement"];
  highlightPadding?: number;
  titleKey: MessageKey;
  descKey: MessageKey;
  scene: AnimationScene;
  initialFrame: number;
  visualStage?: VisualStageKind;
  contrastTagKey?: MessageKey;
  jumpLabelKey?: MessageKey;
  jumpPath?: string;
  compactPopup?: boolean;
  /** 仅当页面存在匹配该选择器的可见节点时展示此步骤。 */
  whenSelector?: string;
  /** 当页面存在匹配该选择器的可见节点时跳过此步骤。 */
  unlessSelector?: string;
  /** 贴合当前页真实控件/快捷键的实操标签。 */
  cues?: readonly MessageKey[];
}

function splitPathAndSearch(pathname: string, search = ""): { clean: string; params: URLSearchParams } {
  const qIndex = pathname.indexOf("?");
  const rawPath = qIndex >= 0 ? pathname.slice(0, qIndex) : pathname;
  const inlineSearch = qIndex >= 0 ? pathname.slice(qIndex) : "";
  const effectiveSearch = search || inlineSearch;
  const clean = rawPath.replace(/^\/w\/[^/]+/, "") || "/chat";
  return {
    clean,
    params: new URLSearchParams(effectiveSearch.startsWith("?") ? effectiveSearch.slice(1) : effectiveSearch),
  };
}

function matchesPrefix(clean: string, prefix: string): boolean {
  return clean === prefix || (prefix.endsWith("/") ? clean.startsWith(prefix) : clean.startsWith(`${prefix}/`));
}

/** 按工作区路径与查询参数精确归类当前页面所属的引导模块。 */
export function resolveRouteGuideKey(pathname: string, search = ""): GuideRouteKey {
  const { clean, params } = splitPathAndSearch(pathname, search);

  if (clean.startsWith("/account/") || clean === "/account") return "account-settings";
  if (matchesPrefix(clean, "/inbox")) return "inbox-hub";

  if (/^\/agents\/managed(?:-agents)?\/(?!new(?:\/|$))[^/]+/.test(clean)) {
    return "managed-agents-detail";
  }
  if (matchesPrefix(clean, "/agents/managed") || matchesPrefix(clean, "/agents/managed-agents") || matchesPrefix(clean, "/agents/sessions")) {
    return "managed-agents-list";
  }
  if (/^\/agents\/flows\/[^/]+\/run(?:\/|$)/.test(clean) || matchesPrefix(clean, "/agents/runs")) {
    return "automations-runs";
  }
  if (/^\/agents\/flows\/.+/.test(clean)) return "automations-editor";
  if (matchesPrefix(clean, "/agents/flows")) return "automations-list";
  if (matchesPrefix(clean, "/agents/environments") || matchesPrefix(clean, "/agents/connections")) {
    return "automations-environments";
  }
  if (matchesPrefix(clean, "/cowork/dashboard")) {
    return "automations-runs";
  }
  if (matchesPrefix(clean, "/agents")) return "automations-list";

  if (
    matchesPrefix(clean, "/development-environments") ||
    matchesPrefix(clean, "/personal-environment") ||
    matchesPrefix(clean, "/group-chats")
  ) {
    return "personal-sandbox";
  }

  if (matchesPrefix(clean, "/observability")) return "observability-hub";
  if (matchesPrefix(clean, "/tasks") || matchesPrefix(clean, "/flows") || matchesPrefix(clean, "/worknodes")) {
    return "tasks-hub";
  }

  if (matchesPrefix(clean, "/skybot/schedules")) return "skybot-schedules";
  if (matchesPrefix(clean, "/skybot")) return "employees-skybot";
  if (matchesPrefix(clean, "/my-ai/agents")) return "employees-market";
  if (matchesPrefix(clean, "/my-ai")) {
    if (params.get("employee") || params.get("train")) return "employees-detail";
    const section = params.get("section");
    if (section === "market" || section === "creations" || params.get("create") === "experience" || params.get("operation")) {
      return "employees-market";
    }
    return "employees-skybot";
  }

  if (matchesPrefix(clean, "/knowledge")) return "knowledge-hub";
  if (matchesPrefix(clean, "/marketplace")) return "marketplace-hub";
  if (matchesPrefix(clean, "/connectors")) return "connectors-hub";
  if (matchesPrefix(clean, "/runtimes")) return "platform-settings";
  if (matchesPrefix(clean, "/workspace-settings") || matchesPrefix(clean, "/openapi-keys")) {
    return "workspace-settings";
  }
  if (matchesPrefix(clean, "/settings")) {
    const section = params.get("section") ?? "";
    if (
      clean.includes("/settings/enterprise-im/") ||
      clean.endsWith("/settings/environments") ||
      (!params.get("organization") && /^(platform-|gateways|git|sandbox)/.test(section))
    ) {
      return "platform-settings";
    }
    return "workspace-settings";
  }

  return "skybot-chat";
}

function isElementUsable(element: HTMLElement): boolean {
  if (
    element.matches('[hidden], [aria-hidden="true"], [inert], .sr-only') ||
    element.closest('[hidden], [aria-hidden="true"], [inert], [data-state="inactive"]')
  ) {
    return false;
  }
  const hasLayoutBox = element.offsetParent !== null || element.getClientRects().length > 0;
  if (hasLayoutBox) return true;
  // jsdom 无布局引擎时允许通过，真实浏览器中要求非零尺寸。
  return typeof navigator !== "undefined" && /jsdom/i.test(navigator.userAgent);
}

function findFirstMatch(selectors: string): HTMLElement | null {
  if (!selectors) return null;
  const parts = selectors.split(",").map((part) => part.trim()).filter(Boolean);
  for (const selector of parts) {
    const candidates = Array.from(document.querySelectorAll<HTMLElement>(selector));
    const usable = candidates.find(isElementUsable);
    if (usable) return usable;
  }
  return null;
}

/** 判断页面当前是否存在可见的匹配锚点，用于按页面状态裁剪步骤。 */
function hasMatchingTarget(selectors: string): boolean {
  return findFirstMatch(selectors) !== null;
}

/** 安全解析目标节点：TDesign Guide 在元素缺失时会抛错，因此按序回退到可见页头或主导航。 */
export function resolveSafeTarget(selectors: string): HTMLElement {
  const direct = findFirstMatch(selectors);
  if (direct) return direct;
  if (selectors) {
    const parts = selectors.split(",").map((part) => part.trim()).filter(Boolean);
    for (const selector of parts) {
      const fallback = document.querySelector<HTMLElement>(selector);
      if (fallback && !fallback.closest('[hidden], [aria-hidden="true"], [inert], [data-state="inactive"], .sr-only')) {
        return fallback;
      }
    }
  }
  return (
    findFirstMatch('[data-slot="page-header"], [data-slot="chat-header"], [data-slot="primary-navigation"]') ??
    document.querySelector<HTMLElement>('[data-slot="primary-navigation"]') ??
    document.body
  );
}

/** 结合目标真实屏幕几何自动修正展开方位，防止引导气泡在顶部、底部或右边缘被视口裁切。 */
export function resolveViewportSafePlacement(
  target: HTMLElement,
  preferred: GuideStep["placement"],
): GuideStep["placement"] {
  if (typeof window === "undefined" || !preferred || preferred === "center") return preferred;
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  if (!vw || !vh) return preferred;
  const rect = target.getBoundingClientRect();
  if (rect.width === 0 && rect.height === 0) return preferred;

  type PopupPlacement = Exclude<GuideStep["placement"], "center" | undefined>;
  let next: PopupPlacement = preferred;
  const spaceAbove = rect.top;
  const spaceBelow = vh - rect.bottom;
  const spaceLeft = rect.left;
  const spaceRight = vw - rect.right;
  const minVerticalRoom = 250;
  const minHorizontalRoom = 340;

  // 若目标覆盖绝大部分视口，改为靠边或底部内侧，避免向上溢出。
  if (rect.height > vh * 0.65 && rect.width > vw * 0.55) {
    return spaceRight >= minHorizontalRoom ? "right-top" : "bottom-left";
  }

  if (next.startsWith("top") && spaceAbove < minVerticalRoom) {
    if (spaceBelow >= minVerticalRoom) {
      next = next.replace(/^top/, "bottom") as PopupPlacement;
    } else if (spaceLeft >= minHorizontalRoom) {
      next = "left";
    } else if (spaceRight >= minHorizontalRoom) {
      next = "right";
    } else if (spaceBelow >= spaceAbove) {
      next = next.replace(/^top/, "bottom") as PopupPlacement;
    }
  } else if (next.startsWith("bottom") && spaceBelow < minVerticalRoom) {
    if (spaceAbove >= minVerticalRoom) {
      next = next.replace(/^bottom/, "top") as PopupPlacement;
    } else if (spaceLeft >= minHorizontalRoom) {
      next = "left";
    } else if (spaceRight >= minHorizontalRoom) {
      next = "right";
    } else if (spaceAbove > spaceBelow) {
      next = next.replace(/^bottom/, "top") as PopupPlacement;
    }
  }

  if (next.startsWith("left") && spaceLeft < minHorizontalRoom && spaceRight >= minHorizontalRoom) {
    next = next.replace(/^left/, "right") as PopupPlacement;
  } else if (next.startsWith("right") && spaceRight < minHorizontalRoom && spaceLeft >= minHorizontalRoom) {
    next = next.replace(/^right/, "left") as PopupPlacement;
  }

  // 右半屏触发器使用 *-right（Popper *-end）向内展开，避免贴右边界溢出。
  if (rect.left > vw * 0.58 && (next === "bottom" || next === "bottom-left" || next === "top" || next === "top-left")) {
    next = (next.startsWith("top") ? "top-right" : "bottom-right") as PopupPlacement;
  }

  return next;
}

/** 按当前页面的真实 DOM 状态过滤条件步骤（如 Stage 1 对话态 / 单 Agent / 多 Agent）。 */
export function resolveActiveBlueprints(blueprints: readonly GuideStepBlueprint[]): readonly GuideStepBlueprint[] {
  const filtered = blueprints.filter((bp) => {
    if (bp.whenSelector && !hasMatchingTarget(bp.whenSelector)) return false;
    if (bp.unlessSelector && hasMatchingTarget(bp.unlessSelector)) return false;
    return true;
  });
  return filtered.length > 0 ? filtered : blueprints.slice(0, 1);
}

const SCENE_KEY_PREFIX: Record<AnimationScene, string> = {
  "platform-overview": "platformOverview",
  chat: "chat",
  schedules: "schedules",
  employees: "employees",
  "flows-list": "flowsList",
  "flow-editor": "flowEditor",
  knowledge: "knowledge",
  marketplace: "marketplace",
  connectors: "connectors",
  sandbox: "sandbox",
  "tasks-obs": "tasksObs",
};

export function getSceneFrames(scene: AnimationScene, t: Translator): [SceneFrameSpec, SceneFrameSpec, SceneFrameSpec] {
  const prefix = `userGuide.scene.${SCENE_KEY_PREFIX[scene]}`;
  return [1, 2, 3].map((step) => ({
    label: t(`${prefix}.f${step}.label` as MessageKey),
    chip: t(`${prefix}.f${step}.chip` as MessageKey),
    caption: t(`${prefix}.f${step}.caption` as MessageKey),
  })) as [SceneFrameSpec, SceneFrameSpec, SceneFrameSpec];
}

const ROUTE_BLUEPRINTS: Record<GuideRouteKey, readonly GuideStepBlueprint[]> = {
  "skybot-chat": [
    {
      selector: '[data-slot="chat-composer"], [data-slot="workspace-chat-empty-composer"], [data-slot="chat-composer-dock"]',
      mode: "popup",
      placement: "top",
      highlightPadding: 8,
      titleKey: "userGuide.page.chat.s1.title",
      descKey: "userGuide.page.chat.s1.desc",
      scene: "chat",
      initialFrame: 0,
      cues: ["userGuide.cue.chatSlash", "userGuide.cue.chatMention", "userGuide.cue.chatApprovalMode"],
    },
    {
      selector: '[data-slot="cowork-navigation-header"], [data-slot="skybot-navigation-heading"], [data-slot="chat-project-scroll"], [data-slot="cowork-navigation"]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.chat.s2.title",
      descKey: "userGuide.page.chat.s2.desc",
      scene: "chat",
      initialFrame: 1,
      cues: ["userGuide.cue.chatTabs", "userGuide.cue.chatProjects"],
    },
    {
      selector: '[data-slot="chat-header-tools"], [data-slot="chat-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.chat.s3.title",
      descKey: "userGuide.page.chat.s3.desc",
      scene: "chat",
      initialFrame: 2,
      cues: ["userGuide.cue.chatLive", "userGuide.cue.chatCollabWorkspace"],
    },
  ],
  "skybot-schedules": [
    {
      selector: "",
      mode: "dialog",
      placement: "center",
      titleKey: "userGuide.page.schedules.visual.title",
      descKey: "userGuide.page.schedules.visual.desc",
      scene: "schedules",
      initialFrame: 0,
      visualStage: "personalSched",
      contrastTagKey: "userGuide.page.schedules.visual.tag",
      jumpLabelKey: "userGuide.page.schedules.visual.jump",
      jumpPath: "agents/managed",
    },
    {
      selector: '[data-slot="page-actions"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.schedules.s1.title",
      descKey: "userGuide.page.schedules.s1.desc",
      scene: "schedules",
      initialFrame: 0,
      compactPopup: true,
    },
    {
      selector: '[data-slot="skybot-schedule-detail"], [data-slot="page-frame"], main',
      mode: "popup",
      placement: "left",
      highlightPadding: 6,
      titleKey: "userGuide.page.schedules.s3.title",
      descKey: "userGuide.page.schedules.s3.desc",
      scene: "schedules",
      initialFrame: 2,
      compactPopup: true,
    },
  ],
  "inbox-hub": [
    {
      selector: '[data-slot="page-toolbar"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.inbox.s1.title",
      descKey: "userGuide.page.inbox.s1.desc",
      scene: "tasks-obs",
      initialFrame: 0,
      cues: ["userGuide.cue.inboxSource", "userGuide.cue.inboxFollow"],
    },
    {
      selector: '[data-slot="inbox-list"] thead, [data-slot="page-state"], [data-slot="inbox-workbench"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.inbox.s2.title",
      descKey: "userGuide.page.inbox.s2.desc",
      scene: "tasks-obs",
      initialFrame: 1,
    },
  ],
  "tasks-hub": [
    {
      selector: "",
      mode: "dialog",
      placement: "center",
      titleKey: "userGuide.page.tasks.visual.title",
      descKey: "userGuide.page.tasks.visual.desc",
      scene: "tasks-obs",
      initialFrame: 0,
      visualStage: "multiStepTasks",
      contrastTagKey: "userGuide.page.tasks.visual.tag",
    },
    {
      selector: '[data-slot="table-container"] thead, [data-slot="page-state"], [data-slot="page-toolbar"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.tasks.s2.title",
      descKey: "userGuide.page.tasks.s2.desc",
      scene: "tasks-obs",
      initialFrame: 1,
      compactPopup: true,
    },
    {
      selector: '[data-slot="page-actions"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.tasks.s3.title",
      descKey: "userGuide.page.tasks.s3.desc",
      scene: "tasks-obs",
      initialFrame: 2,
      compactPopup: true,
      cues: ["userGuide.cue.tasksNewShortcut"],
    },
  ],
  "employees-skybot": [
    {
      selector: '[data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.skybot.s1.title",
      descKey: "userGuide.page.skybot.s1.desc",
      scene: "employees",
      initialFrame: 0,
      cues: ["userGuide.cue.skybotScope", "userGuide.cue.startCollab"],
    },
    {
      selector: 'main [role="tablist"], [data-slot="page-section"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.skybot.s2.title",
      descKey: "userGuide.page.skybot.s2.desc",
      scene: "employees",
      initialFrame: 2,
      cues: ["userGuide.cue.skybotTabs"],
    },
    {
      selector: '[data-slot="staff-navigation"]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.skybot.s3.title",
      descKey: "userGuide.page.skybot.s3.desc",
      scene: "employees",
      initialFrame: 1,
      cues: ["userGuide.cue.employeesHired", "userGuide.cue.employeesMarket"],
    },
  ],
  "employees-detail": [
    {
      selector: "",
      mode: "dialog",
      placement: "center",
      titleKey: "userGuide.page.employeeDetail.visual.title",
      descKey: "userGuide.page.employeeDetail.visual.desc",
      scene: "employees",
      initialFrame: 1,
      visualStage: "employees",
      contrastTagKey: "userGuide.page.employeeDetail.visual.tag",
    },
    {
      selector: '[data-slot="my-ai-content"] [role="tablist"], [data-slot="page-section"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.employeeDetail.s2.title",
      descKey: "userGuide.page.employeeDetail.s2.desc",
      scene: "employees",
      initialFrame: 2,
      compactPopup: true,
      cues: ["userGuide.cue.employeeTabs"],
    },
    {
      selector: '[data-slot="my-ai-content"] header, [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.employeeDetail.s1.title",
      descKey: "userGuide.page.employeeDetail.s1.desc",
      scene: "employees",
      initialFrame: 0,
      compactPopup: true,
      cues: ["userGuide.cue.startCollab"],
    },
  ],
  "employees-market": [
    {
      whenSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-slot="creation-composer-header"]',
      mode: "popup",
      placement: "bottom",
      highlightPadding: 6,
      titleKey: "userGuide.page.employeesCreate.s1.title",
      descKey: "userGuide.page.employeesCreate.s1.desc",
      scene: "employees",
      initialFrame: 0,
      cues: ["userGuide.cue.creationModeCapsule"],
    },
    {
      whenSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-slot="workspace-chat-empty-composer"], [data-slot="chat-composer-dock"]',
      mode: "popup",
      placement: "top",
      highlightPadding: 8,
      titleKey: "userGuide.page.employeesCreate.s2.title",
      descKey: "userGuide.page.employeesCreate.s2.desc",
      scene: "employees",
      initialFrame: 1,
    },
    {
      unlessSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-slot="staff-navigation"]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.employees.s1.title",
      descKey: "userGuide.page.employees.s1.desc",
      scene: "employees",
      initialFrame: 0,
      cues: ["userGuide.cue.employeesMarket", "userGuide.cue.employeesCreations"],
    },
    {
      unlessSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-slot="page-toolbar"], [data-slot="employee-catalog-grid"] > :first-child, [data-slot="page-state"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.employees.s2.title",
      descKey: "userGuide.page.employees.s2.desc",
      scene: "employees",
      initialFrame: 1,
    },
    {
      unlessSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-slot="page-actions"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.employees.s3.title",
      descKey: "userGuide.page.employees.s3.desc",
      scene: "employees",
      initialFrame: 2,
    },
  ],
  "managed-agents-list": [
    {
      selector: "",
      mode: "dialog",
      placement: "center",
      titleKey: "userGuide.page.managedList.s1.title",
      descKey: "userGuide.page.managedList.s1.desc",
      scene: "flows-list",
      initialFrame: 0,
      visualStage: "managed",
      contrastTagKey: "userGuide.page.managedList.s1.tag",
      jumpLabelKey: "userGuide.page.managedList.s1.jump",
      jumpPath: "skybot/schedules",
    },
    {
      selector: '[data-tour="managed-agents-table"], [data-slot="table-container"] thead, [data-slot="page-state"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.managedList.s2.title",
      descKey: "userGuide.page.managedList.s2.desc",
      scene: "flows-list",
      initialFrame: 1,
      compactPopup: true,
    },
    {
      selector: '[data-tour="managed-agents-create"], [data-slot="page-actions"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.managedList.s3.title",
      descKey: "userGuide.page.managedList.s3.desc",
      scene: "flows-list",
      initialFrame: 2,
      compactPopup: true,
    },
  ],
  "managed-agents-detail": [
    {
      selector: '[data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.managedDetail.s1.title",
      descKey: "userGuide.page.managedDetail.s1.desc",
      scene: "employees",
      initialFrame: 0,
      compactPopup: true,
    },
    {
      selector: '[data-section-id="agent-triggers"], [data-slot="table-container"], [data-slot="page-state"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.managedDetail.s2.title",
      descKey: "userGuide.page.managedDetail.s2.desc",
      scene: "flows-list",
      initialFrame: 1,
      compactPopup: true,
    },
  ],
  "automations-list": [
    {
      selector: '[data-slot="resource-table"] [data-slot="page-toolbar"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.flowsList.s1.title",
      descKey: "userGuide.page.flowsList.s1.desc",
      scene: "flows-list",
      initialFrame: 0,
    },
    {
      selector: '[data-slot="table-container"] thead, [data-slot="page-state"], [data-slot="empty"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.flowsList.s2.title",
      descKey: "userGuide.page.flowsList.s2.desc",
      scene: "flows-list",
      initialFrame: 2,
    },
    {
      selector: '[data-slot="page-actions"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.flowsList.s3.title",
      descKey: "userGuide.page.flowsList.s3.desc",
      scene: "flows-list",
      initialFrame: 1,
    },
  ],
  "automations-editor": [
    {
      whenSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-slot="creation-composer-header"]',
      mode: "popup",
      placement: "bottom",
      highlightPadding: 6,
      titleKey: "userGuide.page.flowCreate.s1.title",
      descKey: "userGuide.page.flowCreate.s1.desc",
      scene: "flow-editor",
      initialFrame: 0,
      cues: ["userGuide.cue.creationModeCapsule"],
    },
    {
      whenSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-slot="workspace-chat-empty-composer"], [data-slot="chat-composer-dock"]',
      mode: "popup",
      placement: "top",
      highlightPadding: 8,
      titleKey: "userGuide.page.flowCreate.s2.title",
      descKey: "userGuide.page.flowCreate.s2.desc",
      scene: "flow-editor",
      initialFrame: 1,
    },
    {
      unlessSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-section-id="flow-task"], [data-slot="flow-canvas"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.flowEditor.s1.title",
      descKey: "userGuide.page.flowEditor.s1.desc",
      scene: "flow-editor",
      initialFrame: 0,
      cues: ["userGuide.cue.flowModes"],
    },
    {
      whenSelector: '[data-coach-target="add-step"]',
      unlessSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-coach-target="add-step"], [data-slot="flow-canvas"]',
      mode: "popup",
      placement: "left",
      highlightPadding: 8,
      titleKey: "userGuide.page.flowEditor.s2.title",
      descKey: "userGuide.page.flowEditor.s2.desc",
      scene: "flow-editor",
      initialFrame: 1,
    },
    {
      unlessSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-section-id="flow-place"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.flowEditor.s3.title",
      descKey: "userGuide.page.flowEditor.s3.desc",
      scene: "connectors",
      initialFrame: 0,
    },
    {
      unlessSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-section-id="flow-trigger"]',
      mode: "popup",
      placement: "top-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.flowEditor.s4.title",
      descKey: "userGuide.page.flowEditor.s4.desc",
      scene: "flow-editor",
      initialFrame: 2,
      cues: ["userGuide.cue.flowTriggers"],
    },
    {
      unlessSelector: '[data-slot="creation-composer-header"]',
      selector: '[data-slot="page-actions"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.flowEditor.s5.title",
      descKey: "userGuide.page.flowEditor.s5.desc",
      scene: "flow-editor",
      initialFrame: 2,
      cues: ["userGuide.cue.flowSavePublish"],
    },
  ],
  "automations-runs": [
    {
      selector: '[data-slot="resource-table"] [data-slot="page-toolbar"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.runs.s1.title",
      descKey: "userGuide.page.runs.s1.desc",
      scene: "tasks-obs",
      initialFrame: 0,
    },
    {
      selector: '[data-slot="table-container"] thead, [data-slot="page-state"], [data-slot="page-section"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.runs.s2.title",
      descKey: "userGuide.page.runs.s2.desc",
      scene: "tasks-obs",
      initialFrame: 2,
    },
    {
      selector: 'nav[data-slot="role-shell-context-nav"], [data-slot="primary-navigation"] a[href*="/agents"]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.runs.s3.title",
      descKey: "userGuide.page.runs.s3.desc",
      scene: "flow-editor",
      initialFrame: 2,
    },
  ],
  "automations-environments": [
    {
      selector: '[data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.autoEnvs.s1.title",
      descKey: "userGuide.page.autoEnvs.s1.desc",
      scene: "sandbox",
      initialFrame: 0,
    },
    {
      selector: '[data-slot="resource-table"] [data-slot="page-toolbar"], [data-slot="table-container"] thead, [data-slot="page-state"], [data-slot="page-section"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.autoEnvs.s2.title",
      descKey: "userGuide.page.autoEnvs.s2.desc",
      scene: "sandbox",
      initialFrame: 1,
    },
    {
      selector: '[data-slot="page-actions"], nav[data-slot="role-shell-context-nav"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.autoEnvs.s3.title",
      descKey: "userGuide.page.autoEnvs.s3.desc",
      scene: "sandbox",
      initialFrame: 2,
    },
  ],
  "personal-sandbox": [
    {
      selector: '[data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.sandbox.s1.title",
      descKey: "userGuide.page.sandbox.s1.desc",
      scene: "sandbox",
      initialFrame: 0,
      cues: ["userGuide.cue.sandboxLifecycle"],
    },
    {
      selector: '[data-slot="agent-sandbox-page"] [role="tablist"], [data-slot="agent-sandbox-page"] section, [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.sandbox.s2.title",
      descKey: "userGuide.page.sandbox.s2.desc",
      scene: "sandbox",
      initialFrame: 2,
      cues: ["userGuide.cue.sandboxTabs"],
    },
  ],
  "observability-hub": [
    {
      selector: 'nav[data-slot="role-shell-context-nav"]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.observability.s1.title",
      descKey: "userGuide.page.observability.s1.desc",
      scene: "tasks-obs",
      initialFrame: 2,
      cues: ["userGuide.cue.observeTabs"],
    },
    {
      selector: '[data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.observability.s2.title",
      descKey: "userGuide.page.observability.s2.desc",
      scene: "tasks-obs",
      initialFrame: 2,
    },
  ],
  "knowledge-hub": [
    {
      selector: '[data-slot="page-actions"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.knowledge.s1.title",
      descKey: "userGuide.page.knowledge.s1.desc",
      scene: "knowledge",
      initialFrame: 0,
      cues: ["userGuide.cue.knowledgeSearch"],
    },
    {
      selector: 'main [role="tablist"], [data-slot="page-toolbar"], [data-slot="table-container"] thead, [data-slot="page-state"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.knowledge.s2.title",
      descKey: "userGuide.page.knowledge.s2.desc",
      scene: "knowledge",
      initialFrame: 1,
    },
    {
      selector: 'nav[data-slot="role-shell-context-nav"], [data-slot="primary-navigation"] a[href*="/chat"]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.knowledge.s3.title",
      descKey: "userGuide.page.knowledge.s3.desc",
      scene: "knowledge",
      initialFrame: 2,
    },
  ],
  "marketplace-hub": [
    {
      selector: "",
      mode: "dialog",
      placement: "center",
      titleKey: "userGuide.page.marketplace.visual.title",
      descKey: "userGuide.page.marketplace.visual.desc",
      scene: "marketplace",
      initialFrame: 0,
      visualStage: "marketplace",
      contrastTagKey: "userGuide.page.marketplace.visual.tag",
      jumpLabelKey: "userGuide.page.marketplace.visual.jump",
      jumpPath: "my-ai?section=employees",
    },
    {
      selector: 'nav[data-slot="role-shell-context-nav"], [data-slot="page-header"]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.marketplace.s1.title",
      descKey: "userGuide.page.marketplace.s1.desc",
      scene: "marketplace",
      initialFrame: 0,
      compactPopup: true,
      cues: ["userGuide.cue.marketplaceTypes"],
    },
    {
      selector: '[data-slot="page-actions"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.marketplace.s3.title",
      descKey: "userGuide.page.marketplace.s3.desc",
      scene: "marketplace",
      initialFrame: 2,
      compactPopup: true,
    },
  ],
  "connectors-hub": [
    {
      selector: '[data-slot="connectors-page"] [data-slot="page-toolbar"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.connectors.s1.title",
      descKey: "userGuide.page.connectors.s1.desc",
      scene: "connectors",
      initialFrame: 0,
      cues: ["userGuide.cue.connectorsFilter"],
    },
    {
      selector: '[data-slot="connector-list-item"], [data-slot="connectors-page"] [role="tablist"], [data-slot="page-state"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.connectors.s2.title",
      descKey: "userGuide.page.connectors.s2.desc",
      scene: "connectors",
      initialFrame: 1,
    },
    {
      selector: '[data-slot="page-actions"], [data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-right",
      highlightPadding: 6,
      titleKey: "userGuide.page.connectors.s3.title",
      descKey: "userGuide.page.connectors.s3.desc",
      scene: "marketplace",
      initialFrame: 2,
    },
  ],
  "workspace-settings": [
    {
      selector: 'nav[data-slot="role-shell-context-nav"], [data-slot="settings-navigation"]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.workspaceSettings.s1.title",
      descKey: "userGuide.page.workspaceSettings.s1.desc",
      scene: "connectors",
      initialFrame: 2,
    },
    {
      selector: '[data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.workspaceSettings.s2.title",
      descKey: "userGuide.page.workspaceSettings.s2.desc",
      scene: "connectors",
      initialFrame: 2,
    },
  ],
  "platform-settings": [
    {
      selector: 'nav[data-slot="role-shell-context-nav"]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.platformSettings.s1.title",
      descKey: "userGuide.page.platformSettings.s1.desc",
      scene: "sandbox",
      initialFrame: 0,
    },
    {
      selector: '[data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.platformSettings.s2.title",
      descKey: "userGuide.page.platformSettings.s2.desc",
      scene: "connectors",
      initialFrame: 1,
    },
  ],
  "account-settings": [
    {
      selector: 'aside nav, nav[aria-label]',
      mode: "popup",
      placement: "right-top",
      highlightPadding: 6,
      titleKey: "userGuide.page.accountSettings.s1.title",
      descKey: "userGuide.page.accountSettings.s1.desc",
      scene: "employees",
      initialFrame: 2,
    },
    {
      selector: '[data-slot="page-header"]',
      mode: "popup",
      placement: "bottom-left",
      highlightPadding: 6,
      titleKey: "userGuide.page.accountSettings.s2.title",
      descKey: "userGuide.page.accountSettings.s2.desc",
      scene: "employees",
      initialFrame: 0,
    },
  ],
};

export function getRouteGuideBlueprints(routeKey: GuideRouteKey): readonly GuideStepBlueprint[] {
  return ROUTE_BLUEPRINTS[routeKey];
}
