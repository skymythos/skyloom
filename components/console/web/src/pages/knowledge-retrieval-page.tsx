import { useCallback, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { BookOpen, ChevronLeft, Plus, Search } from "lucide-react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { AssistantAvatar } from "../components/agent-avatar";
import { KnowledgeDirectSearchPane } from "../components/knowledge-direct-search-pane";
import {
  KnowledgeRetrievalSplitPane,
  type KnowledgeRetrievalSplitSource,
} from "../components/knowledge-retrieval-split-pane";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { getChatConversation, listAccessibleKnowledgeBases, listWorkspaceKnowledgeBases } from "../lib/http-api";
import {
  knowledgeBaseHref,
  knowledgeRetrievalHref,
  parseKnowledgeDocumentHref,
} from "../lib/knowledge-navigation";
import type { ChatConversationDetail, KnowledgeSearchHit, ManagedKnowledgeBase } from "../lib/types";
import { cn } from "../lib/utils";
import { WorkspaceChatPage } from "./workspace-chat-page";

const ALL_SCOPES_VALUE = "__all__";
const persistedDrafts = new Map<string, Record<string, string>>();

function extractCitations(detail: ChatConversationDetail | undefined, workspaceId: string) {
  if (!detail) return [];
  const unique = new Map<string, KnowledgeRetrievalSplitSource>();
  const linkPattern = /\]\(([^)\s]+)\)/g;
  for (const message of detail.messages) {
    if (message.role !== "assistant") continue;
    for (const match of message.text.matchAll(linkPattern)) {
      const parsed = parseKnowledgeDocumentHref(match[1], workspaceId);
      if (!parsed) continue;
      const key = `${parsed.knowledgeBaseId}:${parsed.documentId}:${parsed.revisionId ?? ""}`;
      if (!unique.has(key)) {
        unique.set(key, {
          knowledgeBaseId: parsed.knowledgeBaseId,
          documentId: parsed.documentId,
          revisionId: parsed.revisionId,
        });
      }
    }
  }
  return [...unique.values()];
}

function buildBaseMeta(
  bases: ManagedKnowledgeBase[],
  scopeLabels: Record<ManagedKnowledgeBase["scope"], string>,
) {
  const list: ManagedKnowledgeBase[] = [];
  const meta = new Map<string, { name: string; scopeLabel: string }>();
  for (const base of bases) {
    if (meta.has(base.id)) continue;
    meta.set(base.id, { name: base.name, scopeLabel: scopeLabels[base.scope] });
    list.push(base);
  }
  return { list, meta };
}

export function KnowledgeRetrievalPage() {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const mode = searchParams.get("mode") === "direct" ? "direct" : "chat";
  const knowledgeBaseId = searchParams.get("knowledgeBaseId") ?? "";
  const conversationId = searchParams.get("conversation") ?? "";
  const initialDirectQuery = searchParams.get("q") ?? "";

  const [sessionNonce, setSessionNonce] = useState(0);
  const [splitSource, setSplitSource] = useState<KnowledgeRetrievalSplitSource | null>(null);
  const [directHits, setDirectHits] = useState<KnowledgeSearchHit[]>([]);
  const [draftRequest, setDraftRequest] = useState<{ id: string; text: string } | undefined>();
  const [drafts, setDraftsState] = useState<Record<string, string>>(
    () => persistedDrafts.get(workspaceId) ?? {},
  );

  const setDrafts = useCallback(
    (updater: Record<string, string> | ((current: Record<string, string>) => Record<string, string>)) => {
      setDraftsState((current) => {
        const next = typeof updater === "function" ? updater(current) : updater;
        persistedDrafts.set(workspaceId, next);
        return next;
      });
    },
    [workspaceId],
  );

  const ownedQuery = useQuery({
    queryKey: ["knowledge-bases", "workspace", workspaceId],
    queryFn: () => listWorkspaceKnowledgeBases(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const accessibleQuery = useQuery({
    queryKey: ["knowledge-bases", "accessible", workspaceId],
    queryFn: () => listAccessibleKnowledgeBases(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const conversationQuery = useQuery<ChatConversationDetail>({
    queryKey: ["chat", workspaceId, conversationId],
    queryFn: () => getChatConversation(workspaceId, conversationId, { kind: "cloud" }),
    enabled: false,
  });

  const { list: scopeBases, meta: baseMetaMap } = useMemo(
    () =>
      buildBaseMeta([...(ownedQuery.data ?? []), ...(accessibleQuery.data ?? [])], {
        self: t("knowledge.scopeLabelSelf"),
        workspace: t("knowledge.scopeLabelWorkspace"),
        public: t("knowledge.scopeLabelPublic"),
      }),
    [accessibleQuery.data, ownedQuery.data, t],
  );

  const scopeOptions = useMemo(
    () => [
      { value: ALL_SCOPES_VALUE, label: t("knowledge.retrieval.scopeAll", { count: scopeBases.length }) },
      ...scopeBases.map((base) => ({
        value: base.id,
        label: t("knowledge.retrieval.scopeSingle", { name: base.name }),
      })),
    ],
    [scopeBases, t],
  );

  const scopeDisplayLabel = knowledgeBaseId
    ? t("knowledge.retrieval.scopeSingle", {
        name: baseMetaMap.get(knowledgeBaseId)?.name ?? knowledgeBaseId,
      })
    : t("knowledge.retrieval.scopeAll", { count: scopeBases.length });

  const chatCitations = useMemo(
    () => extractCitations(conversationQuery.data, workspaceId),
    [conversationQuery.data, workspaceId],
  );
  const activeCount = mode === "direct" ? directHits.length : chatCitations.length;

  const assistantParams = useMemo(() => {
    const next = new URLSearchParams({ mode: "assistant" });
    if (conversationId) next.set("conversation", conversationId);
    else next.set("new", searchParams.get("new") ?? "1");
    return next;
  }, [conversationId, searchParams]);

  const handleAssistantParamsChange = useCallback(
    (next: URLSearchParams) => {
      const nextConv = next.get("conversation") ?? "";
      setSearchParams(
        (current) => {
          const updated = new URLSearchParams(current);
          if (nextConv) {
            updated.set("conversation", nextConv);
            updated.delete("new");
          } else {
            updated.delete("conversation");
          }
          return updated;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const assistantContext = useMemo(
    () => ({
      title: t("knowledge.retrieval.pageTitle"),
      feature: "knowledge" as const,
      page: {
        pageId: "knowledge.search",
        title: t("knowledge.retrieval.pageTitle"),
        feature: "knowledge" as const,
        description: t("knowledge.retrieval.pageDescription"),
        suggestions: [
          t("knowledge.retrieval.suggestSandbox"),
          t("knowledge.retrieval.suggestAuthz"),
          t("knowledge.retrieval.suggestPublish"),
        ],
        help: scopeBases.slice(0, 20).map((base) => `${base.name} (id: ${base.id})`),
        resources: knowledgeBaseId ? [{ kind: "knowledge_base" as const, id: knowledgeBaseId }] : [],
        view: {
          operation: "retrieval_test",
          ...(conversationId ? { conversation: conversationId } : {}),
        },
        links: [
          {
            label: t("knowledge.retrieval.backCatalog"),
            path: `/w/${encodeURIComponent(workspaceId)}/knowledge`,
          },
        ],
      },
    }),
    [conversationId, knowledgeBaseId, scopeBases, t, workspaceId],
  );

  const handleScopeChange = (value: string) => {
    const nextKb = value === ALL_SCOPES_VALUE ? "" : value;
    setSplitSource(null);
    setSearchParams(
      (current) => {
        const updated = new URLSearchParams(current);
        if (nextKb) updated.set("knowledgeBaseId", nextKb);
        else updated.delete("knowledgeBaseId");
        return updated;
      },
      { replace: true },
    );
  };

  const handleModeChange = (nextMode: string) => {
    if (nextMode !== "chat" && nextMode !== "direct") return;
    setSplitSource(null);
    navigate(
      knowledgeRetrievalHref(workspaceId, {
        mode: nextMode,
        knowledgeBaseId: knowledgeBaseId || undefined,
        conversation: nextMode === "chat" ? conversationId || undefined : undefined,
      }),
      { replace: true },
    );
  };

  const handleNewChat = () => {
    setSplitSource(null);
    setSessionNonce((n) => n + 1);
    navigate(
      knowledgeRetrievalHref(workspaceId, {
        mode: "chat",
        knowledgeBaseId: knowledgeBaseId || undefined,
        new: true,
      }),
    );
  };

  const handleToggleSplitPane = () => {
    if (splitSource) {
      setSplitSource(null);
      return;
    }
    if (mode === "direct" && directHits[0]) {
      setSplitSource({
        knowledgeBaseId: directHits[0].knowledgeBaseId,
        documentId: directHits[0].documentId,
        revisionId: directHits[0].documentRevisionId || undefined,
        chunkId: directHits[0].chunkId,
      });
      return;
    }
    if (chatCitations[0]) setSplitSource(chatCitations[0]);
  };

  const handleInternalLinkClick = useCallback(
    (href: string) => {
      const parsed = parseKnowledgeDocumentHref(href, workspaceId);
      if (!parsed) return false;
      setSplitSource({
        knowledgeBaseId: parsed.knowledgeBaseId,
        documentId: parsed.documentId,
        revisionId: parsed.revisionId,
      });
      return true;
    },
    [workspaceId],
  );

  const composerHeader = (
    <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone="muted" className="gap-1.5">
          <BookOpen className="size-3.5 text-info" aria-hidden="true" />
          <span>{t("knowledge.retrieval.scopeBadge", { scope: scopeDisplayLabel })}</span>
        </Badge>
        <span>{t("knowledge.retrieval.readyOnlyHint")}</span>
      </div>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        className="gap-1 text-muted-foreground hover:text-foreground"
        onClick={() => handleModeChange("direct")}
      >
        <Search className="size-3.5" aria-hidden="true" />
        <span>{t("knowledge.retrieval.switchToDirect")}</span>
      </Button>
    </div>
  );

  const backHref = knowledgeBaseId
    ? knowledgeBaseHref(workspaceId, knowledgeBaseId)
    : `/w/${encodeURIComponent(workspaceId)}/knowledge`;
  const backLabel = knowledgeBaseId
    ? t("knowledge.retrieval.backBase")
    : t("knowledge.retrieval.backCatalog");

  return (
    <section
      aria-label={t("knowledge.retrieval.pageTitle")}
      data-slot="knowledge-retrieval-workbench"
      className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background"
    >
      <header className="flex min-h-12 shrink-0 flex-wrap items-center justify-between gap-x-3 gap-y-2 border-b border-border px-4 py-1.5">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2.5">
          <Button asChild variant="ghost" size="xs" className="shrink-0 gap-1 text-muted-foreground">
            <Link to={backHref}>
              <ChevronLeft className="size-3.5" aria-hidden="true" />
              <span>{backLabel}</span>
            </Link>
          </Button>
          <span className="h-4 w-px shrink-0 bg-border" aria-hidden="true" />
          <SelectControl
            ariaLabel={t("knowledge.retrieval.scopeAria")}
            width="auto"
            allowTruncate
            triggerClassName="max-w-72"
            value={knowledgeBaseId || ALL_SCOPES_VALUE}
            placeholder={scopeDisplayLabel}
            options={scopeOptions}
            onChange={handleScopeChange}
          />
        </div>

        <Tabs value={mode} onValueChange={handleModeChange}>
          <TabsList
            aria-label={t("knowledge.retrieval.modeSwitcher")}
            className="h-9 rounded-full border border-border bg-muted p-1"
          >
            <TabsTrigger value="chat" className="gap-1.5 rounded-full px-3.5 text-xs">
              <AssistantAvatar size={14} animated={false} />
              <span>{t("knowledge.retrieval.modeChat")}</span>
            </TabsTrigger>
            <TabsTrigger value="direct" className="gap-1.5 rounded-full px-3.5 text-xs">
              <Search className="size-3.5" aria-hidden="true" />
              <span>{t("knowledge.retrieval.modeDirect")}</span>
            </TabsTrigger>
          </TabsList>
        </Tabs>

        <div className="flex shrink-0 items-center gap-1.5">
          {activeCount > 0 && (
            <Button
              type="button"
              variant={splitSource ? "secondary" : "outline"}
              size="xs"
              className="gap-1.5 rounded-full"
              aria-pressed={Boolean(splitSource)}
              aria-label={t("knowledge.retrieval.toggleSourcesPane")}
              onClick={handleToggleSplitPane}
            >
              <span className="size-1.5 rounded-full bg-success" aria-hidden="true" />
              <span>
                {mode === "direct"
                  ? t("knowledge.retrieval.hitsPill")
                  : t("knowledge.retrieval.sourcesPill")}
              </span>
              <span className="tabular-nums text-muted-foreground">{activeCount}</span>
            </Button>
          )}
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="size-8 min-h-8"
            aria-label={t("knowledge.retrieval.newChat")}
            title={t("knowledge.retrieval.newChat")}
            onClick={handleNewChat}
          >
            <Plus className="size-4" aria-hidden="true" />
          </Button>
        </div>
      </header>

      <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden">
        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
          {mode === "direct" ? (
            <KnowledgeDirectSearchPane
              workspaceId={workspaceId}
              knowledgeBaseId={knowledgeBaseId}
              initialQuery={initialDirectQuery}
              baseMetaMap={baseMetaMap}
              selectedSource={splitSource}
              onSelectHit={setSplitSource}
              onBroadenScope={() => handleScopeChange(ALL_SCOPES_VALUE)}
              onHitsChange={setDirectHits}
              onAskAssistant={(query) => {
                if (query) setDraftRequest({ id: `direct:${Date.now()}`, text: query });
                handleModeChange("chat");
              }}
            />
          ) : (
            <WorkspaceChatPage
              key={`${workspaceId}:${knowledgeBaseId || ALL_SCOPES_VALUE}:${sessionNonce}`}
              assistant={{
                workspaceId,
                params: assistantParams,
                onParamsChange: handleAssistantParamsChange,
                context: assistantContext,
                draftStore: { drafts, setDrafts },
                draftScope: `knowledge-retrieval:${knowledgeBaseId || ALL_SCOPES_VALUE}`,
                draftRequest,
                onDraftRequestConsumed: (id) =>
                  setDraftRequest((current) => (current?.id === id ? undefined : current)),
                surface: "page",
                emptyTitle: t("knowledge.retrieval.emptyTitle"),
                emptyDescription: t("knowledge.retrieval.emptySubtitle"),
                composerHeader,
                onInternalLinkClick: handleInternalLinkClick,
              }}
            />
          )}
        </div>

        {splitSource && (
          <KnowledgeRetrievalSplitPane
            workspaceId={workspaceId}
            source={splitSource}
            baseName={baseMetaMap.get(splitSource.knowledgeBaseId)?.name}
            scopeLabel={baseMetaMap.get(splitSource.knowledgeBaseId)?.scopeLabel}
            className="w-96 shrink-0 xl:w-112"
            onClose={() => setSplitSource(null)}
          />
        )}
      </div>
    </section>
  );
}
