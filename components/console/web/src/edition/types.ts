import type { ComponentType, ReactElement, ReactNode } from "react";
import type { AutopilotSession } from "../api/generated/models";
import type { ContextNavigationGroup } from "../components/product-shell";
import type { Translator } from "../lib/i18n";
import type { PlatformResourceFormProps } from "../lib/platform-resource-draft";
import type { PreloadableLazyComponent } from "../lib/route-loading";

export type FusionEditionId = "ce" | "ee";

import type { AssignedRoleSummary } from "../lib/types";

export interface MemberRolesCellSlotProps {
  scope?: "workspace" | "platform";
  workspaceId: string;
  userId: string;
  displayName: string;
  roles?: AssignedRoleSummary[];
  fallbackLabel: string;
  canAssign: boolean;
  onUpdated: () => Promise<void>;
}

export interface InvitationRolesFieldSlotProps {
  workspaceId: string;
  value: string[];
  disabled?: boolean;
  onChange: (nextRoleIds: string[]) => void;
}

export interface EditionCapabilities {
  autopilot: boolean;
  zeroPlaintextGateway: boolean;
  groupCollaboration: boolean;
  deepObservability: boolean;
  knowledgeGovernance: boolean;
  teamCostGovernance: boolean;
  employeeAutonomousTraining: boolean;
  customRbac: boolean;
}

export interface EditionPreloadEntry {
  pattern: string;
  targets: (search: string) => PreloadableLazyComponent<ComponentType<any>>[];
}

export interface EmployeeAssetTrainingSlotProps {
  assetId: string;
  scope: { ownerId: string; workspaceId: string };
}

export interface EmployeeManagedAgentsSlotProps {
  workspaceId: string;
  employeeId: string;
  active: boolean;
}

export interface ManagedAgentGroupBindingsSlotProps {
  workspaceId: string;
  agentId: string;
}

export interface ManagedSessionTraceSlotProps {
  workspaceId: string;
  session: AutopilotSession;
  fallback: (runHref?: string) => ReactElement;
}

export interface KnowledgeQualityPanelSlotProps {
  workspaceId: string;
  knowledgeBaseId: string;
}

export interface KnowledgeSyncCapabilitySlotProps {
  workspaceId: string;
  connectorId: string;
  userId: string;
}

export interface ConsoleEditionPlugin {
  id: FusionEditionId;
  capabilities: EditionCapabilities;
  isPrimaryDestinationVisible: (id: string) => boolean;
  isContextNavItemVisible: (id: string) => boolean;
  autopilotNavigation: (t: Translator) => ContextNavigationGroup[];
  workspaceRoutes: () => ReactNode;
  knowledgeRoutes: () => ReactNode;
  renderGroupChat: () => ReactElement | null;
  renderEmployeeAssetTraining: (props: EmployeeAssetTrainingSlotProps) => ReactElement | null;
  renderEmployeeManagedAgents: (props: EmployeeManagedAgentsSlotProps) => ReactElement | null;
  renderPlatformManagedAgentForm: (props: PlatformResourceFormProps) => ReactElement | null;
  renderManagedAgentGroupBindings: (props: ManagedAgentGroupBindingsSlotProps) => ReactElement | null;
  renderManagedSessionTrace: (props: ManagedSessionTraceSlotProps) => ReactElement;
  renderKnowledgeQualityPanel: (props: KnowledgeQualityPanelSlotProps) => ReactElement | null;
  renderKnowledgeSyncCapabilityControl: (props: KnowledgeSyncCapabilitySlotProps) => ReactElement | null;
  renderPlatformRolesSettings: (props: { workspaceId: string }) => ReactElement | null;
  renderWorkspaceRolesSettings: (props: { workspaceId: string }) => ReactElement | null;
  renderMemberRolesCell: (props: MemberRolesCellSlotProps) => ReactElement | null;
  renderInvitationRolesField: (props: InvitationRolesFieldSlotProps) => ReactElement | null;
  preloadRoutes: EditionPreloadEntry[];
}
