import { chatContentText, readChatContent } from "./chat-message-content";
import { LocalizedError } from "./i18n-errors";
import {
  groupChatsList,
  groupChatGet,
  groupChatMessages,
  groupChatContext,
  groupChatCreate,
  groupChatSend,
  groupChatExecute,
  groupChatSetMember,
  groupChatRevise,
} from "../api/generated/group-chat/group-chat";
import { ApiClientError } from "../api/errors";
import type {
  GroupChat,
  GroupChatApi,
  GroupMessage,
  GroupDeliveryState,
  GroupMessagePage,
  GroupMessageAuthor,
  GroupContext,
  GroupExecutionRequest,
  GroupMember,
} from "../store/groupchat-store";
type Wire = Record<string, unknown>;
function object(value: unknown): Wire {
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new LocalizedError("chat.groupchatApi.theGroupAPIReturnedAnInvalidObject");
  return value as Wire;
}
function str(value: unknown): string {
  if (typeof value !== "string") throw new LocalizedError("chat.groupchatApi.groupAPITextFieldIsInvalid");
  return value;
}
function num(value: unknown): number {
  if (typeof value !== "number" || !Number.isSafeInteger(value) || value < 0)
    throw new LocalizedError("chat.groupchatApi.theGroupAPIWaterLevelFieldIs");
  return value;
}
function array(value: unknown): unknown[] {
  if (value === null || value === undefined) return [];
  if (!Array.isArray(value)) throw new LocalizedError("chat.groupchatApi.groupAPIListFieldIsInvalid");
  return value;
}
function authors(
  value: unknown,
): Record<string, GroupMessageAuthor> | undefined {
  if (value === undefined) return undefined;
  return Object.fromEntries(
    Object.entries(object(value)).map(([id, raw]) => {
      const author = object(raw);
      const kind = author.kind;
      const role = author.role;
      if (
        author.id !== id ||
        !id.trim() ||
        (kind !== "human" && kind !== "agent" && kind !== "unknown") ||
        (role !== undefined &&
          (kind !== "agent" || (role !== "root" && role !== "professional")))
      )
        throw new LocalizedError("chat.groupchatApi.groupAPIReturnedInvalidMessageAuthorship");
      return [
        id,
        { id, name: str(author.name).trim(), kind, ...(role ? { role } : {}) },
      ];
    }),
  );
}
const commandOptions = (key: string) => ({
  headers: { "Idempotency-Key": key },
});
function message(value: unknown): GroupMessage {
  const v = object(value);
  const content = v.content === undefined ? undefined : readChatContent(v.content);
  return {
    ...(content !== undefined ? { content } : {}),
    ...(Number.isSafeInteger(v.contentRevision) && (v.contentRevision as number) >= 0 ? { contentRevision: v.contentRevision as number } : {}),
    messageId: str(v.messageId),
    seq: num(v.seq),
    revision: num(v.revision),
    senderId: str(v.senderId),
    actorId:
      typeof v.actorId === "string" && v.actorId.trim() ? v.actorId : undefined,
    targetActorId:
      typeof v.targetActorId === "string" && v.targetActorId.trim()
        ? v.targetActorId
        : undefined,
    replyTo:
      typeof v.replyTo === "string" && v.replyTo.trim() ? v.replyTo : undefined,
    source: str(v.source),
    deleted: v.deleted === true,
    text: chatContentText(content, content === undefined && v.deleted !== true ? str(v.text) : typeof v.text === "string" ? v.text : ""),
    digest: str(v.digest),
  };
}
function group(value: unknown): GroupChat {
  const v = object(value);
  const canonicalGroupChatId =
    typeof v.canonicalGroupChatId === "string" && v.canonicalGroupChatId.trim()
      ? v.canonicalGroupChatId
      : undefined;
  const canonicalTopicId =
    typeof v.canonicalTopicId === "string" && v.canonicalTopicId.trim()
      ? v.canonicalTopicId
      : undefined;
  if (Boolean(canonicalGroupChatId) !== Boolean(canonicalTopicId))
    throw new LocalizedError("chat.groupchatApi.theSwarmAPIReturnedAnIncompleteMerge");
  const members = array(v.members).map((raw): GroupMember => {
    const member = object(raw);
    return {
      userId: str(member.userId),
      workspaceId: str(member.workspaceId),
      read: member.read === true,
      write: member.write === true,
      historyFrom: num(member.historyFrom),
    };
  });
  const member = object(v.membership);
  const topics = array(v.topics).map((raw) => {
    const topic = object(raw);
    return {
      topicId: str(topic.topicId),
      committedSeq: num(topic.committedSeq),
    };
  });
  const rawChannel = v.channel && typeof v.channel === "object" ? object(v.channel) : undefined;
  return {
    channel: rawChannel
      ? {
          provider: str(rawChannel.provider),
          externalGroupId: str(rawChannel.externalGroupId),
          ...(typeof rawChannel.channelKind === "string" ? { channelKind: rawChannel.channelKind } : {}),
          ...(typeof rawChannel.connectionId === "string" ? { connectionId: rawChannel.connectionId } : {}),
          ...(typeof rawChannel.agentId === "string" ? { agentId: rawChannel.agentId } : {}),
          ...(typeof rawChannel.isPrimaryCollector === "boolean" ? { isPrimaryCollector: rawChannel.isPrimaryCollector } : {}),
          ...(typeof rawChannel.groupAllMsgVerified === "boolean" ? { groupAllMsgVerified: rawChannel.groupAllMsgVerified } : {}),
          ...(typeof rawChannel.explicitLink === "boolean" ? { explicitLink: rawChannel.explicitLink } : {}),
        }
      : undefined,
    groupChatId: str(v.groupChatId),
    topicId: str(v.topicId),
    canonicalGroupChatId,
    canonicalTopicId,
    name: str(v.name),
    ownerId: str(v.ownerId),
    ...(typeof v.boundWorkspaceId === "string" && v.boundWorkspaceId.trim() ? { boundWorkspaceId: v.boundWorkspaceId.trim() } : {}),
    ...(typeof v.sharedSandboxEnabled === "boolean" ? { sharedSandboxEnabled: v.sharedSandboxEnabled } : {}),
    topics: topics.length
      ? topics
      : [{ topicId: str(v.topicId), committedSeq: num(v.committedSeq) }],
    members,
    audienceRevision: num(v.audienceRevision),
    generation: str(v.generation),
    committedSeq: num(v.committedSeq),
    projectionScope: str(v.projectionScope),
    membership: {
      userId: str(member.userId),
      workspaceId: str(member.workspaceId),
      read: member.read === true,
      write: member.write === true,
      historyFrom: num(member.historyFrom),
    },
    actors: members.map((person) => {
      const id = person.userId;
      return {
        id,
        name: id,
        kind: "human" as const,
        callable: false,
      };
    }),
  };
}
export async function listGroupChats(
  input: { page: number; size: number; q?: string },
  signal: AbortSignal,
): Promise<{ items: GroupChat[]; total: number }> {
  const result = await groupChatsList(input, { signal });
  return { items: array(result.data).map(group), total: num(result.total) };
}
export async function createGroupChat(input: {
  name: string;
  workspaceId: string;
  idempotencyKey: string;
}): Promise<GroupChat> {
  return group(
    (
      await groupChatCreate(
        { name: input.name, workspaceId: input.workspaceId },
        commandOptions(input.idempotencyKey),
      )
    ).data,
  );
}
export const groupChatApi: GroupChatApi = {
  async setMember(input) {
    return group(
      (
        await groupChatSetMember(
          {
            groupChatId: input.groupChatId,
            expectedRevision: input.expectedRevision,
            member: input.member,
          },
          commandOptions(input.idempotencyKey),
        )
      ).data,
    );
  },
  async revise(input) {
    const result = object(
      (
        await groupChatRevise(
          {
            groupChatId: input.groupChatId,
            topicId: input.topicId,
            messageId: input.messageId,
            expectedRevision: input.expectedRevision,
            text: input.text,
            deleted: input.deleted,
          },
          commandOptions(input.idempotencyKey),
        )
      ).data,
    );
    return message(result.message);
  },
  async get(input, signal) {
    const v = group(
      (
        await groupChatGet(
          { groupChatId: input.groupChatId, topicId: input.topicId },
          { signal },
        )
      ).data,
    );
    return v;
  },
  async messages(input, signal) {
    const v = object(
      (
        await groupChatMessages(
          {
            groupChatId: input.groupChatId,
            topicId: input.topicId,
            generation: input.generation,
            afterSeq: input.afterSeq,
            limit: input.limit,
          },
          { signal },
        )
      ).data,
    );
    return {
      groupChatId: str(v.groupChatId),
      topicId: str(v.topicId),
      generation: str(v.generation),
      audienceRevision: num(v.audienceRevision),
      projectionScope: str(v.projectionScope),
      afterSeq: num(v.afterSeq),
      coveredThrough: num(v.coveredThrough),
      committedSeq: num(v.committedSeq),
      events: array(v.events).map(message),
      authors: authors(v.authors),
      deliveryStates: v.deliveryStates
        ? Object.fromEntries(
            Object.entries(object(v.deliveryStates)).map(([id, state]) => {
              if (
                ![
                  "pending",
                  "delivered",
                  "failed",
                  "unknown",
                  "not_required",
                ].includes(str(state))
              )
                throw new LocalizedError("chat.groupchatApi.theGroupMessageDeliveryStatusIsUnknown");
              return [id, state as GroupDeliveryState];
            }),
          )
        : undefined,
    } satisfies GroupMessagePage;
  },
  async context(input, signal) {
    const v = object(
      (
        await groupChatContext(
          {
            groupChatId: input.groupChatId,
            topicId: input.topicId,
            cutoffSeq: input.cutoffSeq,
          },
          { signal },
        )
      ).data,
    );
    return {
      snapshotId: str(v.snapshotId),
      groupChatId: str(v.groupChatId),
      topicId: str(v.topicId),
      generation: str(v.generation),
      audienceRevision: num(v.audienceRevision),
      projectionScope: str(v.projectionScope),
      cutoffSeq: num(v.cutoffSeq),
      historyFrom: num(v.historyFrom),
      summaryThrough: num(v.summaryThrough),
      messages: array(v.messages).map(message),
      digest: str(v.digest),
    } satisfies GroupContext;
  },
  async send(input) {
    const v = object(
      (
        await groupChatSend(
          {
            groupChatId: input.groupChatId,
            topicId: input.topicId,
            text: input.text,
            replyTo: input.replyTo,
            actorId: input.actorId,
          },
          commandOptions(input.idempotencyKey),
        )
      ).data,
    );
    const state = str(v.deliveryState);
    if (
      !["pending", "delivered", "failed", "unknown", "not_required"].includes(
        state,
      )
    )
      throw new LocalizedError("chat.groupchatApi.theGroupMessageDeliveryStatusIsUnknown");
    return {
      message: message(v.message),
      deliveryState: state as GroupDeliveryState,
      replayed: v.replayed === true,
    };
  },
};
/** 服务端核对精确员工、已保存消息与冻结快照，浏览器不提交 Runner ACK。 */
export async function requestGroupExecution(
  input: GroupExecutionRequest,
): Promise<{ state: "admitted" | "waiting_context"; reason?: string; error?: LocalizedError }> {
  try {
    const result = object(
      (
        await groupChatExecute(
          {
            workspaceId: input.workspaceId,
            groupChatId: input.groupChatId,
            topicId: input.topicId,
            employeeId: input.actorId,
            messageId: input.messageId,
            snapshotId: input.context.snapshotId,
            cutoffSeq: input.context.cutoffSeq,
            ...input.settings,
          },
          commandOptions(
            `group-execute:${input.groupChatId}:${input.messageId}:${input.actorId}`,
          ),
        )
      ).data,
    );
    const state = str(result.state);
    if (state !== "admitted" && state !== "waiting_context")
      throw new LocalizedError("chat.groupchatApi.theGroupExecutionResponsePhaseIsInvalid");
    return {
      state,
      reason: typeof result.reason === "string" ? result.reason : undefined,
    };
  } catch (error) {
    if (
      error instanceof ApiClientError &&
      error.code === "groupchat.waiting_context"
    )
      // reason 保留既有 API 原始诊断合同；界面只渲染 error 的当前语言描述。
      return { state: "waiting_context", reason: error.message, error: new LocalizedError("chat.interface.waitingForFrozenContext", undefined, { cause: error }) };
    throw error;
  }
}

export { group as parseGroupChat, message as parseGroupMessage };
