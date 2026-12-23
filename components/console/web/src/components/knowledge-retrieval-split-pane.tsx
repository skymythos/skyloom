import { Suspense, lazy } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight, FileText, X } from "lucide-react";
import { Link } from "react-router-dom";
import * as api from "../lib/http-api";
import { knowledgeDocumentHref, knowledgeError } from "../lib/knowledge-navigation";
import { cn } from "../lib/utils";
import { KnowledgeError, KnowledgeLoading } from "./knowledge-workspace-controls";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

const LazyKnowledgeRichMarkdown = lazy(() =>
  import("./knowledge-rich-markdown").then((module) => ({
    default: module.KnowledgeRichMarkdown,
  })),
);

export interface KnowledgeRetrievalSplitSource {
  knowledgeBaseId: string;
  documentId: string;
  revisionId?: string;
  chunkId?: string;
}

export function KnowledgeRetrievalSplitPane({
  workspaceId,
  source,
  baseName,
  scopeLabel,
  className,
  onClose,
}: {
  workspaceId: string;
  source: KnowledgeRetrievalSplitSource;
  baseName?: string;
  scopeLabel?: string;
  className?: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const baseQuery = useQuery({
    queryKey: ["knowledge-base", source.knowledgeBaseId, "metadata"],
    queryFn: () => api.getKnowledgeBaseMetadata(source.knowledgeBaseId),
    enabled: Boolean(source.knowledgeBaseId) && !baseName,
    retry: false,
  });
  const revisionQuery = useQuery({
    queryKey: [
      "knowledge-document-revision",
      source.knowledgeBaseId,
      source.documentId,
      source.revisionId ?? "",
    ],
    queryFn: () =>
      api.getKnowledgeDocumentRevision(
        source.knowledgeBaseId,
        source.documentId,
        source.revisionId!,
      ),
    enabled: Boolean(source.revisionId),
    retry: false,
  });
  const documentQuery = useQuery({
    queryKey: ["knowledge-document", source.knowledgeBaseId, source.documentId],
    queryFn: () => api.getKnowledgeDocument(source.knowledgeBaseId, source.documentId),
    enabled: !source.revisionId,
    retry: false,
  });

  const loading = source.revisionId ? revisionQuery.isPending : documentQuery.isPending;
  const error = source.revisionId ? revisionQuery.error : documentQuery.error;
  const title =
    (source.revisionId ? revisionQuery.data?.title : documentQuery.data?.title) ??
    t("knowledge.retrieval.splitTitle");
  const path = source.revisionId ? revisionQuery.data?.path : documentQuery.data?.path;
  const content = (source.revisionId ? revisionQuery.data?.content : documentQuery.data?.content) ?? "";
  const resolvedBaseName = baseName ?? baseQuery.data?.knowledgeBase.name;
  const documentHref = knowledgeDocumentHref(workspaceId, source.knowledgeBaseId, source.documentId, {
    revisionId: source.revisionId,
  });

  return (
    <aside
      aria-label={t("knowledge.retrieval.splitAria")}
      data-slot="knowledge-retrieval-split-pane"
      className={cn(
        "flex h-full min-h-0 flex-col border-l border-border bg-surface",
        className,
      )}
    >
      <header className="flex h-11 shrink-0 items-center justify-between gap-2 border-b border-border px-4">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <FileText className="size-4 shrink-0 text-info" aria-hidden="true" />
          <h2 className="min-w-0 flex-1 truncate text-sm font-semibold text-foreground" title={title}>
            {title}
          </h2>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button asChild variant="outline" size="xs" className="gap-1">
            <Link to={documentHref}>
              <span>{t("knowledge.retrieval.splitOpenDocument")}</span>
              <ArrowUpRight className="size-3.5" aria-hidden="true" />
            </Link>
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="size-7 min-h-7"
            aria-label={t("knowledge.retrieval.splitClose")}
            onClick={onClose}
          >
            <X className="size-4" aria-hidden="true" />
          </Button>
        </div>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto px-5 py-4">
        <div className="flex flex-wrap items-center gap-1.5">
          {resolvedBaseName && <Badge>{resolvedBaseName}</Badge>}
          {scopeLabel && <Badge tone="muted">{scopeLabel}</Badge>}
          {source.revisionId && <Badge tone="muted" className="font-mono">{source.revisionId}</Badge>}
          {source.chunkId && (
            <Badge tone="muted" className="font-mono text-console-action">
              {t("knowledge.retrieval.splitChunkTag", { chunkId: source.chunkId })}
            </Badge>
          )}
        </div>
        {path && <p className="mt-2 break-all font-mono text-xs text-muted-foreground">{path}</p>}
        <div className="mt-4 border-t border-border pt-4">
          {loading ? (
            <KnowledgeLoading label={t("knowledge.retrieval.splitLoading")} />
          ) : error ? (
            <KnowledgeError title={t("knowledge.retrieval.splitError")} detail={knowledgeError(error, t)} />
          ) : (
            <Suspense fallback={<KnowledgeLoading label={t("knowledge.retrieval.splitLoading")} />}>
              <LazyKnowledgeRichMarkdown content={content} />
            </Suspense>
          )}
        </div>
      </div>
    </aside>
  );
}
