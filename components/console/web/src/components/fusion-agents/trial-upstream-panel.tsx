import { useState } from "react";
import { Pencil, Play, RotateCcw } from "lucide-react";
import { useI18n } from "../use-i18n";
import { Alert, AlertAction, AlertTitle } from "../ui/alert";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Textarea } from "../ui/textarea";
import type { ResolvedUpstreamItem, ResolvedUpstreamState } from "./trial-workbench-state";

interface Props {
  targetStepId: string;
  upstreamState: ResolvedUpstreamState;
  disabled: boolean;
  onRunWithUpstream: () => void;
  onFillSampleMock: (upstreamId: string) => void;
  onSetMock: (upstreamId: string, value: string) => void;
  onClearMock: (upstreamId: string) => void;
}

const BADGE_TONE: Record<ResolvedUpstreamItem["kind"], "info" | "success" | "warning"> = {
  missing: "info",
  fresh: "success",
  stale: "warning",
  mock: "warning",
};

/** 多 Agent 单步调试上游 Pin / Mock 四态区（未试运行 / 已冻结 / 已过期 / 自定义 Mock）。 */
export function TrialUpstreamPanel({
  targetStepId,
  upstreamState,
  disabled,
  onRunWithUpstream,
  onFillSampleMock,
  onSetMock,
  onClearMock,
}: Props) {
  const { t } = useI18n();
  const [editingId, setEditingId] = useState<string | null>(null);

  if (upstreamState.status === "root" || !upstreamState.items.length) return null;

  return (
    <div className="grid gap-2 border-b border-border bg-surface px-3.5 py-2.5" data-slot="trial-upstream-panel">
      {upstreamState.items.map((item) => {
        const up = item.upstreamStep;
        const isEditing = editingId === `${targetStepId}:${up.id}`;
        const badgeText =
          item.kind === "missing"
            ? t("automation.trial.upstreamMissingBadge")
            : item.kind === "fresh"
              ? t("automation.trial.upstreamFreshBadge", { name: up.name })
              : item.kind === "stale"
                ? t("automation.trial.upstreamStaleBadge")
                : t("automation.trial.upstreamMockBadge");

        return (
          <div key={up.id} className="overflow-hidden rounded-xl border border-border bg-surface-raised">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-3 py-2">
              <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                <span className="truncate text-xs font-semibold text-foreground">
                  {t("automation.trial.upstreamLabel", { name: up.name })}
                </span>
                <Badge tone={BADGE_TONE[item.kind]}>{badgeText}</Badge>
              </div>
              {item.kind !== "missing" && (
                <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                  {item.kind === "mock" && (
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      disabled={disabled}
                      onClick={() => {
                        setEditingId(null);
                        onClearMock(up.id);
                      }}
                    >
                      <RotateCcw className="size-3" aria-hidden="true" />
                      {t("automation.trial.restoreUpstream")}
                    </Button>
                  )}
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    disabled={disabled}
                    onClick={() => setEditingId(isEditing ? null : `${targetStepId}:${up.id}`)}
                  >
                    <Pencil className="size-3" aria-hidden="true" />
                    {t(isEditing ? "automation.trial.doneMock" : "automation.trial.editMock")}
                  </Button>
                </div>
              )}
            </div>

            {item.kind === "missing" && (
              <div className="grid gap-2 px-3 py-2.5">
                <p className="text-xs text-muted-foreground">
                  {t("automation.trial.upstreamMissingHint", { name: up.name })}
                </p>
                <div className="flex flex-wrap items-center gap-2">
                  <Button type="button" size="xs" disabled={disabled} onClick={onRunWithUpstream}>
                    <Play className="size-3" aria-hidden="true" />
                    {t("automation.trial.runWithUpstream")}
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    disabled={disabled}
                    onClick={() => {
                      onFillSampleMock(up.id);
                      setEditingId(`${targetStepId}:${up.id}`);
                    }}
                  >
                    <Pencil className="size-3" aria-hidden="true" />
                    {t("automation.trial.fillSampleMock")}
                  </Button>
                </div>
              </div>
            )}

            {item.kind === "stale" && (
              <Alert variant="warning" className="rounded-none border-x-0 border-t-0 py-2">
                <AlertTitle className="text-xs font-normal text-warning">
                  {t("automation.trial.upstreamStaleHint", { name: up.name })}
                </AlertTitle>
                <AlertAction>
                  <Button type="button" variant="outline" size="xs" disabled={disabled} onClick={onRunWithUpstream}>
                    <RotateCcw className="size-3" aria-hidden="true" />
                    {t("automation.trial.refreshUpstream")}
                  </Button>
                </AlertAction>
              </Alert>
            )}

            {item.kind !== "missing" && (
              <div className="grid gap-1.5 px-3 py-2">
                {isEditing ? (
                  <Textarea
                    rows={4}
                    aria-label={t("automation.trial.mockEditorLabel", { name: up.name })}
                    className="font-mono text-xs"
                    disabled={disabled}
                    value={item.text}
                    onChange={(event) => onSetMock(up.id, event.target.value)}
                  />
                ) : (
                  <pre className="max-h-24 overflow-auto font-mono text-xs whitespace-pre-wrap text-muted-foreground">
                    {item.text}
                  </pre>
                )}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
