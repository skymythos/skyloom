import { lazy, Suspense, useRef } from "react";
import { Button } from "./ui/button";
import { Drawer, DrawerClose, DrawerContent, DrawerDescription, DrawerTitle } from "./ui/drawer";
import { useI18n } from "./use-i18n";
import { developmentEnvironmentTerminalURL } from "../lib/http-api";
import type { DevelopmentEnvironment } from "../lib/types";

const SandboxTerminal = lazy(() => import("./sandbox-terminal").then(module => ({ default: module.SandboxTerminal })));

const terminalConfig = {
  claude: { titleKey: "connectors.skybot.claudeCode", helpKey: "connectors.skybot.claudeNativeHelp", segment: "claude-code" },
  codex: { titleKey: "connectors.skybot.codex", helpKey: "connectors.skybot.codexNativeHelp", segment: "codex" },
  qwen: { titleKey: "connectors.skybot.qwenCodeCli", helpKey: "connectors.skybot.qwenNativeHelp", segment: "qwen-code" },
  agy: { titleKey: "connectors.skybot.agyCli", helpKey: "connectors.skybot.agyNativeHelp", segment: "agy" },
} as const;

export function NativeTerminalDrawer({ provider, workspaceId, ownerId, environment, ready, onClose }: { provider: "claude" | "codex" | "qwen" | "agy"; workspaceId: string; ownerId: string; environment?: DevelopmentEnvironment; ready: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const config = terminalConfig[provider];
  const title = t(config.titleKey);
  const terminalArea = useRef<HTMLDivElement>(null);
  const available = Boolean(ready && ownerId && environment?.ownerId === ownerId && environment.ready && environment.managedServices?.find(service => service.id === "terminal")?.health?.state === "healthy");
  return <Drawer open onOpenChange={open => { if (!open) onClose(); }}><DrawerContent aria-label={title} forwardEscapeTo={available ? terminalArea : undefined} className="flex flex-col w-[min(80vw,calc(100vw-3rem))]">
    <header className="flex items-center justify-between border-b border-border px-4 py-3"><DrawerTitle>{title}</DrawerTitle><DrawerClose asChild><Button variant="outline" size="sm">{t("common.close")}</Button></DrawerClose></header>
    <DrawerDescription className="px-4 py-3 text-xs text-muted-foreground">{t(config.helpKey)}</DrawerDescription>
    <div ref={terminalArea} className="min-h-0 flex-1 overflow-auto p-3">{available && environment
      ? <Suspense fallback={<p role="status">{t("common.loading")}</p>}><SandboxTerminal key={`${workspaceId}/${ownerId}/${environment.id}/${environment.generation}`} ariaLabel={title} directWebSocketURL={`${developmentEnvironmentTerminalURL(workspaceId, environment.id)}${config.segment}/ws`} reconnect={false} /></Suspense>
      : <p role="status">{t("connectors.skybot.claudeSandboxUnavailable")}</p>}</div>
  </DrawerContent></Drawer>;
}
