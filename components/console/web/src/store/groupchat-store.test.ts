import { describe, expect, it } from "vitest";
import {
  groupChatQueryKey,
  mergeGroupPage,
  validGroupContext,
  type GroupChat,
  type GroupContext,
  type GroupMessagePage,
} from "./groupchat-store";

const page = (values: Partial<GroupMessagePage> = {}): GroupMessagePage => ({
  groupChatId: "g1",
  topicId: "t1",
  generation: "gen1",
  audienceRevision: 1,
  projectionScope: "member:alice",
  afterSeq: 0,
  coveredThrough: 2,
  committedSeq: 2,
  events: [
    {
      messageId: "m1",
      seq: 1,
      revision: 1,
      senderId: "alice",
      source: "web",
      text: "原消息",
      deleted: false,
      digest: "d1",
    },
    {
      messageId: "m2",
      seq: 2,
      revision: 1,
      senderId: "bob",
      source: "slack",
      text: "其他真人",
      deleted: false,
      digest: "d2",
    },
  ],
  ...values,
});

describe("GroupChat 授权投影", () => {
  it("空增量刷新展示名，范围切换不保留旧身份，消息与摘要保持原样", () => {
    const first = mergeGroupPage(null, page({ authors: {
      alice: { id: "alice", name: "Alice", kind: "human" },
    } }));
    const updated = mergeGroupPage(first, page({ afterSeq: 2, events: [], authors: {
      alice: { id: "alice", name: "张三", kind: "human" },
    } }));
    expect(updated.authors?.alice.name).toBe("张三");
    expect(updated.messages).toEqual(first.messages);
    expect(mergeGroupPage(updated, page({ audienceRevision: 2, events: [], authors: {} })).authors).toEqual({});
  });
  it("按稳定消息 ID 去重，重放不重复，修订保留原气泡位置", () => {
    const first = mergeGroupPage(null, page());
    expect(mergeGroupPage(first, page()).messages).toHaveLength(2);
    const revision = page({
      afterSeq: 2,
      coveredThrough: 3,
      committedSeq: 3,
      events: [{ ...first.messages[0], seq: 3, revision: 2, text: "已修订" }],
    });
    const next = mergeGroupPage(first, revision);
    expect(next.messages.map((item) => item.messageId)).toEqual(["m1", "m2"]);
    expect(next.messages[0].text).toBe("已修订");
    expect(mergeGroupPage(next, page()).messages[0].text).toBe("已修订");
  });
  it("受众修订变化后整包重读，不混入旧私人消息", () => {
    const current = mergeGroupPage(null, page());
    const next = mergeGroupPage(
      current,
      page({ audienceRevision: 2, events: [] }),
    );
    expect(next.messages).toEqual([]);
    expect(() =>
      mergeGroupPage(
        current,
        page({ audienceRevision: 2, afterSeq: 2, events: [] }),
      ),
    ).toThrow("chat.groupchatStore.thereIsAGapInTheGroup");
  });
  it("日志代际/群/话题变化要求从头投影，覆盖缺口不能假称同步", () => {
    const current = mergeGroupPage(null, page());
    for (const changed of [
      { generation: "gen2" },
      { topicId: "t2" },
      { groupChatId: "g2" },
      { projectionScope: "member:bob" },
    ]) {
      expect(() =>
        mergeGroupPage(current, page({ ...changed, afterSeq: 2, events: [] })),
      ).toThrow("chat.groupchatStore.thereIsAGapInTheGroup");
    }
    expect(() =>
      mergeGroupPage(
        current,
        page({ afterSeq: 3, coveredThrough: 4, committedSeq: 4, events: [] }),
      ),
    ).toThrow("chat.groupchatStore.thereIsAGapInTheGroup");
    expect(() => mergeGroupPage(null, page({ coveredThrough: 4 }))).toThrow(
      "chat.groupchatStore.theGroupMessageCoverageLevelIsInvalid",
    );
  });
  it("墓碑覆盖原正文，不能因旧事件重放复活", () => {
    const current = mergeGroupPage(null, page());
    const deleted = mergeGroupPage(
      current,
      page({
        afterSeq: 2,
        coveredThrough: 3,
        committedSeq: 3,
        events: [
          {
            ...current.messages[0],
            text: "",
            deleted: true,
            seq: 3,
            revision: 2,
          },
        ],
      }),
    );
    expect(mergeGroupPage(deleted, page()).messages[0]).toMatchObject({
      deleted: true,
      text: "",
    });
  });
  it("相同内容版本重放不能覆盖正文，删除修订清除 UI", () => {
    const content = [{ type: "ui" as const, id: "card", format: "fusion.ui/1", candidate: { result: "first" } }];
    const first = mergeGroupPage(null, page({ events: [{ ...page().events[0], contentRevision: 1, content }, page().events[1]] }));
    const repeated = mergeGroupPage(first, page({ afterSeq: 2, coveredThrough: 3, committedSeq: 3, events: [{ ...first.messages[0], seq: 3, text: "冲突", content: [{ ...content[0], candidate: { result: "stale" } }] }] }));
    expect(repeated.messages[0].content).toEqual(content);
    expect(repeated.messages[0].text).toBe("原消息");
    const deleted = mergeGroupPage(repeated, page({ afterSeq: 3, coveredThrough: 4, committedSeq: 4, events: [{ ...repeated.messages[0], seq: 4, revision: 2, deleted: true }] }));
    expect(deleted.messages[0]).toMatchObject({ text: "", deleted: true });
    expect(deleted.messages[0].content).toBeUndefined();
  });
  it("缓存键包括本人、Workspace、群和话题", () => {
    const scope = {
      ownerId: "alice",
      workspaceId: "ws1",
      groupChatId: "g1",
      topicId: "t1",
    };
    for (const changed of [
      { ownerId: "bob" },
      { workspaceId: "ws2" },
      { groupChatId: "g2" },
      { topicId: "t2" },
    ])
      expect(groupChatQueryKey(scope)).not.toEqual(
        groupChatQueryKey({ ...scope, ...changed }),
      );
  });
  it("冻结上下文必须与本人授权、代际、历史范围和截止水位一致", () => {
    const group: GroupChat = {
      groupChatId: "g1",
      topicId: "t1",
      generation: "gen1",
      audienceRevision: 1,
      projectionScope: "member:alice",
      committedSeq: 4,
      name: "群",
      ownerId: "alice",
      topics: [{ topicId: "t1", committedSeq: 4 }],
      members: [],
      actors: [],
      membership: { userId: "alice", workspaceId: "ws1", read: true, write: true, historyFrom: 2 },
    };
    const context: GroupContext = {
      snapshotId: "snap1",
      groupChatId: "g1",
      topicId: "t1",
      generation: "gen1",
      audienceRevision: 1,
      projectionScope: "member:alice",
      cutoffSeq: 4,
      historyFrom: 2,
      summaryThrough: 0,
      messages: [],
      digest: "digest",
    };
    expect(validGroupContext(group, context)).toBe(true);
    for (const changed of [
      { audienceRevision: 2 },
      { projectionScope: "member:bob" },
      { cutoffSeq: 3 },
      { historyFrom: 0 },
      { generation: "old" },
    ])
      expect(validGroupContext(group, { ...context, ...changed })).toBe(false);
  });
});
