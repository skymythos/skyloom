import { workflowStaticMessages } from "./workflow-static";
import { workflowPolishMessages } from "./workflow-polish";
import { workflowDetailMessages } from "./workflow-detail";
import { workflowInterfaceMessages } from "./workflow-interface";
import { workflowPart0 } from "./workflow-base";
import { workflowPart1 } from "./workflow-1";
import { workflowPart2 } from "./workflow-2";
import { workflowPart3 } from "./workflow-3";
import { workflowPart4 } from "./workflow-4";
import { workflowPart5 } from "./workflow-5";
import { workflowPart6 } from "./workflow-6";

export const workflowMessages = {
  ...workflowStaticMessages,
  ...workflowPolishMessages,
  ...workflowDetailMessages,
  ...workflowInterfaceMessages,
  ...workflowPart0,
  ...workflowPart1,
  ...workflowPart2,
  ...workflowPart3,
  ...workflowPart4,
  ...workflowPart5,
  ...workflowPart6,
} as const;
