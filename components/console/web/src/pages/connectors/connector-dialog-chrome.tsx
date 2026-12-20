import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Check, Copy } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { copyTextOrThrow } from "../../lib/clipboard";
import type { AuthIdentity } from "../../lib/types";
import { cn } from "../../lib/utils";
import type { ConnectorStatus } from "../connector-types";

export type ConnectorBadgeTone = "success" | "warning" | "muted" | "info";

export function connectorStatusBadgeTone(status: ConnectorStatus): ConnectorBadgeTone {
  if (status === "connected" || status === "ready" || status === "runtime") return "success";
  if (status === "reauthorize") return "warning";
  return "muted";
}

export function ConnectorStatusBadge({ tone, label }: { tone: ConnectorBadgeTone; label: ReactNode }) {
  return (
    <Badge tone={tone} className="gap-1.5 font-medium">
      <span className="size-1.5 shrink-0 rounded-full bg-current" aria-hidden="true" />
      {label}
    </Badge>
  );
}

export function ConnectorCategoryBadge({ children }: { children: ReactNode }) {
  return <Badge tone="default" className="font-medium">{children}</Badge>;
}

export function ConnectorMetaCard({ title, children }: { title?: ReactNode; children: ReactNode }) {
  return (
    <section data-slot="connector-meta-card" className="rounded-xl border border-border-card bg-surface-subtle p-4">
      {title && <h3 className="mb-3 text-xs font-semibold text-foreground">{title}</h3>}
      <dl className="m-0 grid grid-cols-2 gap-x-6 gap-y-3.5">{children}</dl>
    </section>
  );
}

export function ConnectorMetaItem({
  label,
  children,
  span = 1,
  mono = false,
  copyValue,
  copyLabel,
}: {
  label: ReactNode;
  children: ReactNode;
  span?: 1 | 2;
  mono?: boolean;
  copyValue?: string;
  copyLabel?: string;
}) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<number | undefined>(undefined);
  useEffect(() => () => {
    if (timerRef.current !== undefined) window.clearTimeout(timerRef.current);
  }, []);

  const handleCopy = () => {
    if (!copyValue) return;
    void copyTextOrThrow(copyValue).then(() => {
      setCopied(true);
      if (timerRef.current !== undefined) window.clearTimeout(timerRef.current);
      timerRef.current = window.setTimeout(() => setCopied(false), 1600);
    }).catch(() => undefined);
  };

  return (
    <div className={cn("min-w-0 space-y-1", span === 2 && "col-span-2")}>
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="m-0 flex min-w-0 flex-wrap items-center gap-1.5 text-xs font-medium text-foreground">
        <span className={cn("min-w-0 break-all", mono && "font-mono font-normal text-muted-foreground")}>{children}</span>
        {copyValue && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            aria-label={copied ? t("connectors.skybot.copied") : t("connectors.personal.copyValue", { label: copyLabel ?? "" })}
            onClick={handleCopy}
          >
            {copied ? <Check className="size-3.5 text-success" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
          </Button>
        )}
      </dd>
    </div>
  );
}

export function ConnectorIdentityValue({ userId, identity }: { userId: string; identity?: AuthIdentity }) {
  const queryClient = useQueryClient();
  const resolved = identity ?? queryClient.getQueryData<AuthIdentity>(["auth", "me"]);
  const displayName = resolved?.displayName?.trim();
  if (!displayName) return <span className="break-all font-mono font-normal text-muted-foreground">{userId}</span>;
  return (
    <span className="break-words">
      {displayName}
      {resolved?.email && <span className="font-normal text-muted-foreground"> · {resolved.email}</span>}
    </span>
  );
}

export function ConnectorWarningBanner({ children }: { children: ReactNode }) {
  return (
    <div role="status" className="flex items-start gap-2.5 rounded-xl border border-warning/40 bg-warning-soft px-3.5 py-2.5 text-xs leading-5 text-foreground">
      <AlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
      <span className="min-w-0">{children}</span>
    </div>
  );
}

export function ConnectorInfoCard({ title, items }: { title?: ReactNode; items: Array<{ label?: ReactNode; text: ReactNode }> }) {
  return (
    <div className="space-y-2 rounded-xl border border-border-card px-4 py-3 text-xs leading-5 text-muted-foreground">
      {title && <div className="font-semibold text-foreground">{title}</div>}
      <ul className="m-0 list-none space-y-1.5 p-0">
        {items.map((item, index) => (
          <li key={index} className="flex items-start gap-2">
            <span className="mt-2 size-1 shrink-0 rounded-full bg-muted-foreground" aria-hidden="true" />
            <span className="min-w-0">
              {item.label && <strong className="font-medium text-foreground">{item.label}: </strong>}
              {item.text}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
