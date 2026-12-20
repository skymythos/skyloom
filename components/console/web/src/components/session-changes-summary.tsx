import { useQueries, useQuery } from "@tanstack/react-query";
import { FileDiff } from "lucide-react";
import { getSessionRepositoryChanges, listSessionRepositories } from "../lib/http-api";
import { adaptivePollInterval } from "../lib/query-feedback";
import type { SessionRepositoryAccess } from "./session-repository-changes";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

export function SessionChangesSummary({ workspaceId, conversationId, access, pollInterval, onOpen }: {
  workspaceId: string;
  conversationId: string;
  access?: SessionRepositoryAccess;
  pollInterval?: number | false;
  onOpen: () => void;
}) {
  const { t } = useI18n();
  const scopePart = access?.cacheScope ? [access.cacheScope] : [];
  const repoPoll = pollInterval === undefined ? 10_000 : pollInterval;
  const changePoll = pollInterval === undefined ? 5_000 : pollInterval;
  const repositories = useQuery({
    queryKey: ["chat-session-git", workspaceId, conversationId, ...scopePart, "repositories"],
    queryFn: () => (access ? access.list(workspaceId, conversationId) : listSessionRepositories(workspaceId, conversationId)),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: typeof repoPoll === "number" ? repoPoll : 10_000, maxMs: 60_000, when: () => repoPoll !== false }),
  });
  const changes = useQueries({ queries: (repositories.data?.repositories ?? []).map((repository) => ({
    queryKey: ["chat-session-git", workspaceId, conversationId, ...scopePart, repository.path, "changes"],
    queryFn: () => (access ? access.changes(workspaceId, conversationId, repository.path) : getSessionRepositoryChanges(workspaceId, conversationId, repository.path)),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: typeof changePoll === "number" ? changePoll : 5_000, maxMs: 30_000, when: () => changePoll !== false }),
  })) });

  let summary: string;
  if (repositories.isError || changes.some((change) => change.isError)) {
    summary = t("chat.threadRuntime.changesUnavailable");
  } else if (repositories.isPending || changes.some((change) => change.isPending)) {
    summary = t("common.loading");
  } else if (!repositories.data.repositories.length && !repositories.data.truncated) {
    summary = t("chat.threadRuntime.noRepository");
  } else {
    const count = changes.reduce((total, change) => total + (change.data?.files.length ?? 0), 0);
    const truncated = repositories.data.truncated || changes.some((change) => change.data?.truncated);
    summary = t(truncated ? "chat.threadRuntime.atLeastChangedFiles" : "chat.threadRuntime.changedFiles", { count });
  }

  return <Button variant="ghost" className="flex w-full min-w-0 justify-start gap-2 text-sm" onClick={onOpen}>
    <FileDiff className="size-4 shrink-0" />
    <span>{t("chat.threadRuntime.changes")}</span>
    <span className="ml-auto truncate text-muted-foreground">{summary}</span>
  </Button>;
}
