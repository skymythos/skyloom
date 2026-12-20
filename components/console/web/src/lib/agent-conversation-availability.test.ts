import {describe,it,expect} from "vitest";
import {agentConversationAvailability, isChatConversationNotFound} from "./agent-conversation-availability";
describe("AgentBot 存储可用性",()=>{
 it("仅明确的不存在终止恢复，不把网络、权限和仓库错误当作会话不存在",()=>{
   expect(isChatConversationNotFound({code:"chat.not_found"})).toBe(true);
   expect(agentConversationAvailability({code:"chat.not_found"})?.title).toBe("会话不存在");
   for (const error of [null, new Error("offline"), {status:404}, {code:"chat.forbidden"}, {code:"chat.session_repository_not_found"}]) expect(isChatConversationNotFound(error)).toBe(false);
 });
 it("开发机离线与空会话区分",()=>{expect(agentConversationAvailability({code:"chat.agent_server_unavailable"})?.title).toBe("云电脑暂不可用");expect(agentConversationAvailability({code:"chat.agent_server_unavailable"})?.description).toContain("云电脑");});
 it("保留其他错误的语义",()=>{expect(agentConversationAvailability({code:"chat.forbidden"})).toBeUndefined();expect(agentConversationAvailability(null)).toBeUndefined();});
});
