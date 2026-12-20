import type { AvailableChatTeamMember, ChatTeamTemplateID } from "../lib/chat-team-templates";

export interface ChatTeamSelection { templateId: ChatTeamTemplateID; members: AvailableChatTeamMember[] }
