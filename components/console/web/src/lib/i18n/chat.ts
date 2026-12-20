import { chatInterfaceMessages } from "./chat-interface";
import { chatReferenceMessages } from "./chat-reference";
import { chatMessages1 } from "./chat-01";
import { chatMessages2 } from "./chat-02";
import { chatMessages3 } from "./chat-03";
import { chatMessages4 } from "./chat-04";
import { chatMessages5 } from "./chat-05";
import { chatMessages6 } from "./chat-06";
import { chatMessages7 } from "./chat-07";
import { chatMessages8 } from "./chat-08";
import { chatMessages9 } from "./chat-09";
import { chatMessages10 } from "./chat-10";
import { chatMessages11 } from "./chat-11";
import { chatMessages12 } from "./chat-12";
import { chatMessages13 } from "./chat-13";
import { chatMessages14 } from "./chat-14";
import { chatMessages15 } from "./chat-15";
import { chatMessages16 } from "./chat-16";
import { chatComposerMessages } from "./chat-composer";
import { chatProjectNavigationMessages } from "./chat-project-navigation";
import { projectThreadsMessages } from "./project-threads";
import { chatThreadWorkspaceMessages } from "./chat-thread-workspace";

export const chatMessages = {
  ...chatReferenceMessages,
  ...projectThreadsMessages,
  ...chatThreadWorkspaceMessages,
  ...chatProjectNavigationMessages,
  ...chatComposerMessages,
  ...chatInterfaceMessages,
  ...chatMessages1,
  ...chatMessages2,
  ...chatMessages3,
  ...chatMessages4,
  ...chatMessages5,
  ...chatMessages6,
  ...chatMessages7,
  ...chatMessages8,
  ...chatMessages9,
  ...chatMessages10,
  ...chatMessages11,
  ...chatMessages12,
  ...chatMessages13,
  ...chatMessages14,
  ...chatMessages15,
  ...chatMessages16,
} as const;
