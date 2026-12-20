import { worknodeAgentMessages } from "./worknode-agent";
import { catalogFinalMessages } from "./catalog-final";
import { catalogLabelMessages } from "./catalog-labels";
import { catalogShellMessages } from "./catalog-shell";
import { catalogPairedMessages } from "./catalog-paired";
import { catalogSentenceMessages } from "./catalog-sentences";
import { catalogExtraMessages } from "./catalog-extra";
import { catalog01Messages } from "./catalog-01";
import { catalog02Messages } from "./catalog-02";
import { catalog03Messages } from "./catalog-03";
import { catalog04Messages } from "./catalog-04";
import { catalog05Messages } from "./catalog-05";
import { catalog06Messages } from "./catalog-06";
import { catalog07Messages } from "./catalog-07";
import { catalog08Messages } from "./catalog-08";
import { catalog09Messages } from "./catalog-09";
import { catalog10Messages } from "./catalog-10";
import { catalog11Messages } from "./catalog-11";
import { catalog12Messages } from "./catalog-12";
import { catalog13Messages } from "./catalog-13";
import { catalog14Messages } from "./catalog-14";
import { catalog15Messages } from "./catalog-15";
import { catalog16Messages } from "./catalog-16";
import { sessionPreparationMessages } from "./session-preparation";
import { feedbackMessages } from "./feedback";
import { fusionAgentsCommonMessages } from "./fusion-agents-common";
import { fusionAgentsFeedbackMessages } from "./fusion-agents-feedback";
import { fusionAgentsMergeMessages } from "./fusion-agents-merge";
import { fusionAgentsFlowsMessages } from "./fusion-agents-flows";
import { fusionAgentsRunsMessages } from "./fusion-agents-runs";
import { fusionAgentsStepsMessages } from "./fusion-agents-steps";
import { fusionAgentsEnvironmentsMessages } from "./fusion-agents-environments";
import { gitConnectionMessages } from "./git-connections";
import { taskPrerequisiteMessages } from "./task-prerequisites";
import { taskWorkspaceMessages } from "./task-workspace";
import { productNavigationMessages } from "./product-navigation";
import { formationFlowMessages } from "./formation-flow";
import type { MessageCatalog } from "../i18n-types";

export const catalogMessages = {
  ...sessionPreparationMessages,
  ...worknodeAgentMessages,
  ...formationFlowMessages,
  ...productNavigationMessages,
  ...feedbackMessages,
  ...fusionAgentsCommonMessages,
  ...fusionAgentsFeedbackMessages,
  ...fusionAgentsMergeMessages,
  ...fusionAgentsFlowsMessages,
  ...fusionAgentsRunsMessages,
  ...fusionAgentsStepsMessages,
  ...fusionAgentsEnvironmentsMessages,
  ...catalogFinalMessages,
  ...catalogLabelMessages,
  ...catalogShellMessages,
  ...catalogPairedMessages,
  ...catalogSentenceMessages,
  ...catalogExtraMessages,
  ...catalog01Messages,
  ...catalog02Messages,
  ...catalog03Messages,
  ...catalog04Messages,
  ...catalog05Messages,
  ...catalog06Messages,
  ...catalog07Messages,
  ...catalog08Messages,
  ...catalog09Messages,
  ...catalog10Messages,
  ...catalog11Messages,
  ...catalog12Messages,
  ...catalog13Messages,
  ...catalog14Messages,
  ...catalog15Messages,
  ...catalog16Messages,
  ...gitConnectionMessages,
  ...taskPrerequisiteMessages,
  ...taskWorkspaceMessages,
} as const satisfies MessageCatalog;
