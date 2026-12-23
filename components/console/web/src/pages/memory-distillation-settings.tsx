import { useI18n } from "../components/use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { BrainCircuit, CheckCircle2, RefreshCw, SlidersHorizontal, X } from "lucide-react";
import { Button } from "../components/ui/button";
import { Drawer, DrawerClose, DrawerContent, DrawerDescription, DrawerTitle } from "../components/ui/drawer";
import { Switch } from "../components/ui/switch";
import { getMemoryDistillation, saveMemoryDistillation, type MemoryDistillationOverview } from "../lib/memory-distillation-api";
import { ApiClientError } from "../api/errors";
import { PageFormField, PageSection } from "../components/product/page";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { retainsPlatformModelDraft } from "../lib/platform-model-settings";

import { SaveButton } from "../components/ui/save-button";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useSettingsMutation } from "../lib/settings-mutation";

type Draft = { enabled: boolean };
const queryKey = ["admin", "memory-distillation"] as const;
function draftFrom(value: MemoryDistillationOverview): Draft { return { enabled: value.enabled }; }

function statusCopy(status: MemoryDistillationOverview["status"], t: Translator = fallbackTranslator): { label: string; className: string } {
  switch (status) {
    case "disabled": return { label: t("memory.memoryDistillationSettings.disabled"), className: "text-muted-foreground" };
    case "ready": return { label: t("memory.memoryDistillationSettings.waitingForProcessing"), className: "text-warning" };
    default: return { label: t("memory.memoryDistillationSettings.notConfigured"), className: "text-muted-foreground" };
  }
}


function saveError(error: unknown, t: Translator = fallbackTranslator) {
  if (error instanceof ApiClientError && (error.status === 409 || /revision|conflict/i.test(error.code))) return t("memory.memoryDistillationSettings.failedToSaveConfigurationHasBeenUpdated");
  return t("memory.memoryDistillationSettings.failedToSaveTheEditedContentHas");
}

export function MemoryDistillationSettings({ pollIntervalMs = 15_000, inline = false }: { pollIntervalMs?: number; inline?: boolean }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const editorTriggerRef = useRef<HTMLButtonElement>(null);
  const loadedOverviewRef = useRef<MemoryDistillationOverview | null>(null);
  const [editorOpen, setEditorOpen] = useState(false);
  const [draft, setDraft] = useState<Draft>({ enabled: false });
  const [loaded, setLoaded] = useState<Draft & { revision: number } | null>(null);
  const settings = useQuery({ queryKey, queryFn: async () => {
    const value = await getMemoryDistillation();
    if (loadedOverviewRef.current === null) loadedOverviewRef.current = value;
    return value;
  }, retry: false, refetchInterval: adaptivePollInterval({ baseMs: pollIntervalMs, maxMs: Math.max(pollIntervalMs * 4, 60_000) }) });
  const overview = settings.data;

  useEffect(() => {
    if (!overview || loaded !== null) return;
    const initial = loadedOverviewRef.current ?? overview;
    setDraft(draftFrom(initial));
    setLoaded({ enabled: initial.enabled, revision: initial.revision });
  }, [loaded, overview]);

  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: () => {
      if (!loaded) throw new LocalizedError("memory.memoryDistillationSettings.theConfigurationHasNotBeenLoadedYet");
      return saveMemoryDistillation({
        enabled: draft.enabled,
        expectedRevision: loaded.revision,
      });
    },
    onSuccess: async (saved) => {
      await queryClient.cancelQueries({ queryKey });
      queryClient.setQueryData(queryKey, saved);
      loadedOverviewRef.current = saved;
      setDraft(draftFrom(saved));
      setLoaded({ enabled: saved.enabled, revision: saved.revision });
      if (!inline) setEditorOpen(false);
    },
  });

  const reload = async () => {
    const result = await settings.refetch();
    if (result.isSuccess && result.data) {
      loadedOverviewRef.current = result.data;
      setDraft(draftFrom(result.data));
      setLoaded({ enabled: result.data.enabled, revision: result.data.revision });
      save.reset();
    }
  };
  const closeEditor = () => {
    if (save.isPending) return;
    if (overview) {
      loadedOverviewRef.current = overview;
      setDraft(draftFrom(overview));
      setLoaded({ enabled: overview.enabled, revision: overview.revision });
    }
    setEditorOpen(false);
  };
  const state = overview ? statusCopy(overview.status, t) : { label: settings.isError ? t("memory.memoryDistillationSettings.readFailed") : t("memory.memoryDistillationSettings.loading"), className: settings.isError ? "text-destructive" : "text-muted-foreground" };
  const dirty = loaded !== null && draft.enabled !== loaded.enabled;
  const saveStatus = dirty ? t("settings.modelSettings.unsaved") : t("settings.modelSettings.noChanges");
  useSettingsDraftNavigation(inline && dirty, inline && save.isPending, undefined, inline ? retainsPlatformModelDraft : undefined);

  if (inline)
    return (
      <div
        data-slot="memory-distillation-inline"
        className="flex h-full min-h-0 flex-col"
      >
        <div className="min-h-0 flex-1 space-y-6 overflow-y-auto pb-6">
          <PageSection
            title={t(
              "memory.memoryDistillationSettings.memoryAutomaticRefiningConfiguration",
            )}
            description={t(
              "memory.memoryDistillationSettings.itWillTakeEffectDynamicallyAfterSaving",
            )}
            actions={
              <Button
                size="sm"
                variant="outline"
                onClick={() => void reload()}
                disabled={settings.isFetching || save.isPending}
              >
                <RefreshCw size={14} />
                {t("memory.memoryDistillationSettings.reload_5982c4")}
              </Button>
            }
          >
            <PageFormField
              label={t("memory.memoryDistillationSettings.automaticRefining")}
              htmlFor="memory-distillation-enabled"
              hint={t(
                "memory.memoryDistillationSettings.processingIsSuspendedAfterClosingQueuedEvidence",
              )}
            >
              <Switch
                id="memory-distillation-enabled"
                aria-label={t(
                  "memory.memoryDistillationSettings.enableMemoryAutomaticRefining",
                )}
                checked={draft.enabled}
                disabled={!loaded || save.isPending}
                onCheckedChange={(enabled) => setDraft({ enabled })}
              />
            </PageFormField>
            {settings.isError && (
              <p role="alert" className="mt-4 text-xs text-destructive">
                {t(
                  "memory.memoryDistillationSettings.unableToReadMemoryRefinementSettings",
                )}
              </p>
            )}
            {!loaded && !settings.isError && (
              <p role="status" className="mt-4 text-xs text-muted-foreground">
                {t("memory.memoryDistillationSettings.loadingSavedSettings")}
              </p>
            )}
            {save.isError && (
              <p role="alert" className="mt-4 text-xs text-destructive">
                {saveError(save.error, t)}
              </p>
            )}
          </PageSection>
        </div>
        <div className="flex shrink-0 items-center justify-between gap-4 border-t border-border py-4">
          <span role="status" className="text-xs text-muted-foreground">
            {saveStatus}
          </span>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              disabled={save.isPending || !dirty}
              onClick={() => {
                if (loaded) setDraft({ enabled: loaded.enabled });
                save.reset();
              }}
            >
              {t("common.cancel")}
            </Button>
            <SaveButton
              type="button"
              pending={save.isPending}
              disabled={!dirty}
              onClick={() => save.mutate()}
            >
              {t("memory.memoryDistillationSettings.saveSettings")}
            </SaveButton>
          </div>
        </div>
      </div>
    );

  return (
    <>
      <section
        className="flex gap-4 border-b border-border py-5 flex-row items-center justify-between"
        aria-label={t(
          "memory.memoryDistillationSettings.memoryAutomaticRefining",
        )}
        data-slot="memory-distillation-summary"
      >
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <BrainCircuit size={17} />
            <h2 className="text-sm font-semibold text-foreground">
              {t("memory.memoryDistillationSettings.memoryAutomaticRefining")}
            </h2>
            <span
              className={`inline-flex items-center gap-1 text-xs ${state.className}`}
            >
              <CheckCircle2 size={13} />
              {state.label}
            </span>
          </div>
          <p className="mt-1 max-w-[72ch] text-xs leading-5 text-muted-foreground">
            {overview
              ? t(
                  "memory.memoryDistillationSettings.itWillTakeEffectDynamicallyAfterSaving",
                )
              : settings.isError
                ? t(
                    "memory.memoryDistillationSettings.unableToReadMemoryRefinementSettings",
                  )
                : t("memory.memoryDistillationSettings.loadingSavedSettings")}
          </p>
        </div>
        <div className="flex shrink-0 flex-wrap gap-2">
          <Button
            ref={editorTriggerRef}
            size="sm"
            variant="outline"
            onClick={() => setEditorOpen(true)}
            disabled={settings.isLoading}
          >
            <SlidersHorizontal size={15} />
            {t("memory.memoryDistillationSettings.configurationRefinement")}
          </Button>
          {settings.isError && (
            <Button size="sm" variant="outline" onClick={() => void reload()}>
              <RefreshCw size={14} />
              {t("memory.memoryDistillationSettings.reload")}
            </Button>
          )}
        </div>
      </section>
      <Drawer
        open={editorOpen}
        onOpenChange={(open) => {
          if (!open) closeEditor();
          else setEditorOpen(true);
        }}
      >
        <DrawerContent
          className="flex flex-col w-[min(38rem,94vw)]"
          aria-describedby="memory-distillation-drawer-description"
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            editorTriggerRef.current?.focus();
          }}
        >
          <header className="flex shrink-0 items-start justify-between gap-3 border-b border-border px-5 py-4">
            <div>
              <DrawerTitle className="text-base font-semibold">
                {t("memory.memoryDistillationSettings.memoryAutomaticRefining")}
              </DrawerTitle>
              <DrawerDescription
                id="memory-distillation-drawer-description"
                className="mt-1 text-xs leading-5 text-muted-foreground"
              >
                {t(
                  "memory.memoryDistillationSettings.itWillTakeEffectDynamicallyAfterSaving",
                )}
              </DrawerDescription>
            </div>
            <DrawerClose asChild>
              <Button
                size="icon"
                variant="ghost"
                aria-label={t(
                  "memory.memoryDistillationSettings.turnOffMemoryAutomaticRefiningConfiguration",
                )}
                disabled={save.isPending}
              >
                <X size={17} />
              </Button>
            </DrawerClose>
          </header>
          <div className="min-h-0 flex-1 overflow-y-auto p-5">
            <section
              aria-label={t(
                "memory.memoryDistillationSettings.memoryAutomaticRefiningConfiguration",
              )}
              className="space-y-5"
            >
              <div className="flex items-center justify-between gap-4 border-b border-border pb-4">
                <div>
                  <label
                    htmlFor="memory-distillation-enabled"
                    className="block text-sm font-semibold text-foreground"
                  >
                    {t("memory.memoryDistillationSettings.automaticRefining")}
                  </label>
                  <p className="mt-1 text-xs leading-5 text-muted-foreground">
                    {t(
                      "memory.memoryDistillationSettings.processingIsSuspendedAfterClosingQueuedEvidence",
                    )}
                  </p>
                </div>
                <Switch
                  id="memory-distillation-enabled"
                  aria-label={t(
                    "memory.memoryDistillationSettings.enableMemoryAutomaticRefining",
                  )}
                  checked={draft.enabled}
                  disabled={save.isPending}
                  onCheckedChange={(enabled) =>
                    setDraft((current) => ({ ...current, enabled }))
                  }
                />
              </div>
              {save.isError && (
                <div
                  role="alert"
                  className="flex flex-wrap items-center gap-2 text-xs text-destructive"
                >
                  <span>{saveError(save.error, t)}</span>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => void reload()}
                    disabled={save.isPending}
                  >
                    <RefreshCw size={14} />
                    {t("memory.memoryDistillationSettings.reload_5982c4")}
                  </Button>
                </div>
              )}
              <div className="flex justify-end border-t border-border pt-4">
                <SaveButton
                  type="button"
                  pending={save.isPending}
                  disabled={!overview}
                  onClick={() => save.mutate()}
                >
                  {t("memory.memoryDistillationSettings.saveSettings")}
                </SaveButton>
              </div>
            </section>
            <section
              className="mt-6 border-t border-border pt-5"
              aria-label={t(
                "memory.memoryDistillationSettings.memoryRefinementStatus",
              )}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-sm font-semibold text-foreground">
                  {t("memory.memoryDistillationSettings.processingStatus")}
                </h3>
                <span className={`text-xs ${state.className}`}>
                  {state.label}
                </span>
              </div>
            </section>
          </div>
        </DrawerContent>
      </Drawer>
    </>
  );
}
