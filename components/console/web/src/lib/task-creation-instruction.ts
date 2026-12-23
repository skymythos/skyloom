import type { Translator } from "./i18n";
import type { TaskCreationKind } from "./task-creation-assistant";

export function taskCreationInstruction(kind: TaskCreationKind, snapshot: unknown, t: Translator): string {
  if (kind === "automation") {
    return [t("taskCreation.automationProtocol"), JSON.stringify(snapshot)].join("\n\n");
  }
  return [t("taskCreation.instruction", { resource: taskCreationResource(kind) }),
    t("taskCreation.protocol"), JSON.stringify(snapshot)].join("\n\n");
}

export const taskCreationResource = (kind: TaskCreationKind) => ({ flow: "Task Flow", worknode: "Task Node", automation: "Automation" })[kind];
