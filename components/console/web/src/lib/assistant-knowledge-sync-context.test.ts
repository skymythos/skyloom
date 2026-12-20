import { describe, expect, it } from "vitest";
import { resolveAssistantPageContext } from "./assistant-page-context";
import { translate } from "./i18n";

describe("知识库同步助手只读上下文", () => {
  it.each([
    ["", "list", {}],
    ["/new", "new", {}],
    ["/tasks/sync-1", "detail", { syncTaskId: "sync-1" }],
    ["/tasks/sync-1/edit", "edit", { syncTaskId: "sync-1" }],
  ])("%s 显式说明任务配置和来源授权的权限边界", (suffix, page, view) => {
    const context = resolveAssistantPageContext(`/w/ws/knowledge/sync${suffix}`);
    expect(context.pageId).toBe(`knowledge.sync.${page}`);
    expect(context.feature).toBe("knowledge");
    expect(context.resources).toEqual([]);
    expect(context.view).toEqual(view);
    expect(context.help.join(" ")).toContain("助手仅提供只读说明");
    expect(context.help.join(" ")).toContain("不自动保存、运行、暂停、删除任务或导入文档");
    expect(context.help.join(" ")).toContain("当前工作区管理员");
    expect(context.help.join(" ")).toContain("平台管理员");
    expect(context.help.join(" ")).toContain("不代办授权");
    expect(context.links.map(link => link.path)).toEqual(["/w/ws/knowledge/sync", "/w/ws/knowledge"]);
  });

  it("仅保留实际列表筛选，不携带正文、授权和来源配置", () => {
    const context = resolveAssistantPageContext("/w/ws/knowledge/sync", "?source=github_wiki&state=failed&knowledgeBaseId=kb-1&q=private-search&token=secret&authorizationId=auth-1&connectorId=git-1&url=https://private.invalid&content=private-body");
    expect(context.view).toEqual({ source: "github_wiki", state: "failed", knowledgeBaseId: "kb-1" });
    expect(context.resources).toEqual([]);
    expect(JSON.stringify(context)).not.toMatch(/private-search|secret|auth-1|git-1|private.invalid|private-body/);
    expect(resolveAssistantPageContext("/w/ws/knowledge/sync", "?source=invalid&state=invalid&knowledgeBaseId=%3Cscript%3E").view).toEqual({});
  });

  it("详情仅保留已知页签和路径身份，配置页不接收 URL 草稿或授权意图", () => {
    const search = "?tab=history&taskId=other-task&authorizationId=auth-1&source=feishu&connectorId=enterprise-feishu&content=draft-body&token=secret";
    expect(resolveAssistantPageContext("/w/ws/knowledge/sync/tasks/sync-1", search).view).toEqual({ syncTaskId: "sync-1", tab: "history" });
    expect(resolveAssistantPageContext("/w/ws/knowledge/sync/new", search).view).toEqual({});
    expect(resolveAssistantPageContext("/w/ws/knowledge/sync/tasks/sync-1/edit", search).view).toEqual({ syncTaskId: "sync-1" });
    expect(resolveAssistantPageContext("/w/ws/knowledge/sync/tasks/%3Cscript%3E", "?tab=unknown").view).toEqual({});
    expect(resolveAssistantPageContext("/w/ws/knowledge/sync/tasks/new").view).toEqual({});
  });

  it("英文语义同样明确只读权限，不泄漏中文或消息键", () => {
    const context = resolveAssistantPageContext("/w/ws/knowledge/sync/tasks/sync-1/edit", "", (key, values) => translate("en", key, values));
    expect(context.title).toBe("Edit sync task");
    expect(context.help.join(" ")).toContain("read-only guidance");
    expect(context.help.join(" ")).toContain("does not authorize sources");
    expect(context.help.join(" ")).not.toMatch(/[\u4e00-\u9fff]|assistant\.routes/);
  });
});
