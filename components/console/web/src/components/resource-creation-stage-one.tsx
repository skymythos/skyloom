import { useState, type ComponentProps, type ReactNode } from "react";
import { Sparkles } from "lucide-react";
import type { Link } from "react-router-dom";
import type { Translator } from "../lib/i18n";
import type { PlatformResourceKind } from "../lib/platform-resource-draft";
import type { AssistantCreationStageOneConfig } from "../pages/workspace-chat-page";
import { AssistantAvatar } from "./agent-avatar";
import { PageBackLink } from "./product/page";
import {
  useHasResourceCreationStageOneHost,
  useResourceCreationSession,
} from "./resource-creation-session";
import { Button } from "./ui/button";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { Textarea } from "./ui/textarea";
import { useI18n } from "./use-i18n";

export type CreationMode = "assistant" | "form" | "zip";

export function CreationModeCapsule({
  value = "assistant",
  showZip = false,
  onManualCreate,
  onValueChange,
}: {
  value?: CreationMode;
  showZip?: boolean;
  onManualCreate?: () => void;
  onValueChange?: (mode: CreationMode) => void;
}) {
  const { t } = useI18n();
  return (
    <Tabs
      value={value}
      onValueChange={(next) => {
        const mode: CreationMode = next === "form" ? "form" : next === "zip" ? "zip" : "assistant";
        if (onValueChange) {
          onValueChange(mode);
          return;
        }
        if (mode === "form") onManualCreate?.();
      }}
    >
      <TabsList aria-label={t("agents.flows.creationModeSwitcher")} className="h-9 rounded-full border border-border bg-muted p-1">
        <TabsTrigger value="assistant" className="rounded-full px-3.5 text-xs">
          <Sparkles className="size-3.5" aria-hidden="true" />
          {t("agents.flows.creationModeAssistant")}
        </TabsTrigger>
        <TabsTrigger value="form" className="rounded-full px-3.5 text-xs">
          {t("agents.flows.creationModeForm")}
        </TabsTrigger>
        {showZip && (
          <TabsTrigger value="zip" className="rounded-full px-3.5 text-xs">
            {t("skill.lifecycle.importZip")}
          </TabsTrigger>
        )}
      </TabsList>
    </Tabs>
  );
}

/** 未挂载 GlobalAssistant 外壳时的 Stage 1 自包含兜底画布（测试或独立路由复用同一胶囊切换体验）。 */
export function StandaloneCreationStageOne({
  config,
  back,
  placeholder,
}: {
  config: AssistantCreationStageOneConfig;
  back?: { label: ReactNode; to: string; onClick?: ComponentProps<typeof Link>["onClick"] };
  placeholder?: string;
}) {
  const { t } = useI18n();
  const [prompt, setPrompt] = useState("");
  return (
    <div className="flex min-h-96 flex-1 flex-col" data-slot="resource-stage-one-standalone">
      {back && (
        <div className="mb-2">
          <PageBackLink to={back.to} onClick={back.onClick}>{back.label}</PageBackLink>
        </div>
      )}
      <div className="mx-auto my-auto flex w-full max-w-2xl flex-col items-center py-8 text-center">
        <div className="mb-4 size-11">
          <AssistantAvatar size={44} label={t("chat.globalAssistant.assistant")} />
        </div>
        <h2 className="text-2xl font-semibold tracking-tight text-foreground">{config.title}</h2>
        {config.subtitle && <p className="mt-2 text-sm text-muted-foreground">{config.subtitle}</p>}
        <div className="mt-6 flex justify-center" data-slot="creation-composer-header">
          {config.composerHeader}
        </div>
        <div className="mt-3 w-full max-w-xl text-left">
          <Textarea
            aria-label={t("agents.flows.creationModeAssistant")}
            rows={3}
            value={prompt}
            onChange={(event) => setPrompt(event.target.value)}
            placeholder={placeholder ?? t("resourceCreation.standaloneHint")}
          />
        </div>
        <div className="mt-4 flex flex-wrap justify-center gap-2" aria-label={t("chat.workspaceChatPage.quickEntrance")}>
          {config.suggestions.map((label) => (
            <Button
              key={label}
              type="button"
              variant="outline"
              size="sm"
              className="h-auto min-h-8 max-w-full px-3.5 py-1.5 text-left text-xs font-normal whitespace-normal text-muted-foreground"
              onClick={() => setPrompt(label)}
            >
              <Sparkles className="size-3" aria-hidden="true" />
              {label}
            </Button>
          ))}
        </div>
      </div>
    </div>
  );
}

export function resourceCreationStageOneConfig(
  kind: PlatformResourceKind,
  t: Translator,
  onManualCreate: () => void,
): AssistantCreationStageOneConfig {
  const composerHeader = <CreationModeCapsule onManualCreate={onManualCreate} />;
  const shared = {
    composerHeader,
    manualLabel: t("agents.flows.creationModeForm"),
    hideManualFooter: true,
    onManualCreate,
  };
  switch (kind) {
    case "employee":
      return {
        ...shared,
        title: t("resourceCreation.stageOneTitleEmployee"),
        subtitle: t("resourceCreation.stageOneSubtitleEmployee"),
        suggestions: [
          t("resourceCreation.suggestionEmployee1"),
          t("resourceCreation.suggestionEmployee2"),
          t("resourceCreation.suggestionEmployee3"),
        ],
      };
    case "managed_agent":
      return {
        ...shared,
        title: t("resourceCreation.stageOneTitleManagedAgent"),
        subtitle: t("resourceCreation.stageOneSubtitleManagedAgent"),
        suggestions: [
          t("resourceCreation.suggestionManagedAgent1"),
          t("resourceCreation.suggestionManagedAgent2"),
          t("resourceCreation.suggestionManagedAgent3"),
        ],
      };
    case "skill":
      return {
        ...shared,
        title: t("resourceCreation.stageOneTitleSkill"),
        subtitle: t("resourceCreation.stageOneSubtitleSkill"),
        suggestions: [
          t("resourceCreation.suggestionSkill1"),
          t("resourceCreation.suggestionSkill2"),
          t("resourceCreation.suggestionSkill3"),
        ],
      };
    case "flow":
      return {
        ...shared,
        title: t("resourceCreation.stageOneTitleFlow"),
        subtitle: t("resourceCreation.stageOneSubtitleFlow"),
        suggestions: [
          t("resourceCreation.suggestionFlow1"),
          t("resourceCreation.suggestionFlow2"),
          t("resourceCreation.suggestionFlow3"),
        ],
      };
    case "worknode":
      return {
        ...shared,
        title: t("resourceCreation.stageOneTitleWorknode"),
        subtitle: t("resourceCreation.stageOneSubtitleWorknode"),
        suggestions: [
          t("resourceCreation.suggestionWorknode1"),
          t("resourceCreation.suggestionWorknode2"),
          t("resourceCreation.suggestionWorknode3"),
        ],
      };
  }
}

export function ResourceCreationStageOne({
  kind,
  onManualCreate,
  back,
}: {
  kind: PlatformResourceKind;
  onManualCreate: () => void;
  back?: { label: ReactNode; to: string; onClick?: ComponentProps<typeof Link>["onClick"] };
}) {
  const { t } = useI18n();
  const session = useResourceCreationSession();
  const hasHost = useHasResourceCreationStageOneHost();
  if (session && hasHost) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        {back && (
          <div className="mb-2">
            <PageBackLink to={back.to} onClick={back.onClick}>{back.label}</PageBackLink>
          </div>
        )}
        <div
          ref={session.setStageOneElement}
          data-slot="resource-creation-stage-one"
          className="flex min-h-96 min-w-0 flex-1 flex-col"
        />
      </div>
    );
  }
  return (
    <StandaloneCreationStageOne
      config={resourceCreationStageOneConfig(kind, t, onManualCreate)}
      back={back}
    />
  );
}
