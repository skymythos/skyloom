// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { controlTaskQueue, sendTaskComposer, readTaskComposer, readNativeConfiguration, controlChatQueue } from "./http-api";
afterEach(()=>vi.unstubAllGlobals());
it("本机配置只提交项目与 CLI，沿用已选择的机器路由",async()=>{
 const fetchMock=vi.fn().mockResolvedValue({ok:true,json:async()=>({code:"ok",data:{}})});vi.stubGlobal("fetch",fetchMock);
 await readNativeConfiguration({workspaceId:"ws",projectId:"project",runtimeId:"claude"},{kind:"machine",machineId:"machine-a"});
 const [url,request]=fetchMock.mock.calls[0];
 expect(url).toContain("/api/v1/chat/configuration");
 expect(JSON.parse(request.body)).toEqual({workspaceId:"ws",projectId:"project",runtimeId:"claude"});
 expect(JSON.stringify(request)).toContain("machine-a");
});
it("统一聊天框的公开请求符合生成的 OpenAPI 合同并保留 scope 与 CAS",async()=>{
 const fetchMock=vi.fn().mockResolvedValue({ok:true,json:async()=>({code:"ok",data:{items:[]}})});vi.stubGlobal("fetch",fetchMock);
 await controlTaskQueue({workspaceId:"ws",taskId:"task",workNodeId:"code",expectedSessionId:"s1",expectedCurrentSessionId:"s1",expectedAttempt:2,expectedQueueRevision:3,expectedRevision:1,turnId:"queued",action:"begin_edit"});
 await sendTaskComposer({workspaceId:"ws",taskId:"task",workNodeId:"code",sessionId:"s1",messageId:"id",message:"text",composer:{thinking:{configId:"native",value:"high"},documents:[{name:"doc.md",text:"snapshot"}]}});
 await readTaskComposer({workspaceId:"ws",taskId:"task",workNodeId:"code",sessionId:"s1",kind:"configuration",gatewayId:"g",model:"coding"});
 await readNativeConfiguration({workspaceId:"ws",runtimeId:"pi",conversationId:"chat",modelRef:{gatewayId:"g",model:"coding"}},{kind:"cloud"});
 await controlChatQueue({workspaceId:"ws",conversationId:"chat",action:"pause",expectedQueueRevision:2},{kind:"cloud"});
 expect(fetchMock.mock.calls.map(([url])=>url.split("?")[0])).toEqual(["/api/v1/session/queue/control","/api/v1/session/composer/send","/api/v1/session/composer","/api/v1/chat/configuration","/api/v1/chat/queue/control"]);
 expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toMatchObject({expectedAttempt:2,expectedQueueRevision:3,expectedCurrentSessionId:"s1"});
 expect(JSON.parse(fetchMock.mock.calls[1][1].body).composer.documents).toEqual([{name:"doc.md",text:"snapshot"}]);
});
