import type { ReactNode } from "react";
import { Box, Clock, MessageSquare, Monitor, Plug, Terminal, Zap } from "lucide-react";
import { ConnectorBrandIcon } from "../../assets/connectors";
import type { MessageKey, Translator } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { ModelIcon } from "../model-icon";
import { useI18n } from "../use-i18n";

const IM_PROVIDER_KEYS = {
  feishu: "autopilot.im.provider.feishu",
  lark: "autopilot.im.provider.lark",
  slack: "autopilot.im.provider.slack",
  wecom: "autopilot.im.provider.wecom",
  dingtalk: "autopilot.im.provider.dingtalk",
} as const satisfies Record<string, MessageKey>;

type ImProviderId = keyof typeof IM_PROVIDER_KEYS;

function isImProvider(id: string): id is ImProviderId {
  return Object.hasOwn(IM_PROVIDER_KEYS, id);
}

type ResolvedChannel = {
  label: string;
  icon: ReactNode;
  dataChannel?: string;
};

function resolveChannelDisplay(channel: string, t: Translator): ResolvedChannel {
  const raw = (channel ?? "").trim();
  const lower = raw.toLowerCase();

  const imFallback = <MessageSquare className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />;

  if (isImProvider(lower)) {
    return {
      label: t(IM_PROVIDER_KEYS[lower]),
      icon: <ConnectorBrandIcon provider={lower} className="size-4 shrink-0" fallback={imFallback} />,
      dataChannel: lower,
    };
  }

  if (lower === "im" || lower.startsWith("im:")) {
    const subRaw = lower.startsWith("im:") ? raw.slice(3).trim() : "";
    const subLower = subRaw.toLowerCase();
    if (subLower && isImProvider(subLower)) {
      return {
        label: t(IM_PROVIDER_KEYS[subLower]),
        icon: <ConnectorBrandIcon provider={subLower} className="size-4 shrink-0" fallback={imFallback} />,
        dataChannel: lower,
      };
    }
    if (subRaw) {
      return {
        label: `${t("autopilot.sessions.channelIm")} (${subRaw})`,
        icon: <ConnectorBrandIcon provider={subLower} className="size-4 shrink-0" fallback={imFallback} />,
        dataChannel: lower,
      };
    }
    return {
      label: t("autopilot.sessions.channelIm"),
      icon: imFallback,
      dataChannel: lower,
    };
  }

  if (lower === "openai_agents") {
    return {
      label: t("autopilot.sessions.channelOpenaiAgents"),
      icon: <ModelIcon iconBrand="openai" className="size-3.5 shrink-0 text-foreground" />,
      dataChannel: lower,
    };
  }

  if (lower === "claude_managed") {
    return {
      label: t("autopilot.sessions.channelClaudeManaged"),
      icon: <ModelIcon iconBrand="claude" className="size-3.5 shrink-0 text-foreground" />,
      dataChannel: lower,
    };
  }

  if (lower === "schedule" || lower === "cron" || lower.startsWith("schedule:")) {
    const subRaw = lower.startsWith("schedule:") ? raw.slice(9).trim() : "";
    return {
      label: subRaw ? `${t("autopilot.sessions.channelSchedule")} · ${subRaw}` : t("autopilot.sessions.channelSchedule"),
      icon: <Clock className="size-3.5 shrink-0 text-info" aria-hidden="true" />,
      dataChannel: "schedule",
    };
  }

  if (lower === "webhook" || lower === "event" || lower.startsWith("event:")) {
    const subRaw = lower.startsWith("event:") ? raw.slice(6).trim() : "";
    return {
      label: subRaw ? `${t("autopilot.sessions.channelEvent")} · ${subRaw}` : t("autopilot.sessions.channelEvent"),
      icon: <Zap className="size-3.5 shrink-0 text-warning" aria-hidden="true" />,
      dataChannel: "event",
    };
  }

  if (lower === "openapi" || lower === "api") {
    return {
      label: t("autopilot.sessions.channelOpenapi"),
      icon: <Terminal className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />,
      dataChannel: lower,
    };
  }

  if (lower === "console") {
    return {
      label: t("autopilot.sessions.channelConsole"),
      icon: <Monitor className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />,
      dataChannel: lower,
    };
  }

  if (lower === "sandbox") {
    return {
      label: t("autopilot.sessions.channelSandbox"),
      icon: <Box className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />,
      dataChannel: lower,
    };
  }

  return {
    label: raw || "—",
    icon: (
      <ConnectorBrandIcon
        provider={lower || undefined}
        className="size-4 shrink-0"
        fallback={<Plug className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />}
      />
    ),
    dataChannel: lower || undefined,
  };
}

/** 渲染带通道品牌 Logo 或语义图标的会话接入通道标签。 */
export function SessionChannelLabel({ channel, className }: { channel: string; className?: string }) {
  const { t } = useI18n();
  const { label, icon, dataChannel } = resolveChannelDisplay(channel, t);
  return (
    <span className={cn("inline-flex items-center gap-1.5 whitespace-nowrap", className)} data-channel={dataChannel}>
      <span className="inline-flex size-4 shrink-0 items-center justify-center" aria-hidden="true">
        {icon}
      </span>
      <span>{label}</span>
    </span>
  );
}
