// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { chatQueryKey, parseExecutionEnvironment } from "./execution-environment";
import { cancelChatTurn, cleanChatContext, deleteChatConversation, getChatConversation, listChatConversations, listChatSessionFiles, renameChatConversation, updateQueuedChatMessage } from "./http-api";
import { createChatProject } from "../api/chat-projects";
afterEach(()=>{window.history.replaceState({},"","/");vi.unstubAllGlobals();});
it("相同会话ID在不同环境中使用不同缓存",()=>{
 expect(chatQueryKey("w","c","cloud")).not.toEqual(chatQueryKey("w","c","machine:a"));
 expect(chatQueryKey("w","c","machine:b")).not.toEqual(chatQueryKey("w","c","machine:a"));
 expect(parseExecutionEnvironment(null)).toEqual({kind:"cloud"});
});
it("项目和文件从当前本机环境发送，平台Assistant明确留在云端",async()=>{
 window.history.replaceState({},"","/w/w/chat?environment=machine:machine-a");
 const fetcher=vi.fn().mockImplementation(async()=>new Response(JSON.stringify({code:"ok",info:"",data:[],total:0}),{headers:{"Content-Type":"application/json"}}));
 vi.stubGlobal("fetch",fetcher);
 await getChatConversation("w","c");
 await listChatSessionFiles("w","c","inputs");
 await createChatProject({workspaceId:"w",name:"托管项目"});
 for(const [,init] of fetcher.mock.calls) expect(new Headers(init.headers).get("X-Fusion-Machine-ID")).toBe("machine-a");
 await listChatConversations("w","assistant_chat");
 expect(new Headers(fetcher.mock.lastCall?.[1].headers).get("X-Fusion-Machine-ID")).toBeNull();
 await getChatConversation("w","assistant",{kind:"cloud"});
 expect(new Headers(fetcher.mock.lastCall?.[1].headers).get("X-Fusion-Machine-ID")).toBeNull();
});
it("assistant 的变更请求明确传 cloud 时不会继承页面机器 header", async () => {
 window.history.replaceState({}, "", "/w/w/chat?environment=machine:machine-a");
 const fetcher=vi.fn().mockImplementation(async()=>new Response(JSON.stringify({code:"ok",info:"",data:{}}),{headers:{"Content-Type":"application/json"}}));
 vi.stubGlobal("fetch",fetcher);
 const cloud={kind:"cloud"} as const;
 await renameChatConversation("w","assistant","标题",cloud);
 await deleteChatConversation("w","assistant",cloud);
 await cancelChatTurn("w","assistant","turn",1,cloud);
 await updateQueuedChatMessage("w","assistant","turn","排队内容",1,cloud);
 await cleanChatContext("w","assistant","clean",cloud);
 for(const [,init] of fetcher.mock.calls) expect(new Headers(init.headers).get("X-Fusion-Machine-ID")).toBeNull();
});
