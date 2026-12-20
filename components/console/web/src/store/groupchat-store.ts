import type { GroupChatExecuteRequest } from "../api/generated/models";
import { LocalizedError } from "../lib/i18n-errors";
import type { ColleagueScope } from "./colleague-store";

export interface GroupActor {
  id: string;
  name: string;
  responsibility?: string;
  kind: "human" | "agent";
  callable: boolean;
  restriction?: string;
}
/** 受权群历史的展示身份；与员工调用目录及不可变消息摘要分离。 */
export interface GroupMessageAuthor {
  id: string;
  name: string;
  kind: "human" | "agent" | "unknown";
  role?: "root" | "professional";
}
export interface GroupMember {
  userId: string;
  workspaceId: string;
  read: boolean;
  write: boolean;
  historyFrom: number;
}
interface GroupTopic {
  topicId: string;
  committedSeq: number;
}
export interface GroupChannelBinding {
  provider: string;
  externalGroupId: string;
  channelKind?: string;
  connectionId?: string;
  agentId?: string;
  isPrimaryCollector?: boolean;
  groupAllMsgVerified?: boolean;
  explicitLink?: boolean;
}
export interface GroupChat {
  groupChatId: string;
  topicId: string;
  canonicalGroupChatId?: string;
  canonicalTopicId?: string;
  name: string;
  ownerId: string;
  boundWorkspaceId?: string;
  sharedSandboxEnabled?: boolean;
  topics: GroupTopic[];
  members: GroupMember[];
  audienceRevision: number;
  generation: string;
  committedSeq: number;
  projectionScope: string;
  membership: GroupMember;
  channel?: GroupChannelBinding;
  actors: GroupActor[];
  actorLookupError?: string;
}
export type GroupDeliveryState =
  "pending" | "delivered" | "failed" | "unknown" | "not_required";
export interface GroupMessage {
  content?: import("../lib/chat-message-content").ChatContentPart[];
  contentRevision?: number;
  messageId: string;
  seq: number;
  revision: number;
  senderId: string;
  actorId?: string;
  replyTo?: string;
  targetActorId?: string;
  displaySeq?: number;
  source: string;
  deleted: boolean;
  text: string;
  digest: string;
}
export interface GroupMessagePage {
  groupChatId: string;
  topicId: string;
  generation: string;
  audienceRevision: number;
  projectionScope: string;
  afterSeq: number;
  coveredThrough: number;
  committedSeq: number;
  events: GroupMessage[];
  deliveryStates?: Record<string, GroupDeliveryState>;
  authors?: Record<string, GroupMessageAuthor>;
}
export interface GroupContext {
  snapshotId: string;
  groupChatId: string;
  topicId: string;
  generation: string;
  audienceRevision: number;
  projectionScope: string;
  cutoffSeq: number;
  historyFrom: number;
  summaryThrough: number;
  messages: GroupMessage[];
  digest: string;
}
export type GroupExecutionSettings = Pick<GroupChatExecuteRequest,
  "conversationId" | "runtimeId" | "modelRef" | "actionMode" | "workMode" | "skillReferences" | "workingRepository" | "materials"
>;
export interface GroupScope extends ColleagueScope {
  groupChatId: string;
  topicId: string;
}
export interface GroupExecutionRequest extends GroupScope {
  actorId: string;
  messageId: string;
  context: GroupContext;
  settings?: GroupExecutionSettings;
}
export interface GroupChatApi {
  get(input: GroupScope, signal: AbortSignal): Promise<GroupChat>;
  setMember(input: GroupScope & { expectedRevision: number; member: GroupMember; idempotencyKey: string }): Promise<GroupChat>;
  revise(input: GroupScope & { messageId: string; expectedRevision: number; text: string; deleted: boolean; idempotencyKey: string }): Promise<GroupMessage>;
  messages(
    input: GroupScope & { generation: string; afterSeq: number; limit: number },
    signal: AbortSignal,
  ): Promise<GroupMessagePage>;
  context(
    input: GroupScope & { cutoffSeq: number },
    signal: AbortSignal,
  ): Promise<GroupContext>;
  send(
    input: GroupScope & {
      text: string;
      replyTo?: string;
      actorId?: string;
      idempotencyKey: string;
    },
  ): Promise<{
    message: GroupMessage;
    deliveryState: GroupDeliveryState;
    replayed: boolean;
  }>;
}
export interface GroupProjection {
  groupChatId: string;
  topicId: string;
  generation: string;
  audienceRevision: number;
  projectionScope: string;
  coveredThrough: number;
  committedSeq: number;
  messages: GroupMessage[];
  authors?: Record<string, GroupMessageAuthor>;
}
export const groupChatQueryKey = (scope: GroupScope, ...parts: unknown[]) =>
  [
    "groupchat",
    scope.ownerId,
    scope.workspaceId,
    scope.groupChatId,
    scope.topicId,
    ...parts,
  ] as const;

/** 只在授权范围、日志代际及扫描水位吻合时合并，消息修订按稳定 ID 去重。 */
export function mergeGroupPage(
  current: GroupProjection | null,
  incoming: GroupMessagePage,
  options?: { allowTailStart?: boolean; prependOlder?: boolean },
): GroupProjection {
  const matches =
    current &&
    current.groupChatId === incoming.groupChatId &&
    current.topicId === incoming.topicId &&
    current.generation === incoming.generation &&
    current.audienceRevision === incoming.audienceRevision &&
    current.projectionScope === incoming.projectionScope;
  if (
    incoming.coveredThrough < incoming.afterSeq ||
    incoming.coveredThrough > incoming.committedSeq
  )
    throw new LocalizedError("chat.groupchatStore.theGroupMessageCoverageLevelIsInvalid");
  if (
    (!matches && !options?.allowTailStart && incoming.afterSeq !== 0) ||
    (matches && !options?.prependOlder && incoming.afterSeq > current.coveredThrough)
  )
    throw new LocalizedError("chat.groupchatStore.thereIsAGapInTheGroup");
  const merged = new Map<string, GroupMessage>(
    (matches ? current.messages : []).map((message) => [
      message.messageId,
      message,
    ]),
  );
  for (const event of incoming.events) {
    if (event.seq > incoming.coveredThrough || event.seq <= incoming.afterSeq)
      throw new LocalizedError("chat.groupchatStore.theGroupMessageExceedsTheAuthorizedScanning");
    const previous = merged.get(event.messageId);
    if (
      !previous ||
      event.revision > previous.revision ||
      (event.revision === previous.revision && event.seq > previous.seq)
    ) {
      merged.set(event.messageId, {
        ...event,
        ...(event.deleted ? { text: "", content: undefined } : previous?.content !== undefined && (event.contentRevision ?? event.revision) <= (previous.contentRevision ?? previous.revision) ? { text: previous.text, content: previous.content, contentRevision: previous.contentRevision } : {}),
        displaySeq: options?.prependOlder && previous
          ? Math.min(previous.displaySeq ?? previous.seq, event.seq)
          : previous?.displaySeq ?? previous?.seq ?? event.seq,
      });
    } else if (options?.prependOlder && previous) {
      const earliestSeq = Math.min(previous.displaySeq ?? previous.seq, event.seq);
      if (earliestSeq !== (previous.displaySeq ?? previous.seq)) {
        merged.set(event.messageId, { ...previous, displaySeq: earliestSeq });
      }
    }
  }
  return {
    groupChatId: incoming.groupChatId,
    topicId: incoming.topicId,
    generation: incoming.generation,
    audienceRevision: incoming.audienceRevision,
    projectionScope: incoming.projectionScope,
    coveredThrough: Math.max(
      matches ? current.coveredThrough : 0,
      incoming.coveredThrough,
    ),
    committedSeq: Math.max(
      matches ? current.committedSeq : 0,
      incoming.committedSeq,
    ),
    messages: [...merged.values()].sort(
      (a, b) =>
        (a.displaySeq ?? a.seq) - (b.displaySeq ?? b.seq) ||
        a.messageId.localeCompare(b.messageId),
    ),
    authors: options?.prependOlder
      ? {
          ...incoming.authors,
          ...(matches ? current.authors : {}),
        }
      : {
          ...(matches ? current.authors : {}),
          ...incoming.authors,
        },
  };
}
export function validGroupContext(
  group: GroupChat,
  context: GroupContext,
): boolean {
  return (
    context.groupChatId === group.groupChatId &&
    context.topicId === group.topicId &&
    context.generation === group.generation &&
    context.audienceRevision === group.audienceRevision &&
    context.projectionScope === group.projectionScope &&
    context.cutoffSeq === group.committedSeq &&
    context.historyFrom === group.membership.historyFrom
  );
}
