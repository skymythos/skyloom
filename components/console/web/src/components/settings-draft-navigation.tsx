import { useI18n } from "./use-i18n";
import { createContext, lazy, Suspense, useCallback, useContext, useEffect, useMemo, useReducer, useRef, type ReactNode } from "react";
import { useBlocker } from "react-router-dom";
import { Button } from "./ui/button";
import type { SettingsNavigationLocation } from "../lib/platform-model-settings";

const LazyDialog = lazy(() => import("./ui/dialog").then((module) => ({ default: module.Dialog })));

export type DraftNavigationCopy = {
  title: string;
  description: string;
  leaveLabel: string;
  saveAndLeaveLabel?: string;
  onSaveAndLeave?: () => Promise<boolean>;
};
export type DraftNavigationRetention = (current: SettingsNavigationLocation, next: SettingsNavigationLocation) => boolean;
type DraftRegistration = { dirty: boolean; pending: boolean; copy?: DraftNavigationCopy; retainsDraft?: DraftNavigationRetention };
type NavigationAction = () => void;
type SettingsDraftNavigationContextValue = {
  register: (id: symbol, registration: DraftRegistration) => () => void;
  allowNavigation: (action: NavigationAction) => void;
};

const SettingsDraftNavigationContext = createContext<SettingsDraftNavigationContextValue | null>(null);
const navigationSearchKeys = ["section", "gateway", "organization", "targetWorkspace", "environment", "conversation", "runtimeTab", "automationTab", "step"] as const;
const run = (action: NavigationAction) => action();

export function SettingsDraftNavigationProvider({ children }: { children: ReactNode }) { const { t } = useI18n();
  const registrations = useRef(new Map<symbol, DraftRegistration>());
  const bypassNextNavigation = useRef(false);
  const [version, refresh] = useReducer((value: number) => value + 1, 0);
  const register = useCallback((id: symbol, registration: DraftRegistration) => {
    registrations.current.set(id, registration);
    refresh();
    return () => {
      if (!registrations.current.delete(id)) return;
      refresh();
    };
  }, []);
  const allowNavigation = useCallback((action: NavigationAction) => {
    bypassNextNavigation.current = true;
    action();
    queueMicrotask(() => { bypassNextNavigation.current = false; });
  }, []);
  const state = aggregateDraftState(registrations.current);
  const blocker = useBlocker(({ currentLocation, nextLocation }) => {
    if (bypassNextNavigation.current) {
      bypassNextNavigation.current = false;
      return false;
    }
    const losesDraft = [...registrations.current.values()].some((registration) =>
      (registration.dirty || registration.pending) && !registration.retainsDraft?.(currentLocation, nextLocation));
    return losesDraft && settingsTargetChanged(currentLocation, nextLocation);
  });

  useEffect(() => {
    if (blocker.state !== "blocked" || state.dirty || state.pending) return;
    blocker.proceed();
  }, [blocker, state.dirty, state.pending, version]);

  useEffect(() => {
    if (!state.dirty && !state.pending) return;
    const prevent = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", prevent);
    return () => window.removeEventListener("beforeunload", prevent);
  }, [state.dirty, state.pending]);

  const value = useMemo(() => ({ register, allowNavigation }), [allowNavigation, register]);
  const saveAndLeave = async () => {
    if (blocker.state !== "blocked" || state.pending || !state.copy?.onSaveAndLeave) return;
    const saved = await state.copy.onSaveAndLeave();
    if (saved && blocker.state === "blocked") blocker.proceed();
  };
  return <SettingsDraftNavigationContext.Provider value={value}>
    {children}
    {blocker.state === "blocked" && (
      <Suspense fallback={null}>
        <LazyDialog
          open
          title={state.pending ? t("settings.settingsDraftNavigation.savingSettings") : state.copy?.title ?? t("settings.settingsDraftNavigation.discardUnsavedSettings")}
          layer="nested"
          closeDisabled={state.pending}
          onClose={() => { if (!state.pending && blocker.state === "blocked") blocker.reset(); }}
          footer={state.pending
            ? <Button disabled>{t("settings.settingsDraftNavigation.saving")}</Button>
            : <>
              <Button variant="outline" onClick={() => { if (blocker.state === "blocked") blocker.reset(); }}>{t("settings.settingsDraftNavigation.continueEditing")}</Button>
              <Button variant="outline" onClick={() => { if (blocker.state === "blocked") blocker.proceed(); }}>{state.copy?.leaveLabel ?? t("settings.settingsDraftNavigation.discardChangesAndLeave")}</Button>
              {state.copy?.onSaveAndLeave && state.copy.saveAndLeaveLabel && <Button onClick={() => void saveAndLeave()}>{state.copy.saveAndLeaveLabel}</Button>}
            </>}
        >
          <p className="text-sm leading-6 text-muted-foreground">{state.pending ? t("settings.settingsDraftNavigation.waitUntilSavingFinishesBeforeLeavingThisSettingsPage") : state.copy?.description ?? t("settings.settingsDraftNavigation.leavingWillClearUnsavedInputSavedConfigurationWillRemain")}</p>
        </LazyDialog>
      </Suspense>
    )}
  </SettingsDraftNavigationContext.Provider>;
}

export function useSettingsDraftNavigation(dirty: boolean, pending: boolean, copy?: DraftNavigationCopy, retainsDraft?: DraftNavigationRetention) {
  const context = useContext(SettingsDraftNavigationContext);
  const id = useRef(Symbol("settings-draft-navigation"));
  useEffect(() => context?.register(id.current, { dirty, pending, copy, retainsDraft }), [context, dirty, pending, copy, retainsDraft]);
  return { allowNavigation: context?.allowNavigation ?? run };
}

export function useAllowSettingsDraftNavigation() {
  return useContext(SettingsDraftNavigationContext)?.allowNavigation ?? run;
}

function aggregateDraftState(registrations: Map<symbol, DraftRegistration>): DraftRegistration {
  let dirty = false;
  let pending = false;
  let copy: DraftNavigationCopy | undefined;
  for (const registration of registrations.values()) {
    dirty ||= registration.dirty;
    pending ||= registration.pending;
    if ((registration.dirty || registration.pending) && registration.copy) copy = registration.copy;
  }
  return { dirty, pending, copy };
}

function settingsTargetChanged(currentLocation: { pathname: string; search: string }, nextLocation: { pathname: string; search: string }): boolean {
  if (currentLocation.pathname !== nextLocation.pathname) return true;
  const currentSearch = new URLSearchParams(currentLocation.search);
  const nextSearch = new URLSearchParams(nextLocation.search);
  return navigationSearchKeys.some((key) => currentSearch.get(key) !== nextSearch.get(key));
}
