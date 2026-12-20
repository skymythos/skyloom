import { useI18n } from "./use-i18n";
import type { AgentRuntimeDescriptor } from "../lib/types";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";
import { ComboboxControl, type ComboboxControlOption } from "./ui/combobox";
import { ChatRuntimeIcon } from "./chat-model-picker";

const runtimeNames: Record<string, string> = { pi: "Pi", codex: "Codex", claude: "Claude" };

export function AgentRuntimeSelect({ runtimes, runtimeId, frozen = false, loading = false, failed = false, disabled, onChange, onRetry, automaticLabel, variant = "default", ariaLabel }: {
  runtimes?: Array<Pick<AgentRuntimeDescriptor, "runtimeId" | "displayName">>;
  runtimeId?: string;
  frozen?: boolean;
  loading?: boolean;
  failed?: boolean;
  disabled?: boolean;
  onChange: (runtimeId: string) => void;
  onRetry?: () => void;
  automaticLabel?: string;
  variant?: "default" | "compact";
  ariaLabel?: string;
}) {
  const { t } = useI18n();
  const options = runtimes ?? [];
  const selected = options.find((runtime) => runtime.runtimeId === runtimeId);
  if (failed) return <Button type="button" variant={variant === "compact" ? "ghost" : "outline"} size="sm" onClick={onRetry}>{t("chat.chatModelPicker.unableToLoadRuntimesRetry")}</Button>;
  if (frozen) return <span className={cn("max-w-24 shrink-0 truncate px-1 text-2xs text-muted-foreground @md/composer:max-w-32", variant === "compact" && "inline-flex items-center gap-1.5")} aria-label={t("chat.chatModelPicker.runtimeFrozen")} title={t("chat.chatModelPicker.theRuntimeCannotChangeAfterSessionCreation")}>{variant === "compact" && <ChatRuntimeIcon runtimeId={runtimeId} />}<span className="truncate">{runtimeNames[runtimeId ?? ""] ?? selected?.displayName ?? runtimeId ?? t("chat.chatModelPicker.sessionRuntime")}</span></span>;
  const choices: ComboboxControlOption[] = [...(automaticLabel ? [{ value: "", label: automaticLabel }] : []), ...options.map(runtime => ({ value: runtime.runtimeId, label: runtimeNames[runtime.runtimeId] ?? runtime.displayName, icon: variant === "compact" ? <ChatRuntimeIcon runtimeId={runtime.runtimeId} /> : undefined }))];
  if (runtimeId && !selected) choices.push({ value: runtimeId, label: t("chat.roleAgentRuntimeSelect.notAvailable", { value1: runtimeId }), disabled: true });
  return <div className={cn("min-w-0", variant === "compact" && "max-w-40")}>
    <ComboboxControl
      ariaLabel={ariaLabel ?? t("chat.chatModelPicker.selectAgentRuntime")}
      variant={variant === "compact" ? "ghost" : "default"}
      triggerClassName={variant === "compact" ? "h-8 min-h-8 min-w-0 gap-1 px-1.5 text-xs" : undefined}
      side={variant === "compact" ? "top" : "bottom"}
      value={runtimeId ?? ""}
      options={choices}
      placeholder={loading ? t("chat.chatModelPicker.loadingRuntimes") : t("chat.chatModelPicker.selectRuntime")}
      searchPlaceholder={t("chat.chatModelPicker.searchRuntime")}
      emptyText={t("chat.chatModelPicker.noRuntimeAvailable")}
      disabled={disabled || loading}
      onChange={onChange}
    />
  </div>;
}
