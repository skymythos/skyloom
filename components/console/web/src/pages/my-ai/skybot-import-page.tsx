import { useEffect, useRef, useState } from "react";
import { ArrowLeft, ExternalLink, X } from "lucide-react";
import { Link } from "react-router-dom";
import { MyAiPageFrame as PageFrame, PageHeader, PageSection, PageState } from "../../components/product/page";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "../../components/ui/alert";
import { AlertDialog } from "../../components/ui/alert-dialog";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Disclosure, DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../../components/ui/disclosure";
import { Drawer, DrawerClose, DrawerContent, DrawerDescription, DrawerTitle } from "../../components/ui/drawer";
import { FilePicker, FileUpload } from "../../components/ui/file-upload";
import { useI18n } from "../../components/use-i18n";
import { importCategories, itemImportCategory } from "../../lib/skybot-import-diff";
import { SkyBotImportDownload } from "./skybot-import-download";
import { useSkyBotImportController, type SkyBotImportController } from "./skybot-import-controller";
import { ImportActionBar, SkyBotImportWorkbench, importCategoryLabels, statusBadgeConfig } from "./skybot-import-workbench";

type Props = { ownerId: string; workspaceId: string; fromAccount?: boolean; onBack: () => void };

export function SkyBotImportPage(props: Props) {
  return <ScopedSkyBotImportPage key={`${props.ownerId}:${props.workspaceId}`} {...props} />;
}

function ScopedSkyBotImportPage({ ownerId, workspaceId, fromAccount = false, onBack }: Props) {
  const { t, formatError } = useI18n();
  const controller = useSkyBotImportController(ownerId, workspaceId);
  const [confirming, setConfirming] = useState(false);
  const [guideOpen, setGuideOpen] = useState(false);
  const frame = useRef<HTMLDivElement>(null);
  const backButton = useRef<HTMLButtonElement>(null);
  const short = useShortImportHeader(frame, backButton);
  const { source, fileError, workspaceName, canSubmit } = controller;
  const workspace = workspaceName || workspaceId;
  const hasPersonal = controller.pending.some(item => itemImportCategory(item) === "instructions");
  const hasProject = controller.pending.some(item => itemImportCategory(item) === "project-instructions");
  const hasSkills = controller.pending.some(item => item.kind === "skill");
  const hasMcps = controller.pending.some(item => item.kind === "mcp");
  const hasSessions = controller.pending.some(item => item.kind === "session");
  const hasUpdatableMcp = controller.pending.some(item => item.kind === "mcp" && controller.diffs.get(item.id)?.existingMCP !== undefined);
  const credentialNotice = hasUpdatableMcp ? ` ${t("skybot.import.confirmMcpCredentials")}` : "";
  const sessionNotice = hasSessions ? ` ${t("skybot.import.confirmSessions", { workspace })}` : "";
  const confirmation = hasSkills && hasMcps
    ? `${t("skybot.import.confirmWorkspace", { workspace })}${credentialNotice}${sessionNotice}`
    : hasSkills
      ? `${t("skybot.import.confirmWorkspaceSkills", { workspace })}${sessionNotice}`
      : hasMcps
        ? `${t("skybot.import.confirmWorkspaceMcps", { workspace })}${credentialNotice}${sessionNotice}`
        : hasPersonal && hasProject
          ? `${t("skybot.import.confirmBothInstructions")}${sessionNotice}`
          : hasProject
            ? `${t("skybot.import.confirmProjectInstructions")}${sessionNotice}`
            : hasPersonal
              ? `${t("skybot.import.confirmInstructions")}${sessionNotice}`
              : t("skybot.import.confirmSessions", { workspace });
  const back = <span className="inline-flex flex-wrap items-center gap-2">
    {fromAccount && <><Button variant="link" size="inline" asChild><Link to="/account/profile"><ArrowLeft className="size-3.5" aria-hidden="true" />{t("shell.navigation.backToPersonalSettings")}</Link></Button><span aria-hidden="true">/</span></>}
    <Button ref={backButton} variant="link" size="inline" disabled={controller.busy} onClick={onBack}>{t("chat.myAiNavigation.aboutMe")}</Button>
  </span>;

  return <PageFrame ref={frame} variant="workbench" className="gap-2 overflow-hidden">
    <div className="shrink-0"><PageHeader title={t("skybot.import.title")} description={short ? undefined : t("skybot.import.description")} breadcrumb={short ? undefined : back} actions={short ? back : undefined} /></div>
    {source && <PackageSummary controller={controller} onGuide={() => setGuideOpen(true)} />}
    {source && source.items.length > 0 ? <SkyBotImportWorkbench controller={controller} onConfirm={() => setConfirming(true)} /> : <>
      <div className="min-h-0 flex-1 space-y-5 overflow-auto pb-4">
        {!source && <>
          <ConnectorPushSection controller={controller} workspaceId={workspaceId} />
          <PageSection title={t("skybot.import.fallbackUploadTitle")} description={t("skybot.import.fallbackUploadDesc")}>
            <FileUpload ariaLabel={t("skybot.import.chooseFile")} title={t("skybot.import.chooseFile")} description={t("skybot.import.scan")} accept=".zip,application/zip" disabled={controller.blocked} onFiles={controller.selectFile} />
          </PageSection>
        </>}
        {fileError !== undefined && <p role="alert" className="text-xs text-destructive">{formatError(fileError, "skybot.import.invalidPackage")}</p>}
        {source?.items.length === 0 && <PageState kind="empty" title={t("skybot.import.empty")} />}
      </div>
      <ImportActionBar controller={controller} onConfirm={() => undefined} />
    </>}
    <AlertDialog open={confirming} title={t("skybot.import.confirmTitle")} description={confirmation} cancelLabel={t("common.cancel")} actionLabel={t("skybot.import.confirmTitle")} actionDisabled={!canSubmit} actionVariant="default" onCancel={() => setConfirming(false)} onAction={() => { setConfirming(false); void controller.submit().catch(() => undefined); }}>
      <ImportConfirmSummary controller={controller} workspace={workspace} />
    </AlertDialog>
    <ImportGuide open={guideOpen} onOpenChange={setGuideOpen} />
  </PageFrame>;
}

function ImportConfirmSummary({ controller, workspace }: { controller: SkyBotImportController; workspace: string }) {
  const { t } = useI18n();
  const groups = importCategories
    .map(category => ({ category, items: controller.pending.filter(item => itemImportCategory(item) === category) }))
    .filter(group => group.items.length > 0);
  const categoryTargets: Record<(typeof importCategories)[number], string> = {
    instructions: t("skybot.import.confirmTargetPersonal"),
    "project-instructions": t("skybot.import.confirmTargetProject"),
    skill: t("skybot.import.confirmTargetWorkspace", { workspace }),
    mcp: t("skybot.import.confirmTargetWorkspace", { workspace }),
    session: t("skybot.import.confirmTargetSessions"),
  };

  return (
    <div className="space-y-3">
      <p className="text-xs text-muted-foreground">{t("skybot.import.chosen", { count: controller.pending.length })}</p>
      <div className="divide-y divide-border-soft overflow-hidden rounded-lg border border-border">
        {groups.map(({ category, items }) => (
          <div key={category}>
            <div className="flex flex-wrap items-center justify-between gap-2 bg-muted/30 px-3 py-2 text-xs">
              <div className="flex items-center gap-2">
                <span className="font-medium text-foreground">{t(importCategoryLabels[category])}</span>
                <Badge tone="muted">{items.length}</Badge>
              </div>
              <span className="text-muted-foreground">{categoryTargets[category]}</span>
            </div>
            <ul aria-label={t(importCategoryLabels[category])} className="divide-y divide-border-soft bg-surface-overlay">
              {items.map(item => {
                const diff = controller.diffs.get(item.id);
                const badge = diff && diff.status !== "error" ? statusBadgeConfig[diff.status] : undefined;
                const createName = diff?.targetProject?.mode === "create"
                  ? diff.targetProject.projectName?.trim() || item.projectName?.trim() || item.name
                  : item.projectName?.trim() || item.name;
                const projectTargetLabel = category === "project-instructions"
                  ? diff?.targetProjectObj
                    ? diff.targetProjectObj.name
                    : t("skybot.import.confirmCreateProject", { name: createName })
                  : undefined;
                return (
                  <li key={item.id} className="flex min-w-0 items-center justify-between gap-3 px-3 py-1.5 text-xs">
                    <div className="min-w-0 flex-1">
                      <span className="break-all font-medium text-foreground">{item.name}</span>
                      {projectTargetLabel && <span className="ml-2 break-words text-muted-foreground">{projectTargetLabel}</span>}
                    </div>
                    {badge && <Badge tone={badge.tone} className="shrink-0">{t(badge.label)}</Badge>}
                  </li>
                );
              })}
            </ul>
          </div>
        ))}
      </div>
    </div>
  );
}

function ConnectorPushSection({ controller, workspaceId }: { controller: SkyBotImportController; workspaceId: string }) {
  const { t } = useI18n();
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  const deepLinkUrl = `skymythos-connector://pack-config?server=${encodeURIComponent(origin)}&workspace=${encodeURIComponent(workspaceId)}`;
  const status = controller.connectorStatus.data;
  const deviceLabel = status?.deviceName || "SkyBot";

  return (
    <PageSection title={t("skybot.import.connectorPushTitle")} description={t("skybot.import.connectorPushDesc")}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-2 text-xs">
          {controller.connectorStatus.isPending ? (
            <Badge tone="muted">{t("skybot.import.connectorStatusChecking")}</Badge>
          ) : status?.online ? (
            <>
              <Badge tone="success">{t("skybot.import.connectorStatusOnline")}</Badge>
              <span className="text-muted-foreground">{t("skybot.import.connectorDeviceOnline", { device: deviceLabel })}</span>
            </>
          ) : status?.paired ? (
            <>
              <Badge tone="warning">{t("skybot.import.connectorStatusOffline")}</Badge>
              <span className="text-muted-foreground">{t("skybot.import.connectorDeviceOffline", { device: deviceLabel })}</span>
            </>
          ) : (
            <>
              <Badge tone="muted">{t("skybot.import.connectorStatusUnpaired")}</Badge>
              <span className="text-muted-foreground">{t("skybot.import.connectorNotPairedHint")}</span>
            </>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-3">
          {controller.blocked ? (
            <Button disabled>{t("skybot.import.launchConnectorSync")}</Button>
          ) : (
            <Button asChild>
              <a href={deepLinkUrl} onClick={() => controller.startAwaitingPush()}>
                <ExternalLink className="size-4" aria-hidden="true" />
                {t("skybot.import.launchConnectorSync")}
              </a>
            </Button>
          )}
        </div>

        {controller.awaitingPush && (
          <Alert variant="default">
            <AlertTitle>{t("skybot.import.awaitingPushTitle")}</AlertTitle>
            <AlertDescription className="text-xs">{t("skybot.import.awaitingPushDesc")}</AlertDescription>
            <AlertAction>
              <Button size="sm" variant="outline" onClick={() => void controller.checkStagingNow()}>{t("skybot.import.checkNow")}</Button>
              <Button size="sm" variant="ghost" onClick={controller.cancelAwaitingPush}>{t("skybot.import.cancelWaiting")}</Button>
            </AlertAction>
          </Alert>
        )}

        {controller.stagingNotice && (
          <Alert variant={controller.stagingNotice.kind === "error" ? "destructive" : "warning"}>
            <AlertDescription className="text-xs">
              {t(controller.stagingNotice.kind === "error" ? "skybot.import.stagingLoadFailed" : "skybot.import.stagingNotFound")}
            </AlertDescription>
          </Alert>
        )}

        <Disclosure title={t("skybot.import.notInstalledTitle")}>
          <SkyBotImportDownload />
        </Disclosure>
      </div>
    </PageSection>
  );
}

function useShortImportHeader(ref: { current: HTMLDivElement | null }, back: { current: HTMLButtonElement | null }) {
  const [short, setShort] = useState(false);
  const previous = useRef(false);
  const restoreFocus = useRef(false);
  useEffect(() => {
    const element = ref.current;
    if (!element) return;
    const update = () => {
      const height = element.getBoundingClientRect().height;
      if (height <= 0) return;
      const next = height < 480;
      if (next !== previous.current && document.activeElement === back.current) restoreFocus.current = true;
      previous.current = next;
      setShort(next);
    };
    update();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(update);
    observer.observe(element);
    return () => observer.disconnect();
  }, [ref, back]);
  useEffect(() => {
    if (!restoreFocus.current) return;
    restoreFocus.current = false;
    back.current?.focus({ preventScroll: true });
  }, [short, back]);
  return short;
}

function PackageSummary({ controller, onGuide }: { controller: SkyBotImportController; onGuide: () => void }) {
  const { t } = useI18n();
  const picker = useRef<HTMLInputElement>(null);
  const warnings = controller.source?.warnings ?? [];
  const grouped = new Map<string, number>();
  for (const warning of warnings) grouped.set(warning, (grouped.get(warning) ?? 0) + 1);
  return <div className="shrink-0 space-y-2 text-xs">
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
      <span className="min-w-0 break-all font-medium">{controller.fileName}</span>
      <span className="text-muted-foreground">{t("skybot.import.itemCount", { count: controller.source?.items.length ?? 0 })}</span>
      <Button variant="link" size="inline" disabled={controller.blocked} onClick={controller.uploadNewPackage}>{t("skybot.import.uploadNewPackage")}</Button>
      <Button variant="link" size="inline" disabled={controller.blocked} onClick={() => picker.current?.click()}>{t("skybot.import.replacePackage")}</Button>
      <FilePicker inputRef={picker} showTrigger={false} multiple={false} ariaLabel={t("skybot.import.chooseFile")} accept=".zip,application/zip" disabled={controller.blocked} onFiles={controller.selectFiles} />
      <Button variant="link" size="inline" className="ml-auto" onClick={onGuide}>{t("skybot.import.migrationGuide")}</Button>
    </div>
    {warnings.length > 0 && <DisclosureRoot>
      <DisclosureTrigger asChild><Button variant="link" size="inline">{t("skybot.import.scanWarnings", { count: warnings.length })}</Button></DisclosureTrigger>
      <DisclosureContent className="max-h-24 overflow-auto pt-2"><ul className="list-disc pl-5 text-muted-foreground">{Array.from(grouped, ([warning, count]) => <li key={warning}>{warning}{count > 1 ? ` × ${count}` : ""}</li>)}</ul></DisclosureContent>
    </DisclosureRoot>}
  </div>;
}

function ImportGuide({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useI18n();
  return <Drawer open={open} onOpenChange={onOpenChange}><DrawerContent className="flex flex-col">
    <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border px-5 py-4"><div><DrawerTitle className="text-base font-semibold">{t("skybot.import.migrationGuide")}</DrawerTitle><DrawerDescription className="text-xs text-muted-foreground">{t("skybot.import.migrationDescription")}</DrawerDescription></div><DrawerClose asChild><Button variant="ghost" size="icon" aria-label={t("common.close")}><X className="size-4" /></Button></DrawerClose></header>
    <div className="min-h-0 flex-1 space-y-5 overflow-auto p-5"><SkyBotImportDownload /></div>
  </DrawerContent></Drawer>;
}
