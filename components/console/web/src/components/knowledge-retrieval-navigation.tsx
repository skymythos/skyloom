import { MessageSquare, Plus, Search } from "lucide-react";
import { Link } from "react-router-dom";
import { listChatConversations } from "../lib/http-api";
import { knowledgeRetrievalHref } from "../lib/knowledge-navigation";
import { preloadRoute } from "../lib/route-loading";
import { useConsoleStateQuery as useQuery } from "./console-state-provider";
import { Button } from "./ui/button";
import { sidebarItemVariants, sidebarSectionLabelClassName } from "./ui/sidebar-item";
import { useI18n } from "./use-i18n";

export function KnowledgeRetrievalNavigation({
  workspaceId,
  pathname,
  search,
}: {
  workspaceId: string;
  pathname: string;
  search: string;
}) {
  const { t } = useI18n();
  const isSearchRoute = pathname.includes("/knowledge/search");
  const query = new URLSearchParams(search);
  const currentMode = query.get("mode") === "direct" ? "direct" : "chat";
  const currentConversationId = query.get("conversation") ?? "";
  const conversations = useQuery({
    queryKey: ["chat-conversations", workspaceId, "assistant_chat"],
    queryFn: () => listChatConversations(workspaceId, "assistant_chat"),
    enabled: Boolean(workspaceId),
    retry: false,
    staleTime: 30_000,
  });

  const recentChats = (conversations.data ?? [])
    .filter(
      (item) =>
        item.type === "assistant_chat" && item.assistantFeatures?.includes("knowledge"),
    )
    .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt))
    .slice(0, 8);

  const newChatTo = knowledgeRetrievalHref(workspaceId, { new: true });
  const directTo = knowledgeRetrievalHref(workspaceId, { mode: "direct" });

  return (
    <div className="mb-4 grid gap-4 border-b border-border pb-4" data-slot="knowledge-retrieval-navigation">
      <Button asChild variant="outline" className="w-full justify-start gap-2 font-normal">
        <Link
          to={newChatTo}
          onMouseEnter={() => preloadRoute(newChatTo)}
          onFocus={() => preloadRoute(newChatTo)}
        >
          <Plus className="size-4 shrink-0" aria-hidden="true" />
          <span>{t("knowledge.retrieval.newChat")}</span>
        </Link>
      </Button>

      <section>
        <h2 className={sidebarSectionLabelClassName}>{t("knowledge.retrieval.methods")}</h2>
        <div className="grid gap-1">
          <Link
            to={directTo}
            className={sidebarItemVariants()}
            aria-current={isSearchRoute && currentMode === "direct" ? "page" : undefined}
            onMouseEnter={() => preloadRoute(directTo)}
            onFocus={() => preloadRoute(directTo)}
          >
            <Search aria-hidden="true" />
            <span className="min-w-0 flex-1 truncate">{t("knowledge.retrieval.modeDirect")}</span>
          </Link>
        </div>
      </section>

      <section>
        <h2 className={sidebarSectionLabelClassName}>{t("knowledge.retrieval.recent")}</h2>
        {conversations.isPending ? (
          <p className="px-2.5 text-xs text-muted-foreground" role="status">
            {t("knowledge.retrieval.recentLoading")}
          </p>
        ) : recentChats.length === 0 ? (
          <p className="px-2.5 text-xs text-muted-foreground">
            {t("knowledge.retrieval.recentEmpty")}
          </p>
        ) : (
          <div className="grid gap-1">
            {recentChats.map((item) => {
              const href = knowledgeRetrievalHref(workspaceId, { conversation: item.id });
              const active =
                isSearchRoute &&
                currentMode === "chat" &&
                currentConversationId === item.id;
              return (
                <Link
                  key={item.id}
                  to={href}
                  title={item.title}
                  className={sidebarItemVariants()}
                  aria-current={active ? "page" : undefined}
                  onMouseEnter={() => preloadRoute(href)}
                  onFocus={() => preloadRoute(href)}
                >
                  <MessageSquare aria-hidden="true" />
                  <span className="min-w-0 flex-1 truncate">{item.title}</span>
                </Link>
              );
            })}
          </div>
        )}
      </section>
    </div>
  );
}
