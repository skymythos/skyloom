import {
  getPlatformKnowledgeArticleContentUrl,
  platformKnowledgeArticle,
  platformKnowledgeArticles,
  platformKnowledgeBase,
  platformKnowledgeBases,
  platformKnowledgeOverview,
} from "../api/generated/platform-knowledge/platform-knowledge";
import type {
  PlatformKnowledgeArticle as Article,
  PlatformKnowledgeArticleDetail,
  PlatformKnowledgeBaseSummary,
} from "../api/generated/models";

export type { PlatformKnowledgeArticleDetail };
export type PlatformKnowledgeBase = PlatformKnowledgeBaseSummary;
export type PlatformKnowledgeArticle = Article;
export type PlatformKnowledgePage<T> = { data: T[]; total: number };

export const getPlatformKnowledgeOverview = async (signal?: AbortSignal) =>
  (await platformKnowledgeOverview({ signal })).data;
export const listPlatformKnowledgeBases = async (
  input: {
    q?: string;
    workspaceId?: string;
    scope?: string;
    sort: string;
    page: number;
    size: number;
  },
  signal?: AbortSignal,
): Promise<PlatformKnowledgePage<PlatformKnowledgeBase>> => {
  const scope =
    input.scope === "self" ||
    input.scope === "workspace" ||
    input.scope === "public"
      ? input.scope
      : undefined;
  const sort =
    input.sort === "name" || input.sort === "bytes" || input.sort === "articles"
      ? input.sort
      : "updated";
  const result = await platformKnowledgeBases(
    {
      ...input,
      q: input.q || undefined,
      workspaceId: input.workspaceId || undefined,
      scope,
      sort,
    },
    { signal },
  );
  return { data: result.data, total: result.total };
};
export const getPlatformKnowledgeBase = async (
  knowledgeBaseId: string,
  signal?: AbortSignal,
) => (await platformKnowledgeBase({ knowledgeBaseId }, { signal })).data;
export const listPlatformKnowledgeArticles = async (
  input: {
    knowledgeBaseId: string;
    q?: string;
    sort: string;
    page: number;
    size: number;
  },
  signal?: AbortSignal,
): Promise<PlatformKnowledgePage<PlatformKnowledgeArticle>> => {
  const sort =
    input.sort === "name" || input.sort === "bytes" ? input.sort : "updated";
  const result = await platformKnowledgeArticles(
    { ...input, sort },
    { signal },
  );
  return { data: result.data, total: result.total };
};
export const getPlatformKnowledgeArticle = async (
  knowledgeBaseId: string,
  documentId: string,
  signal?: AbortSignal,
) =>
  (await platformKnowledgeArticle({ knowledgeBaseId, documentId }, { signal }))
    .data;
export const platformKnowledgeArticleContentURL = (
  knowledgeBaseId: string,
  documentId: string,
) => getPlatformKnowledgeArticleContentUrl({ knowledgeBaseId, documentId });
