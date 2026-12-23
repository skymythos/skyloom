import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, Search, X } from "lucide-react";
import * as api from "../lib/http-api";
import { knowledgeError } from "../lib/knowledge-navigation";
import type { KnowledgeSearchHit } from "../lib/types";
import { cn } from "../lib/utils";
import type { KnowledgeRetrievalSplitSource } from "./knowledge-retrieval-split-pane";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { useI18n } from "./use-i18n";

interface DirectSearchRequest {
  query: string;
  knowledgeBaseId: string;
  limit: number;
}

function highlightQueryTokens(text: string, query: string) {
  const tokens = query
    .trim()
    .split(/\s+/)
    .filter((token) => token.length >= 2)
    .sort((a, b) => b.length - a.length)
    .map((token) => token.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
  if (!tokens.length) return text;
  const pattern = new RegExp(`(${tokens.join("|")})`, "gi");
  const parts = text.split(pattern);
  if (parts.length <= 1) return text;
  return parts.map((part, index) =>
    index % 2 === 1 ? (
      <mark key={index} className="rounded-sm bg-focus-soft px-0.5 text-foreground">
        {part}
      </mark>
    ) : (
      part
    ),
  );
}

function hitSourceKey(hit: KnowledgeSearchHit) {
  return `${hit.knowledgeBaseId}:${hit.documentId}:${hit.documentRevisionId}:${hit.chunkId ?? ""}`;
}

function DirectSearchHitCard({
  hit,
  rank,
  query,
  baseName,
  scopeLabel,
  selected,
  onSelect,
}: {
  hit: KnowledgeSearchHit;
  rank: number;
  query: string;
  baseName: string;
  scopeLabel?: string;
  selected: boolean;
  onSelect: () => void;
}) {
  const { t } = useI18n();
  const title = hit.title.trim() || t("knowledge.untitledDocument");
  return (
    <article
      data-slot="knowledge-direct-hit-card"
      className={cn(
        "relative grid gap-2.5 rounded-xl border p-4 transition-colors",
        selected
          ? "border-accent bg-surface-selected"
          : "border-border bg-surface hover:border-border-strong hover:bg-surface-hover",
      )}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <Badge tone="muted" className="shrink-0 font-semibold tabular-nums">
            {t("knowledge.retrieval.directRank", { rank })}
          </Badge>
          <Button
            type="button"
            variant="ghost"
            className="h-auto min-w-0 flex-1 justify-start p-0 text-left text-sm font-semibold whitespace-normal text-foreground after:absolute after:inset-0 after:rounded-xl focus-visible:after:ring-2 focus-visible:after:ring-ring"
            onClick={onSelect}
          >
            <span className="min-w-0 truncate">{title}</span>
          </Button>
        </div>
        <Badge className="shrink-0 bg-success-soft text-success tabular-nums">
          {t("knowledge.retrieval.directScore", { score: hit.score.toFixed(3) })}
        </Badge>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge tone="muted">{scopeLabel ? `${baseName} · ${scopeLabel}` : baseName}</Badge>
          {hit.chunkId && <Badge tone="muted" className="font-mono">{hit.chunkId}</Badge>}
          {hit.documentRevisionId && (
            <Badge tone="muted" className="font-mono">{hit.documentRevisionId}</Badge>
          )}
        </div>
        <span className="font-medium text-console-action">
          {selected
            ? t("knowledge.retrieval.directPreviewActive")
            : t("knowledge.retrieval.directOpenSource")}
        </span>
      </div>
      <p className="rounded-lg border border-border bg-surface-subtle px-3 py-2.5 text-chat leading-relaxed whitespace-pre-wrap break-words text-console-secondary">
        {highlightQueryTokens(hit.content, query)}
      </p>
    </article>
  );
}

export function KnowledgeDirectSearchPane({
  workspaceId,
  knowledgeBaseId,
  initialQuery = "",
  baseMetaMap,
  selectedSource,
  onSelectHit,
  onBroadenScope,
  onAskAssistant,
  onHitsChange,
}: {
  workspaceId: string;
  knowledgeBaseId: string;
  initialQuery?: string;
  baseMetaMap: ReadonlyMap<string, { name: string; scopeLabel: string }>;
  selectedSource: KnowledgeRetrievalSplitSource | null;
  onSelectHit: (source: KnowledgeRetrievalSplitSource) => void;
  onBroadenScope: () => void;
  onAskAssistant: (query: string) => void;
  onHitsChange?: (hits: KnowledgeSearchHit[]) => void;
}) {
  const { t } = useI18n();
  const [draftQuery, setDraftQuery] = useState(initialQuery);
  const [topK, setTopK] = useState("10");
  const [request, setRequest] = useState<DirectSearchRequest | null>(() => {
    const trimmed = initialQuery.trim();
    return trimmed ? { query: trimmed, knowledgeBaseId, limit: 10 } : null;
  });
  const consumedInitial = useRef(initialQuery);

  useEffect(() => {
    const trimmed = initialQuery.trim();
    if (!trimmed || consumedInitial.current === initialQuery) return;
    consumedInitial.current = initialQuery;
    setDraftQuery(trimmed);
    setRequest({ query: trimmed, knowledgeBaseId, limit: Number(topK) });
  }, [initialQuery, knowledgeBaseId, topK]);

  useEffect(() => {
    setRequest((current) =>
      current && current.knowledgeBaseId !== knowledgeBaseId
        ? { ...current, knowledgeBaseId }
        : current,
    );
  }, [knowledgeBaseId]);

  const searchQuery = useQuery({
    queryKey: [
      "knowledge-direct-search",
      workspaceId,
      request?.knowledgeBaseId ?? "",
      request?.query ?? "",
      request?.limit ?? 10,
    ],
    queryFn: () =>
      request!.knowledgeBaseId
        ? api.searchKnowledgeBase(request!.knowledgeBaseId, request!.query, request!.limit)
        : api.searchKnowledgeBases(request!.query, request!.limit),
    enabled: Boolean(request?.query.trim()),
    retry: false,
  });

  useEffect(() => {
    onHitsChange?.(searchQuery.data ?? []);
  }, [onHitsChange, searchQuery.data]);

  const submitSearch = (nextLimit = Number(topK)) => {
    const trimmed = draftQuery.trim();
    if (!trimmed) return;
    const nextRequest = { query: trimmed, knowledgeBaseId, limit: nextLimit };
    if (
      request &&
      request.query === nextRequest.query &&
      request.knowledgeBaseId === nextRequest.knowledgeBaseId &&
      request.limit === nextRequest.limit
    ) {
      void searchQuery.refetch();
      return;
    }
    setRequest(nextRequest);
  };

  const hits = searchQuery.data ?? [];
  const hasSearched = Boolean(request?.query);

  return (
    <div
      data-slot="knowledge-direct-search-pane"
      className="min-h-0 flex-1 overflow-y-auto px-5 py-6 xl:px-8"
    >
      <div className="mx-auto grid w-full max-w-205 gap-4">
        <form
          className="flex flex-wrap items-center gap-2 rounded-2xl border border-border-strong bg-surface p-2 focus-within:border-ring"
          aria-label={t("knowledge.retrieval.directFormAria")}
          onSubmit={(event) => {
            event.preventDefault();
            submitSearch();
          }}
        >
          <Search className="ml-2 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div className="min-w-48 flex-1">
            <Input
              aria-label={t("knowledge.hybridInputLabel")}
              className="border-0 bg-transparent shadow-none focus-visible:ring-0"
              value={draftQuery}
              placeholder={t("knowledge.retrieval.directInputPlaceholder")}
              onChange={(event) => setDraftQuery(event.target.value)}
            />
          </div>
          {draftQuery.length > 0 && (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="size-7 min-h-7 text-muted-foreground"
              aria-label={t("knowledge.searchClear")}
              onClick={() => setDraftQuery("")}
            >
              <X className="size-3.5" aria-hidden="true" />
            </Button>
          )}
          <SelectControl
            ariaLabel={t("knowledge.retrieval.directTopK")}
            width="auto"
            value={topK}
            placeholder={t("knowledge.retrieval.directTopKOption", { count: 10 })}
            options={[
              { value: "10", label: t("knowledge.retrieval.directTopKOption", { count: 10 }) },
              { value: "20", label: t("knowledge.retrieval.directTopKOption", { count: 20 }) },
            ]}
            onChange={(value) => {
              setTopK(value);
              if (request) submitSearch(Number(value));
            }}
          />
          <Button type="submit" disabled={!draftQuery.trim() || searchQuery.isFetching}>
            {searchQuery.isFetching ? t("knowledge.searching") : t("knowledge.searchAction")}
          </Button>
        </form>

        <div className="flex flex-wrap items-center justify-between gap-2 px-1 text-xs text-muted-foreground">
          <div className="flex items-center gap-2">
            {hasSearched ? (
              <span>
                {searchQuery.isFetching
                  ? t("knowledge.searching")
                  : t("knowledge.retrieval.directStatusCount", { count: hits.length })}
              </span>
            ) : (
              <span>{t("knowledge.retrieval.directIdleHint")}</span>
            )}
          </div>
          <Button
            type="button"
            variant="ghost"
            size="xs"
            className="gap-1 text-console-action"
            onClick={() => onAskAssistant(draftQuery.trim())}
          >
            <span>{t("knowledge.retrieval.directAskAssistant")}</span>
            <ArrowRight className="size-3.5" aria-hidden="true" />
          </Button>
        </div>

        {searchQuery.isError && (
          <p role="alert" className="text-xs text-destructive">
            {t("knowledge.searchFailed", { detail: knowledgeError(searchQuery.error, t) })}
          </p>
        )}

        {hasSearched && !searchQuery.isFetching && !searchQuery.isError && hits.length === 0 && (
          <div className="grid justify-items-center gap-2.5 rounded-xl border border-dashed border-border-strong bg-surface p-8 text-center">
            <p className="text-sm font-semibold text-foreground">
              {t("knowledge.retrieval.directNoHitsTitle")}
            </p>
            <p className="max-w-prose text-xs text-muted-foreground">
              {t("knowledge.retrieval.directNoHitsHelp")}
            </p>
            <div className="mt-1 flex flex-wrap justify-center gap-2">
              {knowledgeBaseId && (
                <Button type="button" variant="outline" size="sm" onClick={onBroadenScope}>
                  {t("knowledge.retrieval.directBroadenScope")}
                </Button>
              )}
              <Button type="button" size="sm" onClick={() => onAskAssistant(draftQuery.trim())}>
                {t("knowledge.retrieval.directAskAssistant")}
              </Button>
            </div>
          </div>
        )}

        <div className="grid gap-2.5">
          {hits.map((hit, index) => {
            const meta = baseMetaMap.get(hit.knowledgeBaseId);
            const selected = Boolean(
              selectedSource &&
                selectedSource.knowledgeBaseId === hit.knowledgeBaseId &&
                selectedSource.documentId === hit.documentId &&
                (!selectedSource.chunkId || selectedSource.chunkId === hit.chunkId),
            );
            return (
              <DirectSearchHitCard
                key={hitSourceKey(hit)}
                hit={hit}
                rank={index + 1}
                query={request?.query ?? draftQuery}
                baseName={meta?.name ?? hit.knowledgeBaseId}
                scopeLabel={meta?.scopeLabel}
                selected={selected}
                onSelect={() =>
                  onSelectHit({
                    knowledgeBaseId: hit.knowledgeBaseId,
                    documentId: hit.documentId,
                    revisionId: hit.documentRevisionId || undefined,
                    chunkId: hit.chunkId,
                  })
                }
              />
            );
          })}
        </div>
      </div>
    </div>
  );
}
