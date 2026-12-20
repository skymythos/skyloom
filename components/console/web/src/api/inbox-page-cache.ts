import type { InboxFeed, InboxItem } from "./coordination";

export const INBOX_PAGE_SIZE = 20;
export const INBOX_PAGES_PER_BATCH = 5;
export const MAX_CACHED_INBOX_PAGES = 100;

const INBOX_BATCH_SIZE = INBOX_PAGE_SIZE * INBOX_PAGES_PER_BATCH;
const MAX_WINDOW_DEPTH = 100;
const WINDOW_DIGEST_LENGTHS = { v1: 64, v2: 32 } as const;
const NON_HEX_DIGIT = /[^a-f0-9]/;
const PAGE_TAG = /^W\/"inbox-v1-([a-f0-9]{64})"$/;

export type InboxPageRequest = { pageOffset: number; page: number; size: number; cursor?: string };
export type InboxPage = {
  request: InboxPageRequest;
  items: InboxItem[];
  hasMore: boolean;
  partial: boolean;
  cursor?: string;
  revision?: string;
  tag?: string;
};
export type InboxWindow = {
  scope: string;
  depth: number;
  cursor?: string;
  revision?: string;
  retiredUntil?: number;
  pages?: readonly InboxPage[];
};
export type InboxWindowRequest = { header: string; version: keyof typeof WINDOW_DIGEST_LENGTHS; large: number; small: number };
export type InboxWindowProof = Pick<InboxWindowRequest, "version" | "large"> & { digests: string[] };

function inboxPageDigest(tag?: string): string | undefined {
  const match = tag?.match(PAGE_TAG);
  if (match && match[0] === tag) return match[1];
}

export function inboxPageETag(feed: InboxFeed, request: InboxPageRequest, revision?: string, tag?: string): string | undefined {
  if (!revision || !tag || feed === "authorization") return;
  if (feed === "questions" && request.page === 1) return tag === `W/"${revision}-${request.size}"` ? tag : undefined;
  return inboxPageDigest(tag) ? tag : undefined;
}

export function requestInboxWindow(window: InboxWindow | undefined, depth: number): InboxWindowRequest | undefined {
  const { pages, revision } = window ?? {};
  if (window?.depth !== depth || !revision || !validDigest(revision, 64) || !pages || pages.length < 2 || pages.length > MAX_WINDOW_DEPTH) return;
  let cursor: string | undefined;
  let pageOffset = 0;
  let large = 0;
  let small = 0;
  const cursors = new Set<string>();
  for (const page of pages) {
    const { request } = page;
    if (request.pageOffset !== pageOffset || request.page !== 1 || request.cursor !== cursor ||
        (pageOffset > 0 && !cursor) || page.revision !== revision || !inboxPageDigest(page.tag) ||
        page.hasMore !== Boolean(page.cursor) || (page.cursor && cursors.has(page.cursor))) return;
    if (request.size === INBOX_BATCH_SIZE && small === 0) large++;
    else if (request.size === INBOX_PAGE_SIZE) small++;
    else return;

    pageOffset += request.size / INBOX_PAGE_SIZE;
    cursor = page.cursor;
    if (cursor) cursors.add(cursor);
  }
  if (cursor !== window.cursor || pageOffset > depth || pageOffset > MAX_WINDOW_DEPTH || (cursor && pageOffset !== depth)) return;
  if (small) return { header: `v2.${large}.${small}.${revision}`, version: "v2", large, small };
  return { header: `v1.${large}.${revision}`, version: "v1", large, small };
}

export function verifyInboxWindow(header: string | undefined, request: InboxWindowRequest | undefined, firstTag?: string): InboxWindowProof | undefined {
  if (!request || !header) return;
  const groups = request.large + request.small;
  const length = WINDOW_DIGEST_LENGTHS[request.version];
  if (header.length > request.version.length + groups * (1 + length)) return;
  const [version, ...digests] = header.split(".");
  if (version !== request.version || digests.length === 0 || digests.length > groups ||
      digests[0] !== inboxPageDigest(firstTag)?.slice(0, length) || !digests.every(digest => validDigest(digest, length))) return;
  return { version: request.version, large: request.large, digests };
}

export function inboxWindowPageMatches(proof: InboxWindowProof | undefined, { request, tag }: InboxPage): boolean {
  if (!proof) return false;
  const batchDepth = proof.large * INBOX_PAGES_PER_BATCH;
  const inBatch = request.pageOffset < batchDepth;
  if (request.size !== (inBatch ? INBOX_BATCH_SIZE : INBOX_PAGE_SIZE)) return false;
  const group = inBatch ? request.pageOffset / INBOX_PAGES_PER_BATCH : proof.large + request.pageOffset - batchDepth;
  const digest = proof.digests[group];
  return Boolean(digest && inboxPageDigest(tag)?.slice(0, WINDOW_DIGEST_LENGTHS[proof.version]) === digest);
}

export function shouldBatchInboxTail(proof: InboxWindowProof | undefined, depth: number, pages?: readonly InboxPage[]): boolean {
  if (proof?.version !== "v2" || !pages) return false;
  const smallDepth = depth - proof.large * INBOX_PAGES_PER_BATCH;
  const batchedReads = Math.floor(smallDepth / INBOX_PAGES_PER_BATCH) + smallDepth % INBOX_PAGES_PER_BATCH;
  const firstUncheckedSmall = Math.max(1, proof.large);
  const reusable = pages.slice(firstUncheckedSmall).filter(page => inboxWindowPageMatches(proof, page)).length;
  const uncheckedReads = smallDepth - (proof.large === 0 ? 1 : 0) - reusable;
  return uncheckedReads > batchedReads;
}

function validDigest(digest: string, length: number): boolean {
  return digest.length === length && !NON_HEX_DIGIT.test(digest);
}
