import { useI18n } from "./use-i18n";
import type { ReactNode } from "react";
import { Brain, LoaderCircle } from "lucide-react";
import { Disclosure } from "./ui/disclosure";

export function AgentReasoning({ children, meta, title, running = false }: { children: ReactNode; meta?: ReactNode; title?: string; running?: boolean }) {
  const { t } = useI18n();
  return <div className="min-w-0" data-slot="agent-reasoning" data-running={running ? "true" : undefined}>
    <Disclosure
      title={title ?? t("chat.agentReasoning.reasoning")}
      meta={meta}
      icon={running ? <LoaderCircle className="size-4 text-muted-foreground motion-safe:animate-spin" aria-hidden="true" /> : <Brain className="size-4 text-muted-foreground" aria-hidden="true" />}
      className="border-0 bg-transparent [&_[data-slot=disclosure-content]]:border-0 [&_[data-slot=disclosure-content]]:pl-4"
    >
      <div className="min-w-0 border-l-2 border-border pl-4 text-sm text-muted-foreground">{children}</div>
    </Disclosure>
  </div>;
}
