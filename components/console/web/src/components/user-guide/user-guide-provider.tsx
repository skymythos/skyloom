import {
  createContext,
  lazy,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useLocation } from "react-router-dom";
import { HelpCircle } from "lucide-react";
import { readBrowserStorage, writeBrowserStorage } from "../../lib/browser-storage";
import type { MessageKey } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { FIRST_VISIT_AUTO_GUIDE_ROUTES, resolveRouteGuideKey, type SectionGuideId } from "./guide-catalog";
import type { TourRequest } from "./user-guide-runtime";

const FIRST_VISIT_STORAGE_PREFIX = "fusion-user-guide-seen:v2:";

let loadedRuntime: typeof import("./user-guide-runtime") | undefined;
let runtimePromise: Promise<typeof import("./user-guide-runtime")> | undefined;

const loadUserGuideRuntime = () => {
  if (loadedRuntime) return Promise.resolve(loadedRuntime);
  return (runtimePromise ??= import("./user-guide-runtime").then((m) => {
    loadedRuntime = m;
    return m;
  }));
};

export function preloadUserGuideRuntime(): Promise<unknown> {
  return loadUserGuideRuntime();
}

const LazyUserGuideTourOverlay = lazy(() =>
  loadUserGuideRuntime().then((m) => ({ default: m.UserGuideTourOverlay })),
);
const LazyUserGuideSectionPopup = lazy(() =>
  loadUserGuideRuntime().then((m) => ({ default: m.UserGuideSectionPopup })),
);

const SECTION_TITLE_KEYS: Record<SectionGuideId, MessageKey> = {
  "chat-modes": "userGuide.section.chatModes.title",
  "flow-task": "userGuide.section.flowTask.title",
  "flow-place": "userGuide.section.flowPlace.title",
  "flow-trigger": "userGuide.section.flowTrigger.title",
  "flow-policy": "userGuide.section.flowPolicy.title",
};

interface UserGuideContextValue {
  locationKey: string;
  activeTour: TourRequest | null;
  startPlatformTour: () => void;
  startPageTour: () => void;
  startSectionTour: (sectionId: SectionGuideId) => void;
}

const UserGuideContext = createContext<UserGuideContextValue | null>(null);
const SuppressGuideContext = createContext<boolean>(false);

/** 抽屉或弹窗等浮层内部使用，抑制嵌套 PageHeader 重复显示页面新手引导按钮。 */
export function GuideSuppressionProvider({ children }: { children: ReactNode }) {
  return (
    <SuppressGuideContext.Provider value={true}>
      {children}
    </SuppressGuideContext.Provider>
  );
}

/** 提供工作区级新手引导调度；仅在用户触发引导或分区气泡时按需加载重型导览目录与 TDesign Guide。 */
export function UserGuideProvider({
  children,
  autoOpenFirstVisit = import.meta.env.MODE !== "test",
}: {
  children: ReactNode;
  autoOpenFirstVisit?: boolean;
}) {
  const location = useLocation();
  const [activeTour, setActiveTour] = useState<TourRequest | null>(null);
  const [currentStep, setCurrentStep] = useState(-1);
  const counterRef = useRef(0);
  const locationKey = `${location.pathname}${location.search}`;
  const prevLocationRef = useRef(locationKey);

  const startPlatformTour = useCallback(() => {
    counterRef.current += 1;
    setActiveTour({ id: `platform-${counterRef.current}`, kind: "platform", locationKey });
    setCurrentStep(0);
  }, [locationKey]);

  const startPageTour = useCallback(() => {
    counterRef.current += 1;
    setActiveTour({
      id: `page-${counterRef.current}`,
      kind: "page",
      pathname: location.pathname,
      search: location.search,
      locationKey,
    });
    setCurrentStep(0);
  }, [location.pathname, location.search, locationKey]);

  const startSectionTour = useCallback(
    (sectionId: SectionGuideId) => {
      counterRef.current += 1;
      setActiveTour({ id: `section-${sectionId}-${counterRef.current}`, kind: "section", sectionId, locationKey });
      setCurrentStep(0);
    },
    [locationKey],
  );

  const closeTour = useCallback(() => {
    setActiveTour(null);
    setCurrentStep(-1);
  }, []);

  useEffect(() => {
    if (prevLocationRef.current === locationKey) return;
    prevLocationRef.current = locationKey;
    if (activeTour && activeTour.kind !== "platform") {
      closeTour();
    }
  }, [locationKey, activeTour, closeTour]);

  useEffect(() => {
    if (!autoOpenFirstVisit || activeTour) return;
    const routeKey = resolveRouteGuideKey(location.pathname, location.search);
    if (!FIRST_VISIT_AUTO_GUIDE_ROUTES.has(routeKey)) return;
    const storageKey = `${FIRST_VISIT_STORAGE_PREFIX}${routeKey}`;
    if (readBrowserStorage("localStorage", storageKey) === "1") return;
    const timer = window.setTimeout(() => {
      if (document.querySelector('[data-slot="dialog-content"], [data-slot="drawer-content"]')) return;
      writeBrowserStorage("localStorage", storageKey, "1");
      void preloadUserGuideRuntime().then(() => {
        counterRef.current += 1;
        setActiveTour({
          id: `auto-${routeKey}-${counterRef.current}`,
          kind: "page",
          pathname: location.pathname,
          search: location.search,
          locationKey,
        });
        setCurrentStep(0);
      });
    }, 240);
    return () => window.clearTimeout(timer);
  }, [activeTour, autoOpenFirstVisit, location.pathname, location.search, locationKey]);

  const value = useMemo<UserGuideContextValue>(
    () => ({ locationKey, activeTour, startPlatformTour, startPageTour, startSectionTour }),
    [locationKey, activeTour, startPlatformTour, startPageTour, startSectionTour],
  );

  const TourOverlay = loadedRuntime?.UserGuideTourOverlay ?? LazyUserGuideTourOverlay;
  return (
    <UserGuideContext.Provider value={value}>
      {children}
      {activeTour && currentStep >= 0 && (
        loadedRuntime ? (
          <TourOverlay
            request={activeTour}
            currentStep={currentStep}
            onStepChange={setCurrentStep}
            onClose={closeTour}
          />
        ) : (
          <Suspense fallback={null}>
            <TourOverlay
              request={activeTour}
              currentStep={currentStep}
              onStepChange={setCurrentStep}
              onClose={closeTour}
            />
          </Suspense>
        )
      )}
    </UserGuideContext.Provider>
  );
}

/** 仅在挂载了 UserGuideProvider 且未处于浮层抑制作用域时显示页头引导触发器。 */
export function useHasPageHeaderGuide(): boolean {
  const guide = useContext(UserGuideContext);
  const suppressed = useContext(SuppressGuideContext);
  return Boolean(guide) && !suppressed;
}

/** 页头与对话顶部共享的「新手引导」触发按钮。 */
export function PageHeaderGuideToggle({ size = "default" }: { size?: "default" | "sm" } = {}) {
  const { t } = useI18n();
  const guide = useContext(UserGuideContext);
  const suppressed = useContext(SuppressGuideContext);
  const anchorRef = useRef<HTMLButtonElement | null>(null);
  const [insideOverlay, setInsideOverlay] = useState(false);

  useEffect(() => {
    if (anchorRef.current?.closest('[data-slot="drawer-content"], [data-slot="dialog-content"]')) {
      setInsideOverlay(true);
    }
  }, []);

  if (!guide || suppressed || insideOverlay) return null;

  const isRunning = guide.activeTour?.kind === "page" && guide.activeTour.locationKey === guide.locationKey;

  return (
    <Button
      ref={anchorRef}
      type="button"
      variant={isRunning ? "secondary" : "outline"}
      size={size}
      onPointerEnter={() => { void preloadUserGuideRuntime(); }}
      onFocus={() => { void preloadUserGuideRuntime(); }}
      onClick={guide.startPageTour}
      data-guide-toggle="page"
    >
      <HelpCircle className={size === "sm" ? "size-3.5" : "size-4"} aria-hidden="true" />
      <span>{t("userGuide.trigger.page")}</span>
    </Button>
  );
}

/** 复杂分区标题旁的 ? 问号提示：未展开时仅渲染轻量触发按钮，点击后懒加载动态速查浮层。 */
export function SectionQuestionGuideButton({ sectionId }: { sectionId: SectionGuideId }) {
  const { t } = useI18n();
  const guide = useContext(UserGuideContext);
  const [activated, setActivated] = useState(false);
  const [popupOpen, setPopupOpen] = useState(false);

  if (!guide) return null;

  const ariaLabel = t("userGuide.trigger.sectionAria", { title: t(SECTION_TITLE_KEYS[sectionId]) });

  if (!activated) {
    return (
      <Button
        type="button"
        variant="ghost"
        size="icon"
        data-slot="guide-question-trigger"
        data-section-guide-trigger={sectionId}
        aria-label={ariaLabel}
        aria-expanded={false}
        onPointerEnter={() => { void preloadUserGuideRuntime(); }}
        onFocus={() => { void preloadUserGuideRuntime(); }}
        onClick={() => {
          setActivated(true);
          setPopupOpen(true);
        }}
        className={cn(
          "size-5 min-h-5 shrink-0 rounded-full border border-border bg-surface-subtle p-0 text-xs text-muted-foreground hover:border-console-focus/50 hover:text-foreground",
        )}
      >
        <HelpCircle className="size-3.5" aria-hidden="true" />
      </Button>
    );
  }

  const SectionPopup = loadedRuntime?.UserGuideSectionPopup ?? LazyUserGuideSectionPopup;
  if (loadedRuntime) {
    return (
      <SectionPopup
        sectionId={sectionId}
        open={popupOpen}
        onOpenChange={setPopupOpen}
        onStartSection={guide.startSectionTour}
      />
    );
  }
  return (
    <Suspense fallback={null}>
      <SectionPopup
        sectionId={sectionId}
        open={popupOpen}
        onOpenChange={setPopupOpen}
        onStartSection={guide.startSectionTour}
      />
    </Suspense>
  );
}

/** 读取新手引导上下文，供菜单入口组件使用。 */
export function useUserGuideContext(): UserGuideContextValue | null {
  return useContext(UserGuideContext);
}
