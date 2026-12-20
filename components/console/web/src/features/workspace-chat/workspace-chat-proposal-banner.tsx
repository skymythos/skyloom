import { lazy, Suspense } from "react";
import { visibleEmployeeActionProposals } from "../../components/employee/employee-action-proposals";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { assistantTurnContext } from "../../lib/assistant-message-context";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type {
  ChatActionProposal,
  ChatConversationDetail,
  SandboxRuntimeCatalog,
} from "../../lib/types";
import { DevelopmentEnvironmentActionForm } from "./development-environment-action-form";

const AssetPublishConfirmation = lazy(() =>
  import("../../components/chat-asset-publish-confirmation").then((module) => ({
    default: module.AssetPublishConfirmation,
  })),
);
const EmployeeActionForm = lazy(() =>
  import("../../components/chat-employee-action-form").then((module) => ({
    default: module.EmployeeActionForm,
  })),
);

export type WorkspaceChatProposalBannerProps = {
  proposals: ChatActionProposal[];
  conversationData?: ChatConversationDetail;
  workspaceId: string;
  mutationEnvironment?: ExecutionEnvironment;
  runtime?: SandboxRuntimeCatalog;
  deciding: boolean;
  decisionErrorId?: string;
  onDecide: (proposal: ChatActionProposal, decision: "approve" | "reject") => void;
  onRefreshConversation: () => void;
  onDevelopmentEnvironmentCompleted: () => void;
};

export function WorkspaceChatProposalBanner({
  proposals,
  conversationData,
  workspaceId,
  mutationEnvironment,
  runtime,
  deciding,
  decisionErrorId,
  onDecide,
  onRefreshConversation,
  onDevelopmentEnvironmentCompleted,
}: WorkspaceChatProposalBannerProps) {
  const { t } = useI18n();
  const bannerProposals = visibleEmployeeActionProposals(
    proposals,
    (turnId) => assistantTurnContext(conversationData, turnId)?.page?.view.employeeDraftId,
  ).filter(
    (proposal) =>
      proposal.kind !== "task.create" &&
      proposal.kind !== "resource.create" &&
      proposal.kind !== "skybot_schedule.upsert",
  );
  if (!bannerProposals.length) return null;

  return (
    <div
      className="mx-auto mb-2 grid w-[calc(100%_-_32px)] max-w-192 shrink-0 gap-2 @min-[640px]/mainchat:w-[calc(100%_-_64px)]"
      aria-label={t("chat.workspaceChatPage.actionToBeConfirmed")}
    >
      {bannerProposals.map((proposal) =>
        proposal.kind === "development_environment.create" ? (
          <DevelopmentEnvironmentActionForm
            key={proposal.id}
            proposal={proposal}
            workspaceId={workspaceId}
            executionEnvironment={mutationEnvironment}
            runtime={runtime}
            onReject={() => onDecide(proposal, "reject")}
            rejecting={deciding}
            onCompleted={onDevelopmentEnvironmentCompleted}
          />
        ) : proposal.kind === "employee.create" ? (
          <Suspense fallback={null} key={proposal.id}>
            <EmployeeActionForm
              proposal={proposal}
              sourceDraftId={assistantTurnContext(conversationData, proposal.turnId)?.page?.view.employeeDraftId}
              workspaceId={workspaceId}
              executionEnvironment={mutationEnvironment}
              onReject={() => onDecide(proposal, "reject")}
              rejecting={deciding}
              onCompleted={onRefreshConversation}
            />
          </Suspense>
        ) : proposal.kind === "asset.publish" ? (
          <Suspense fallback={null} key={proposal.id}>
            <AssetPublishConfirmation
              proposal={proposal}
              deciding={deciding}
              failed={decisionErrorId === proposal.id}
              onApprove={() => onDecide(proposal, "approve")}
              onReject={() => onDecide(proposal, "reject")}
              onRefresh={onRefreshConversation}
            />
          </Suspense>
        ) : (
          <section
            className="flex gap-3 rounded-xl border border-border bg-surface-subtle px-3.5 py-3 flex-row items-center"
            key={proposal.id}
          >
            <strong className="text-sm">{proposal.summary}</strong>
            <small className="mr-auto text-2xs text-muted-foreground">
              {proposal.status === "rejected"
                ? t("chat.workspaceChatPage.rejected")
                : t("chat.workspaceChatPage.theOldProposalCannotBeExecutedDirectly")}
            </small>
            {proposal.status === "pending" && (
              <Button
                variant="outline"
                size="sm"
                type="button"
                disabled={deciding}
                onClick={() => onDecide(proposal, "reject")}
              >
                {t("chat.workspaceChatPage.reject")}
              </Button>
            )}
          </section>
        ),
      )}
    </div>
  );
}
