import { EmployeeManagedAgents } from "../components/employee/managed-agent/related-agents";
import { fusionAgentsNavigation } from "../components/fusion-agents/navigation";
import { PlatformResourceManagedAgent } from "../components/platform-resource-managed-agent";
import type { ConsoleEditionPlugin } from "./types";

const EE_ONLY_CONTEXT_NAV_ITEMS = new Set([
  "group-sandboxes",
  "observe-collection",
  "knowledge-sync",
  "knowledge-quality",
  "team-cost",
  "workspace-roles",
  "platform-roles",
]);

export const ceEdition: ConsoleEditionPlugin = {
  id: "ce",
  capabilities: {
    autopilot: true,
    zeroPlaintextGateway: false,
    groupCollaboration: false,
    deepObservability: false,
    knowledgeGovernance: false,
    teamCostGovernance: false,
    employeeAutonomousTraining: false,
    customRbac: false,
  },
  isPrimaryDestinationVisible: () => true,
  isContextNavItemVisible: (id) => !EE_ONLY_CONTEXT_NAV_ITEMS.has(id),
  autopilotNavigation: (t) => fusionAgentsNavigation(t),
  workspaceRoutes: () => null,
  knowledgeRoutes: () => null,
  renderGroupChat: () => null,
  renderEmployeeAssetTraining: () => null,
  renderEmployeeManagedAgents: (props) => <EmployeeManagedAgents {...props} />,
  renderPlatformManagedAgentForm: (props) => <PlatformResourceManagedAgent {...props} />,
  renderManagedAgentGroupBindings: () => null,
  renderManagedSessionTrace: ({ fallback }) => fallback(),
  renderKnowledgeQualityPanel: () => null,
  renderKnowledgeSyncCapabilityControl: () => null,
  renderPlatformRolesSettings: () => null,
  renderWorkspaceRolesSettings: () => null,
  renderMemberRolesCell: () => null,
  renderInvitationRolesField: () => null,
  preloadRoutes: [],
};
