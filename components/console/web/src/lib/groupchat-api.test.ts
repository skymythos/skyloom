import { formatTranslatedError } from "./i18n-errors";
import { translate } from "./i18n";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpClient } from "../api/client";
import { ApiClientError } from "../api/errors";
import { groupChatApi, requestGroupExecution } from "./groupchat-api";
import { listEmployeeCandidates } from "./colleague-api";
vi.mock("../api/client", () => ({ httpClient: vi.fn() }));
vi.mock("./colleague-api", () => ({ listEmployeeCandidates: vi.fn() }));
const scope = {
  ownerId: "alice",
  workspaceId: "ws1",
  groupChatId: "g1",
  topicId: "main",
};
beforeEach(() => vi.resetAllMocks());
describe("群真实传输边界", () => {
  it("保留无 text 的正式内容与删除修订", async () => {
    const content = [{ type: "ui", id: "card", format: "fusion.ui/1", candidate: {} }];
    vi.mocked(httpClient).mockResolvedValue({ code: "ok", info: "", data: {
      groupChatId: "g1", topicId: "main", generation: "gen1", audienceRevision: 1, projectionScope: "alice", afterSeq: 0, coveredThrough: 2, committedSeq: 2,
      events: [{ messageId: "one", seq: 1, revision: 1, contentRevision: 1, senderId: "alice", source: "web", digest: "d1", content }, { messageId: "two", seq: 2, revision: 2, senderId: "alice", source: "web", digest: "d2", deleted: true }],
    } });
    const result = await groupChatApi.messages({ ...scope, generation: "gen1", afterSeq: 0, limit: 100 }, new AbortController().signal);
    expect(result.events[0]).toMatchObject({ text: "", contentRevision: 1, content });
    expect(result.events[1]).toMatchObject({ text: "", deleted: true });
  });
  it("作者元信息保留 Root 与专业员工身份，不加入消息摘要", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        groupChatId: "g1",
        topicId: "main",
        generation: "gen1",
        audienceRevision: 1,
        projectionScope: "alice",
        afterSeq: 0,
        coveredThrough: 0,
        committedSeq: 0,
        events: [],
        authors: {
          alice: { id: "alice", name: " 张三 ", kind: "human" },
          root: { id: "root", name: "FusionBot", kind: "agent", role: "root" },
          pro: {
            id: "pro",
            name: "开发工程师",
            kind: "agent",
            role: "professional",
          },
        },
      },
    });
    const result = await groupChatApi.messages(
      { ...scope, generation: "gen1", afterSeq: 0, limit: 100 },
      new AbortController().signal,
    );
    expect(result.authors?.alice.name).toBe("张三");
    expect(result.authors?.root.role).toBe("root");
    expect(result.authors?.pro.role).toBe("professional");
    expect(result.events).toEqual([]);
  });
  it("作者目录键与身份不一致时拒绝响应，避免错误归属", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        groupChatId: "g1",
        topicId: "main",
        generation: "gen1",
        audienceRevision: 1,
        projectionScope: "alice",
        afterSeq: 0,
        coveredThrough: 0,
        committedSeq: 0,
        events: [],
        authors: { alice: { id: "bob", name: "张三", kind: "human" } },
      },
    });
    await expect(
      groupChatApi.messages(
        { ...scope, generation: "gen1", afterSeq: 0, limit: 100 },
        new AbortController().signal,
      ),
    ).rejects.toThrow("chat.groupchatApi.groupAPIReturnedInvalidMessageAuthorship");
  });
  it("旧群身份返回合并目标后不读取旧群员工候选", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        groupChatId: "g1",
        topicId: "main",
        name: "旧群",
        ownerId: "alice",
        audienceRevision: 1,
        generation: "gen1",
        committedSeq: 5,
        projectionScope: "alice",
        canonicalGroupChatId: "canonical-group",
        canonicalTopicId: "main",
        membership: {
          userId: "alice",
          workspaceId: "ws1",
          read: false,
          write: false,
          historyFrom: 1,
        },
        members: [],
        topics: [{ topicId: "main", committedSeq: 5 }],
      },
    });
    const result = await groupChatApi.get(scope, new AbortController().signal);
    expect(result).toMatchObject({
      canonicalGroupChatId: "canonical-group",
      canonicalTopicId: "main",
    });
    expect(listEmployeeCandidates).not.toHaveBeenCalled();
  });
  it("不完整合并目标按无效响应处理，不能回退展示旧历史", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        groupChatId: "g1",
        topicId: "main",
        name: "旧群",
        ownerId: "alice",
        audienceRevision: 1,
        generation: "gen1",
        committedSeq: 5,
        projectionScope: "alice",
        canonicalGroupChatId: "canonical-group",
        membership: {
          userId: "alice",
          workspaceId: "ws1",
          read: true,
          write: true,
          historyFrom: 1,
        },
        members: [],
        topics: [{ topicId: "main", committedSeq: 5 }],
      },
    });
    await expect(
      groupChatApi.get(scope, new AbortController().signal),
    ).rejects.toThrow("chat.groupchatApi.theSwarmAPIReturnedAnIncompleteMerge");
  });
  it("只读投影不查询可调用员工目录，作者仍由消息页独立返回", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        groupChatId: "g1",
        topicId: "main",
        name: "群",
        ownerId: "alice",
        audienceRevision: 1,
        generation: "gen1",
        committedSeq: 0,
        projectionScope: "alice",
        membership: {
          userId: "alice",
          workspaceId: "ws1",
          read: true,
          write: true,
          historyFrom: 1,
        },
        members: [],
        topics: [{ topicId: "main", committedSeq: 0 }],
      },
    });
    const result = await groupChatApi.get(scope, new AbortController().signal);
    expect(listEmployeeCandidates).not.toHaveBeenCalled();
    expect(result.actors).toEqual([]);
    expect(httpClient).toHaveBeenCalledTimes(1);
  });
  it("成员命令携带群版本、完整权限和幂等键", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        groupChatId: "g1",
        topicId: "main",
        name: "群",
        ownerId: "alice",
        audienceRevision: 3,
        generation: "gen1",
        committedSeq: 2,
        projectionScope: "alice",
        membership: {
          userId: "alice",
          workspaceId: "ws1",
          read: true,
          write: true,
          historyFrom: 1,
        },
        members: [],
        topics: [{ topicId: "main", committedSeq: 2 }],
      },
    });
    const member = {
      userId: "bob",
      workspaceId: "ws2",
      read: true,
      write: false,
      historyFrom: 1,
    };
    const result = await groupChatApi.setMember({
      ...scope,
      expectedRevision: 2,
      member,
      idempotencyKey: "member-1",
    });
    const [url, init] = vi.mocked(httpClient).mock.calls[0];
    expect(url).toBe("/api/v1/group-chats/set-member");
    expect(JSON.parse(init.body as string)).toEqual({
      groupChatId: "g1",
      expectedRevision: 2,
      member,
    });
    expect(init.headers).toMatchObject({ "Idempotency-Key": "member-1" });
    expect(result.ownerId).toBe("alice");
    expect(result.topics).toEqual([{ topicId: "main", committedSeq: 2 }]);
  });
  it("修订命令只提交消息版本与真人正文，保留服务端消息身份", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        message: {
          messageId: "m1",
          seq: 4,
          revision: 2,
          senderId: "alice",
          source: "console",
          deleted: false,
          text: "更正",
          digest: "d2",
        },
        deliveryState: "not_required",
        replayed: false,
      },
    });
    const result = await groupChatApi.revise({
      ...scope,
      messageId: "m1",
      expectedRevision: 1,
      text: "更正",
      deleted: false,
      idempotencyKey: "rev-1",
    });
    const [url, init] = vi.mocked(httpClient).mock.calls[0];
    expect(url).toBe("/api/v1/group-chats/revise");
    expect(JSON.parse(init.body as string)).toEqual({
      groupChatId: "g1",
      topicId: "main",
      messageId: "m1",
      expectedRevision: 1,
      text: "更正",
      deleted: false,
    });
    expect(init.headers).toMatchObject({ "Idempotency-Key": "rev-1" });
    expect(result).toMatchObject({
      messageId: "m1",
      revision: 2,
      senderId: "alice",
    });
  });
  it("投递状态读取 Page 独立 map，不污染事件或快照摘要", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        groupChatId: "g1",
        topicId: "main",
        generation: "gen1",
        audienceRevision: 1,
        projectionScope: "alice",
        afterSeq: 0,
        coveredThrough: 0,
        committedSeq: 0,
        events: [],
        deliveryStates: { m1: "pending" },
      },
    });
    const result = await groupChatApi.messages(
      { ...scope, generation: "gen1", afterSeq: 0, limit: 100 },
      new AbortController().signal,
    );
    expect(result.deliveryStates).toEqual({ m1: "pending" });
    expect(result.events).toEqual([]);
  });
  it("定向发送精确员工 ID，目标不冒充气泡发言者，并保留服务端投递状态", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        message: {
          messageId: "m1",
          seq: 1,
          revision: 1,
          senderId: "alice",
          targetActorId: "employee-2",
          source: "console",
          deleted: false,
          text: "检查",
          digest: "d1",
        },
        deliveryState: "pending",
        replayed: false,
      },
    });
    const result = await groupChatApi.send({
      ...scope,
      text: "检查",
      actorId: "employee-2",
      idempotencyKey: "send-1",
    });
    const [url, init] = vi.mocked(httpClient).mock.calls[0];
    expect(url).toBe("/api/v1/group-chats/send");
    expect(JSON.parse(init.body as string)).toMatchObject({
      actorId: "employee-2",
      groupChatId: "g1",
    });
    expect(result.message.actorId).toBeUndefined();
    expect(result.message.targetActorId).toBe("employee-2");
    expect(result.deliveryState).toBe("pending");
  });
  it("执行只提交精确 message / snapshot / cutoff，waiting 不当成 admitted", async () => {
    vi.mocked(httpClient).mockRejectedValue(
      new ApiClientError(
        409,
        "groupchat.waiting_context",
        "Runner 尚未确认",
        null,
      ),
    );
    const result = await requestGroupExecution({
      ...scope,
      actorId: "employee-2",
      messageId: "m1",
      context: {
        ...scope,
        snapshotId: "s1",
        generation: "gen1",
        audienceRevision: 2,
        projectionScope: "alice",
        cutoffSeq: 8,
        historyFrom: 1,
        summaryThrough: 0,
        messages: [],
        digest: "digest",
      },
    });
    const [, init] = vi.mocked(httpClient).mock.calls[0];
    expect(JSON.parse(init.body as string)).toEqual({
      workspaceId: "ws1",
      groupChatId: "g1",
      topicId: "main",
      employeeId: "employee-2",
      messageId: "m1",
      snapshotId: "s1",
      cutoffSeq: 8,
    });
    expect(result.state).toBe("waiting_context");
    expect(result.reason).toBe("Runner 尚未确认");
    expect(result.error?.cause).toBeInstanceOf(ApiClientError);
    expect(formatTranslatedError((key, values) => translate("zh-CN", key, values), result.error)).toContain("冻结上下文");
    expect(formatTranslatedError((key, values) => translate("en", key, values), result.error)).toContain("frozen context");
    expect(formatTranslatedError((key, values) => translate("en", key, values), result.error)).not.toContain("Runner 尚未确认");
    expect(vi.mocked(httpClient)).toHaveBeenCalledTimes(1);
  });
  it("执行冻结原 Chat 配置及本人资料元数据，正文与目标身份保持独立", async () => {
    vi.mocked(httpClient).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        state: "admitted",
        executionId: "exec1",
        conversationId: "prepared-1",
        turnId: "turn1",
        snapshotId: "s1",
        cutoffSeq: 8,
      },
    });
    await requestGroupExecution({
      ...scope,
      actorId: "employee-2",
      messageId: "m1",
      context: {
        ...scope,
        snapshotId: "s1",
        generation: "gen1",
        audienceRevision: 2,
        projectionScope: "alice",
        cutoffSeq: 8,
        historyFrom: 1,
        summaryThrough: 0,
        messages: [],
        digest: "digest",
      },
      settings: {
        conversationId: "prepared-1",
        runtimeId: "codex",
        modelRef: { gatewayId: "gateway", model: "model-a" },
        actionMode: "smart_approval",
        workMode: "plan",
        skillReferences: [{ capabilityId: "skill1", releaseVersion: "1.2.0" }],
        workingRepository: "repositories/repo1",
        materials: ["inputs/brief.md"],
      },
    });
    const [, init] = vi.mocked(httpClient).mock.calls[0];
    const body = JSON.parse(init.body as string);
    expect(body).toMatchObject({
      employeeId: "employee-2",
      conversationId: "prepared-1",
      workMode: "plan",
      skillReferences: [{ capabilityId: "skill1", releaseVersion: "1.2.0" }],
      workingRepository: "repositories/repo1",
      materials: ["inputs/brief.md"],
    });
    expect(body).not.toHaveProperty("text");
    expect(body).not.toHaveProperty("skills");
    expect(body).not.toHaveProperty("actorId");
  });
  it("其他授权错误仍然拒绝，不能伪造执行成功", async () => {
    vi.mocked(httpClient).mockRejectedValue(
      new ApiClientError(403, "employee.not_owned", "不可调用", null),
    );
    await expect(
      requestGroupExecution({
        ...scope,
        actorId: "employee-foreign",
        messageId: "m1",
        context: {
          ...scope,
          snapshotId: "s1",
          generation: "gen1",
          audienceRevision: 2,
          projectionScope: "alice",
          cutoffSeq: 8,
          historyFrom: 1,
          summaryThrough: 0,
          messages: [],
          digest: "digest",
        },
      }),
    ).rejects.toMatchObject({ code: "employee.not_owned" });
  });
});
