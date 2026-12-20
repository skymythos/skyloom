import { LoaderCircle } from "lucide-react";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";

export type ChatHistoryControlsState = {
  hasOlder: boolean; loading: boolean; viewingPast: boolean; hasNewMessages: boolean;
  error?: unknown; eventsIncomplete: boolean; eventsError?: unknown;
  loadOlder: () => void; returnLatest: () => void; retry: () => void; retryEvents: () => void;
};

export function ChatHistoryControls({ state }: { state?: ChatHistoryControlsState }) {
  const { t } = useI18n();
  if (!state || !state.hasOlder && !state.viewingPast && !state.loading && !state.error && !state.eventsIncomplete) return null;
  return <div data-slot="chat-history-controls" className="shrink-0 space-y-1 border-b border-border px-4 py-2 text-xs text-muted-foreground">
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      {state.hasOlder && <Button variant="ghost" size="sm" disabled={state.loading} aria-busy={state.loading || undefined} onClick={state.loadOlder}>{t("chat.history.loadOlder")}</Button>}
      {state.loading && <span role="status" className="inline-flex items-center gap-1.5"><LoaderCircle aria-hidden="true" className="size-3 animate-spin motion-reduce:animate-none" />{t("chat.history.loadingMessages")}</span>}
      {state.viewingPast && <div className="ml-auto flex items-center gap-2">
        {state.hasNewMessages && <span role="status">{t("chat.history.newMessagesAvailable")}</span>}
        <Button variant="outline" size="sm" onClick={state.returnLatest}>{t("chat.history.returnLatest")}</Button>
      </div>}
    </div>
    {Boolean(state.error) && <div role="alert" className="flex items-center gap-2"><span>{t("chat.history.loadFailed")}</span><Button variant="ghost" size="sm" onClick={state.retry}>{t("common.retry")}</Button></div>}
    {state.eventsIncomplete && !state.loading && <div role={state.eventsError ? "alert" : "status"} className="flex items-center gap-2">
      <span>{t(state.eventsError ? "chat.history.eventsSyncFailed" : "chat.history.syncingEvents")}</span>
      {Boolean(state.eventsError) && <Button variant="ghost" size="sm" onClick={state.retryEvents}>{t("common.retry")}</Button>}
    </div>}
  </div>;
}
