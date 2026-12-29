// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter, useNavigate } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { prepareLocale, translate } from "../../lib/i18n";
import { ConsolePreferencesProvider } from "../console-preferences";
import { PageHeader, PageSection } from "../product/page";
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from "../ui/dropdown-menu";
import {
  getRouteGuideBlueprints,
  getSceneFrames,
  resolveActiveBlueprints,
  resolveRouteGuideKey,
  resolveSafeTarget,
  resolveViewportSafePlacement,
} from "./guide-catalog";
import {
  GuideSuppressionProvider,
  PageHeaderGuideToggle,
  preloadUserGuideRuntime,
  SectionQuestionGuideButton,
  UserGuideProvider,
} from "./user-guide-provider";
import { ShellPlatformGuideMenuItem } from "./user-guide-menu-item";

vi.mock("tdesign-react", () => ({
  Guide: ({
    current,
    steps,
    prevButtonProps,
    nextButtonProps,
    skipButtonProps,
    finishButtonProps,
    onChange,
    onFinish,
    onSkip,
  }: {
    current: number;
    steps: Array<{
      title?: string;
      body?: ReactNode;
      mode?: string;
      placement?: string;
      popupProps?: Record<string, unknown>;
      element: () => HTMLElement;
    }>;
    prevButtonProps?: { content?: string };
    nextButtonProps?: { content?: string };
    skipButtonProps?: { content?: string };
    finishButtonProps?: { content?: string };
    onChange?: (next: number) => void;
    onFinish?: () => void;
    onSkip?: () => void;
  }) => {
    const active = steps[current];
    if (!active || current < 0) return null;
    const resolved = active.element();
    return (
      <div
        role="dialog"
        className="t-guide__tooltip"
        data-testid="mock-tdesign-guide"
        data-mode={active.mode}
        data-placement={active.placement}
        data-has-popper-options={String(Boolean(active.popupProps?.popperOptions))}
        data-target-tag={resolved.tagName.toLowerCase()}
        data-target-slot={resolved.getAttribute("data-slot") ?? ""}
      >
        <h2>{active.title}</h2>
        <div>{active.body}</div>
        <button type="button" className="t-guide__skip" onClick={() => onSkip?.()}>
          {skipButtonProps?.content ?? "跳过"}
        </button>
        {current > 0 && (
          <button type="button" className="t-guide__prev" onClick={() => onChange?.(current - 1)}>
            {prevButtonProps?.content ?? "上一步"}
          </button>
        )}
        {current < steps.length - 1 ? (
          <button type="button" className="t-guide__next" onClick={() => onChange?.(current + 1)}>
            {nextButtonProps?.content ?? "下一步"}
          </button>
        ) : (
          <button type="button" className="t-guide__finish" onClick={() => onFinish?.()}>
            {finishButtonProps?.content ?? "完成"}
          </button>
        )}
      </div>
    );
  },
  Popup: ({
    visible,
    onVisibleChange,
    content,
    children,
  }: {
    visible?: boolean;
    onVisibleChange?: (open: boolean) => void;
    content?: ReactNode;
    children: ReactNode;
  }) => (
    <span>
      <span
        data-testid="mock-tdesign-popup-trigger"
        onClick={() => onVisibleChange?.(!visible)}
      >
        {children}
      </span>
      {visible && <div data-testid="mock-tdesign-popup">{content}</div>}
    </span>
  ),
}));

beforeAll(async () => {
  await preloadUserGuideRuntime();
});

beforeEach(() => {
  window.localStorage.setItem("fusion-language", "zh-CN");
  window.matchMedia = vi.fn().mockReturnValue({
    matches: false,
    addListener: vi.fn(),
    removeListener: vi.fn(),
  });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

function RouteSwitcher({ to, label }: { to: string; label: string }) {
  const navigate = useNavigate();
  return (
    <button type="button" onClick={() => navigate(to)}>
      {label}
    </button>
  );
}

describe("resolveRouteGuideKey, resolveSafeTarget & viewport placement", () => {
  it("maps every Console module and query state into its exact User Guide group", () => {
    expect(resolveRouteGuideKey("/w/core/chat")).toBe("skybot-chat");
    expect(resolveRouteGuideKey("/w/core/inbox")).toBe("inbox-hub");
    expect(resolveRouteGuideKey("/w/core/tasks")).toBe("tasks-hub");
    expect(resolveRouteGuideKey("/w/core/flows")).toBe("tasks-hub");
    expect(resolveRouteGuideKey("/w/core/worknodes")).toBe("tasks-hub");

    expect(resolveRouteGuideKey("/w/core/skybot/schedules")).toBe("skybot-schedules");
    expect(resolveRouteGuideKey("/w/core/my-ai")).toBe("employees-skybot");
    expect(resolveRouteGuideKey("/w/core/my-ai", "?section=skybot")).toBe("employees-skybot");
    expect(resolveRouteGuideKey("/w/core/skybot")).toBe("employees-skybot");
    expect(resolveRouteGuideKey("/w/core/my-ai?employee=emp-1")).toBe("employees-detail");
    expect(resolveRouteGuideKey("/w/core/my-ai", "?train=emp-1")).toBe("employees-detail");
    expect(resolveRouteGuideKey("/w/core/my-ai?section=market")).toBe("employees-market");
    expect(resolveRouteGuideKey("/w/core/my-ai", "?section=creations")).toBe("employees-market");
    expect(resolveRouteGuideKey("/w/core/my-ai/agents/new")).toBe("employees-market");
    expect(resolveRouteGuideKey("/w/core/agents/managed")).toBe("managed-agents-list");
    expect(resolveRouteGuideKey("/w/core/agents/managed/new")).toBe("managed-agents-list");
    expect(resolveRouteGuideKey("/w/core/agents/managed/ma-1")).toBe("managed-agents-detail");
    expect(resolveRouteGuideKey("/w/core/agents/flows")).toBe("automations-list");
    expect(resolveRouteGuideKey("/w/core/agents/flows/new")).toBe("automations-editor");
    expect(resolveRouteGuideKey("/w/core/agents/flows/issue-triage")).toBe("automations-editor");
    expect(resolveRouteGuideKey("/w/core/agents/flows/issue-triage/run")).toBe("automations-runs");
    expect(resolveRouteGuideKey("/w/core/agents/runs")).toBe("automations-runs");
    expect(resolveRouteGuideKey("/w/core/agents/environments")).toBe("automations-environments");
    expect(resolveRouteGuideKey("/w/core/agents/connections")).toBe("automations-environments");

    expect(resolveRouteGuideKey("/w/core/development-environments")).toBe("personal-sandbox");
    expect(resolveRouteGuideKey("/w/core/observability")).toBe("observability-hub");
    expect(resolveRouteGuideKey("/w/core/knowledge")).toBe("knowledge-hub");
    expect(resolveRouteGuideKey("/w/core/marketplace?type=mcp")).toBe("marketplace-hub");
    expect(resolveRouteGuideKey("/w/core/connectors")).toBe("connectors-hub");
    expect(resolveRouteGuideKey("/w/core/workspace-settings")).toBe("workspace-settings");
    expect(resolveRouteGuideKey("/w/core/openapi-keys")).toBe("workspace-settings");
    expect(resolveRouteGuideKey("/w/core/settings", "?section=team-overview")).toBe("workspace-settings");
    expect(resolveRouteGuideKey("/w/core/settings", "?section=platform-sandbox")).toBe("platform-settings");
    expect(resolveRouteGuideKey("/w/core/runtimes")).toBe("platform-settings");
    expect(resolveRouteGuideKey("/account/profile")).toBe("account-settings");
  });

  it("skips hidden, inactive, and sr-only elements before falling back to header/navigation", () => {
    const inactiveTab = document.createElement("div");
    inactiveTab.setAttribute("data-state", "inactive");
    const hiddenAnchor = document.createElement("div");
    hiddenAnchor.setAttribute("data-slot", "chat-composer");
    inactiveTab.appendChild(hiddenAnchor);

    const srAnchor = document.createElement("span");
    srAnchor.className = "sr-only";
    srAnchor.setAttribute("data-slot", "chat-header-tools");

    const nav = document.createElement("nav");
    nav.setAttribute("data-slot", "primary-navigation");

    document.body.append(inactiveTab, srAnchor, nav);
    expect(resolveSafeTarget('[data-slot="chat-composer"], [data-slot="chat-header-tools"]')).toBe(nav);

    const activeComposer = document.createElement("div");
    activeComposer.setAttribute("data-slot", "chat-composer");
    document.body.appendChild(activeComposer);
    expect(resolveSafeTarget('[data-slot="chat-composer"]')).toBe(activeComposer);

    inactiveTab.remove();
    srAnchor.remove();
    activeComposer.remove();
    nav.remove();
    expect(resolveSafeTarget('[data-does-not-exist="true"]')).toBe(document.body);
  });

  it("adjusts placement dynamically to avoid viewport clipping", () => {
    Object.defineProperty(window, "innerWidth", { value: 1280, configurable: true });
    Object.defineProperty(window, "innerHeight", { value: 900, configurable: true });

    const topClipped = document.createElement("div");
    topClipped.getBoundingClientRect = () =>
      ({ top: 100, bottom: 240, left: 320, right: 860, width: 540, height: 140 }) as DOMRect;
    expect(resolveViewportSafePlacement(topClipped, "top")).toBe("bottom");

    const bottomClipped = document.createElement("div");
    bottomClipped.getBoundingClientRect = () =>
      ({ top: 720, bottom: 860, left: 320, right: 860, width: 540, height: 140 }) as DOMRect;
    expect(resolveViewportSafePlacement(bottomClipped, "bottom")).toBe("top");

    const rightEdge = document.createElement("div");
    rightEdge.getBoundingClientRect = () =>
      ({ top: 70, bottom: 110, left: 1020, right: 1240, width: 220, height: 40 }) as DOMRect;
    expect(resolveViewportSafePlacement(rightEdge, "bottom-left")).toBe("bottom-right");
  });

  it("adapts Flow editor blueprints across Stage 1 creation, single-agent form, and multi-agent canvas", () => {
    const editorBlueprints = getRouteGuideBlueprints("automations-editor");

    const stageOneHeader = document.createElement("div");
    stageOneHeader.setAttribute("data-slot", "creation-composer-header");
    document.body.appendChild(stageOneHeader);
    expect(resolveActiveBlueprints(editorBlueprints).map((bp) => bp.titleKey)).toEqual([
      "userGuide.page.flowCreate.s1.title",
      "userGuide.page.flowCreate.s2.title",
    ]);
    stageOneHeader.remove();

    expect(resolveActiveBlueprints(editorBlueprints).map((bp) => bp.titleKey)).toEqual([
      "userGuide.page.flowEditor.s1.title",
      "userGuide.page.flowEditor.s3.title",
      "userGuide.page.flowEditor.s4.title",
      "userGuide.page.flowEditor.s5.title",
    ]);

    const addStepBtn = document.createElement("button");
    addStepBtn.setAttribute("data-coach-target", "add-step");
    document.body.appendChild(addStepBtn);
    expect(resolveActiveBlueprints(editorBlueprints).map((bp) => bp.titleKey)).toEqual([
      "userGuide.page.flowEditor.s1.title",
      "userGuide.page.flowEditor.s2.title",
      "userGuide.page.flowEditor.s3.title",
      "userGuide.page.flowEditor.s4.title",
      "userGuide.page.flowEditor.s5.title",
    ]);
    addStepBtn.remove();
  });

  it("keeps SkyBot chat animation free of internal agent runner names and uses real Flow trigger terms", () => {
    const t = translate.bind(null, "zh-CN");
    const chatFrames = getSceneFrames("chat", t);
    const chatCombined = chatFrames.map((f) => `${f.label} ${f.chip} ${f.caption}`).join(" ");
    expect(chatCombined).not.toMatch(/\b(Pi|Codex|Claude)\b/i);
    expect(chatCombined).toContain("/");
    expect(chatCombined).toContain("@");

    const flowFrames = getSceneFrames("flow-editor", t);
    const flowCombined = flowFrames.map((f) => `${f.label} ${f.chip} ${f.caption}`).join(" ");
    expect(flowCombined).toContain("手动");
    expect(flowCombined).toContain("定时");
    expect(flowCombined).toContain("事件");
    expect(flowCombined).not.toContain("Webhook + 发布");
  });
});

describe("UserGuideProvider & Console integration", () => {
  it("does not inject extra actions into standalone PageHeader without UserGuideProvider", () => {
    render(<PageHeader title="独立页头" />);
    expect(screen.queryByRole("button", { name: "新手引导" })).toBeNull();
  });

  it("supports PageHeader toggle -> multi-step TDesign Guide -> completion, plus Escape focus return", () => {
    render(
      <MemoryRouter initialEntries={["/w/core-platform/knowledge"]}>
        <UserGuideProvider>
          <PageHeader title="知识库" />
        </UserGuideProvider>
      </MemoryRouter>,
    );

    const toggle = screen.getByRole("button", { name: "新手引导" });
    toggle.focus();
    fireEvent.click(toggle);

    const dialog = screen.getByTestId("mock-tdesign-guide");
    expect(dialog.getAttribute("data-has-popper-options")).toBe("true");
    expect(dialog.textContent).toContain("1. 跨库「内容检索」或「新建知识库」");
    expect(dialog.querySelector('[data-slot="guide-cues"]')).toBeTruthy();
    expect(dialog.querySelector('[data-slot="guide-micro-animation"]')).toBeTruthy();

    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByTestId("mock-tdesign-guide")).toBeNull();
    expect(document.activeElement).toBe(toggle);

    fireEvent.click(toggle);
    fireEvent.click(screen.getByRole("button", { name: "下一步" }));
    expect(screen.getByTestId("mock-tdesign-guide").textContent).toContain("2. 筛选分组、星标收藏并进入维护文档");

    fireEvent.click(screen.getByRole("button", { name: "下一步" }));
    expect(screen.getByTestId("mock-tdesign-guide").textContent).toContain("3. 左侧切换可见范围、知识同步与质量");

    fireEvent.click(screen.getByRole("button", { name: "完成" }));
    expect(screen.queryByTestId("mock-tdesign-guide")).toBeNull();
  });

  it("opens the dedicated SkyBot Schedules guide on /skybot/schedules instead of Employees", () => {
    render(
      <MemoryRouter initialEntries={["/w/core-platform/skybot/schedules"]}>
        <UserGuideProvider>
          <PageHeader title="定时任务" />
        </UserGuideProvider>
      </MemoryRouter>,
    );

    fireEvent.click(screen.getByRole("button", { name: "新手引导" }));
    const dialog = screen.getByTestId("mock-tdesign-guide");
    expect(dialog.getAttribute("data-mode")).toBe("dialog");
    expect(dialog.querySelector('[data-slot="guide-visual-stage"]')).toBeTruthy();
    expect(dialog.textContent).toContain("专属于你个人的助理闹钟");
    expect(dialog.textContent).toContain("团队群聊定时去托管代理");
    expect(dialog.textContent).not.toContain("浏览员工市场");
  });

  it("auto-opens first-visit visual guide once per module and jumps across contrasting modules", async () => {
    vi.useFakeTimers();
    window.localStorage.removeItem("fusion-user-guide-seen:v2:managed-agents-list");
    window.localStorage.removeItem("fusion-user-guide-seen:v2:skybot-schedules");

    const firstVisit = render(
      <MemoryRouter initialEntries={["/w/core-platform/agents/managed"]}>
        <UserGuideProvider autoOpenFirstVisit>
          <PageHeader title="托管代理" />
        </UserGuideProvider>
      </MemoryRouter>,
    );

    await act(async () => {
      vi.advanceTimersByTime(300);
      await Promise.resolve();
    });

    const dialog = screen.getByTestId("mock-tdesign-guide");
    expect(dialog.getAttribute("data-mode")).toBe("dialog");
    expect(dialog.querySelector('[data-slot="guide-visual-stage"]')).toBeTruthy();
    expect(dialog.textContent).toContain("7×24 面向团队的常驻服务");
    expect(dialog.textContent).toContain("团队群聊 / 公共定时用这里");
    expect(window.localStorage.getItem("fusion-user-guide-seen:v2:managed-agents-list")).toBe("1");

    const jumpBtn = dialog.querySelector('[data-slot="guide-contrast-jump"]') as HTMLElement;
    expect(jumpBtn.textContent).toContain("个人提醒去 SkyBot");
    fireEvent.click(jumpBtn);
    expect(screen.queryByTestId("mock-tdesign-guide")).toBeNull();

    firstVisit.unmount();

    render(
      <MemoryRouter initialEntries={["/w/core-platform/agents/managed"]}>
        <UserGuideProvider autoOpenFirstVisit>
          <PageHeader title="托管代理" />
        </UserGuideProvider>
      </MemoryRouter>,
    );
    await act(async () => {
      vi.advanceTimersByTime(300);
      await Promise.resolve();
    });
    expect(screen.queryByTestId("mock-tdesign-guide")).toBeNull();
  });

  it("suppresses PageHeader guide button inside GuideSuppressionProvider or drawer overlays", () => {
    render(
      <MemoryRouter initialEntries={["/w/core-platform/agents/flows/issue-triage"]}>
        <UserGuideProvider>
          <GuideSuppressionProvider>
            <PageHeader title="抽屉标题" />
          </GuideSuppressionProvider>
          <div data-slot="drawer-content">
            <PageHeaderGuideToggle />
          </div>
        </UserGuideProvider>
      </MemoryRouter>,
    );

    expect(screen.queryByRole("button", { name: "新手引导" })).toBeNull();
  });

  it("closes active page tour when query parameters change and pauses micro-animation on hover", () => {
    vi.useFakeTimers();
    render(
      <MemoryRouter initialEntries={["/w/core-platform/my-ai?section=skybot"]}>
        <UserGuideProvider>
          <PageHeader title="SkyBot" />
          <PageSection
            sectionId="chat-modes"
            title="对话区"
            titleAside={<SectionQuestionGuideButton sectionId="chat-modes" />}
          >
            <div>内容区</div>
          </PageSection>
          <RouteSwitcher to="/w/core-platform/my-ai?section=market" label="切换员工市场" />
        </UserGuideProvider>
      </MemoryRouter>,
    );

    fireEvent.click(screen.getByRole("button", { name: "新手引导" }));
    expect(screen.getByTestId("mock-tdesign-guide").textContent).toContain("1. 核对个人 SkyBot 作用范围与直接协作");

    // Switching query section closes the active page tour
    fireEvent.click(screen.getByRole("button", { name: "切换员工市场" }));
    expect(screen.queryByTestId("mock-tdesign-guide")).toBeNull();

    // Reopen page guide on market view
    fireEvent.click(screen.getByRole("button", { name: "新手引导" }));
    expect(screen.getByTestId("mock-tdesign-guide").textContent).toContain("1. 在左侧按岗位标签浏览员工市场");
    fireEvent.click(screen.getByRole("button", { name: "跳过" }));

    // Open section ? Popup and test hover pause
    fireEvent.click(screen.getByRole("button", { name: "查看「对话工具栏与输入区速查」" }));
    const popup = screen.getByTestId("mock-tdesign-popup");
    const anim = popup.querySelector('[data-slot="guide-micro-animation"]') as HTMLElement;
    const beforeHover = anim.textContent;
    fireEvent.mouseEnter(anim);
    act(() => {
      vi.advanceTimersByTime(3000);
    });
    expect(anim.textContent).toBe(beforeHover);
    fireEvent.mouseLeave(anim);
    act(() => {
      vi.advanceTimersByTime(2500);
    });
    expect(anim.textContent).not.toBe(beforeHover);
  });

  it("pauses frame auto-advance when prefers-reduced-motion is enabled and launches 6-step platform tour from shell menu", () => {
    vi.useFakeTimers();
    window.matchMedia = vi.fn().mockReturnValue({
      matches: true,
      addListener: vi.fn(),
      removeListener: vi.fn(),
    });
    render(
      <MemoryRouter initialEntries={["/w/core-platform/chat"]}>
        <UserGuideProvider>
          <SectionQuestionGuideButton sectionId="chat-modes" />
          <DropdownMenu open modal={false}>
            <DropdownMenuTrigger>账号</DropdownMenuTrigger>
            <DropdownMenuContent>
              <ShellPlatformGuideMenuItem />
            </DropdownMenuContent>
          </DropdownMenu>
        </UserGuideProvider>
      </MemoryRouter>,
    );

    fireEvent.click(screen.getByRole("button", { name: "查看「对话工具栏与输入区速查」" }));
    const initialText = screen.getByTestId("mock-tdesign-popup").textContent;
    act(() => {
      vi.advanceTimersByTime(4000);
    });
    expect(screen.getByTestId("mock-tdesign-popup").textContent).toBe(initialText);

    // Trigger Platform Tour via account menu item
    const menuItem = screen.getByText("平台新手导览");
    fireEvent.click(menuItem);
    act(() => {
      vi.advanceTimersByTime(150);
    });
    const dialog = screen.getByTestId("mock-tdesign-guide");
    expect(dialog.getAttribute("data-mode")).toBe("dialog");
    expect(dialog.textContent).toContain("欢迎使用 SkyMythos");

    for (let i = 0; i < 5; i += 1) {
      fireEvent.click(screen.getByRole("button", { name: "下一步" }));
    }
    expect(screen.getByTestId("mock-tdesign-guide").textContent).toContain("左下角快捷入口与右上角「新手引导」");
    fireEvent.click(screen.getByRole("button", { name: "完成" }));
    expect(screen.queryByTestId("mock-tdesign-guide")).toBeNull();
  });

  it("renders English user guide labels when English locale is active", async () => {
    window.localStorage.setItem("fusion-language", "en");
    await prepareLocale("en");
    render(
      <ConsolePreferencesProvider>
        <MemoryRouter initialEntries={["/w/core-platform/connectors"]}>
          <UserGuideProvider>
            <PageHeader title="Connectors" />
          </UserGuideProvider>
        </MemoryRouter>
      </ConsolePreferencesProvider>,
    );
    const toggle = screen.getByRole("button", { name: "Page guide" });
    fireEvent.click(toggle);
    expect(screen.getByTestId("mock-tdesign-guide").textContent).toContain("1. Set MaaS account & filter connectors");
  });
});
