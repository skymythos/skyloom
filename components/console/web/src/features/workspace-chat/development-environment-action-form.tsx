import { useEffect, useState } from "react";
import { ArrowRight } from "lucide-react";
import { Link } from "react-router-dom";
import { useConsoleStateMutation as useMutation } from "../../components/console-state-provider";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { SelectControl } from "../../components/ui/select";
import { useI18n } from "../../components/use-i18n";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import {
  completeChatActionForm,
  createDevelopmentEnvironment,
} from "../../lib/http-api";
import type { ChatActionProposal, SandboxRuntimeCatalog } from "../../lib/types";
import { proposalPayloadString } from "./workspace-chat-helpers";

export type DevelopmentEnvironmentActionFormProps = {
  proposal: ChatActionProposal;
  workspaceId: string;
  executionEnvironment?: ExecutionEnvironment;
  runtime?: SandboxRuntimeCatalog;
  onReject: () => void;
  rejecting: boolean;
  onCompleted: () => void;
};

export function DevelopmentEnvironmentActionForm({
  proposal,
  workspaceId,
  executionEnvironment,
  runtime,
  onReject,
  rejecting,
  onCompleted,
}: DevelopmentEnvironmentActionFormProps) {
  const { t } = useI18n();
  const [name, setName] = useState(proposalPayloadString(proposal, "name"));
  const [size, setSize] = useState(proposalPayloadString(proposal, "size"));
  const [imageTemplateId, setImageTemplateId] = useState(
    proposalPayloadString(proposal, "imageTemplateId"),
  );
  const submit = useMutation({
    mutationFn: async () => {
      const environment = await createDevelopmentEnvironment({
        actionId: proposal.id,
        name: name.trim(),
        size,
        imageTemplateId,
        idleTimeoutMinutes: 60,
      });
      return completeChatActionForm(
        workspaceId,
        proposal.id,
        proposal.revision,
        `action-form:${proposal.id}:receipt`,
        {
          resourceKind: "development_environment",
          resourceId: environment.id,
          link: `/w/${workspaceId}/development-environments`,
        },
        ...(executionEnvironment ? [executionEnvironment] : []),
      );
    },
    onSuccess: onCompleted,
  });

  useEffect(() => {
    if (!runtime) return;
    setSize((current) => current || runtime.development.defaultSizeId);
    setImageTemplateId(
      (current) => current || runtime.development.defaultImageId,
    );
  }, [runtime]);

  if (proposal.status === "applied") {
    return (
      <section className="grid gap-3.5 rounded-2xl border border-success bg-success-soft p-4">
        <header className="flex items-start justify-between gap-4">
          <div className="grid gap-1">
            <strong className="text-sm">{proposal.summary}</strong>
            <small className="text-2xs leading-[17px] text-muted-foreground">
              {t("chat.workspaceChatPage.operationCompletedAndConfirmedByControlPlane")}
            </small>
          </div>
        </header>
        <div className="flex justify-between gap-3 text-xs text-success flex-row items-center">
          <span>{t("chat.workspaceChatPage.developmentMachine_fbe7e2", { value1: proposal.result?.resourceId ?? "" })}</span>
          <Button asChild size="sm">
            <Link
              to={
                proposal.result?.link ||
                `/w/${workspaceId}/development-environments`
              }
            >
              {t("chat.workspaceChatPage.viewDevelopmentMachine")}<ArrowRight size={12} />
            </Link>
          </Button>
        </div>
      </section>
    );
  }
  if (proposal.status === "rejected") {
    return (
      <section className="grid gap-3.5 rounded-2xl border border-border bg-surface-subtle p-4">
        <header className="flex items-start justify-between gap-4">
          <div className="grid gap-1">
            <strong className="text-sm">{proposal.summary}</strong>
            <small className="text-2xs leading-[17px] text-muted-foreground">
              {t("chat.workspaceChatPage.rejectedThePlatformCreationInterfaceWasNot")}
            </small>
          </div>
        </header>
      </section>
    );
  }
  const canSubmit = Boolean(
    name.trim() &&
    size &&
    imageTemplateId &&
    runtime,
  );
  return (
    <section className="grid gap-3.5 rounded-2xl border border-border bg-surface-subtle p-4">
      <header className="flex items-start justify-between gap-4">
        <div className="grid gap-1">
          <strong className="text-sm">{proposal.summary}</strong>
          <small className="text-2xs leading-[17px] text-muted-foreground">
            {t("chat.workspaceChatPage.aiOnlyGeneratesTheRequestFormAfter")}
          </small>
        </div>
        <span className="shrink-0 rounded-full bg-warning-soft px-2 py-0.5 text-3xs text-warning">
          {t("chat.workspaceChatPage.toBeConfirmed")}
        </span>
      </header>
      <div className="grid gap-2.5 grid-cols-2">
        <label className="grid gap-1.5 text-2xs text-muted-foreground">
          {t("chat.workspaceChatPage.name")}
          <Input
            aria-label={t("chat.workspaceChatPage.developmentMachineName")}
            value={name}
            maxLength={63}
            onChange={(event) => setName(event.target.value)}
          />
        </label>
        <label className="grid gap-1.5 text-2xs text-muted-foreground">
          {t("chat.workspaceChatPage.specifications")}
          <SelectControl
            ariaLabel={t("chat.workspaceChatPage.developmentMachineSpecifications")}
            value={size}
            placeholder={t("chat.workspaceChatPage.pleaseSelect")}
            options={(runtime?.development.sizes ?? []).map((item) => ({
              value: item.id,
              label: item.name,
            }))}
            triggerClassName="w-full"
            onChange={setSize}
          />
        </label>
        <label className="grid gap-1.5 text-2xs text-muted-foreground">
          {t("chat.workspaceChatPage.mirror")}
          <SelectControl
            ariaLabel={t("chat.workspaceChatPage.developmentMachineImage")}
            value={imageTemplateId}
            placeholder={t("chat.workspaceChatPage.pleaseSelect")}
            options={(runtime?.development.images ?? []).map((item) => ({
              value: item.id,
              label: `${item.name} · ${item.operatingSystem}`,
            }))}
            triggerClassName="w-full"
            onChange={setImageTemplateId}
          />
        </label>
      </div>
      {submit.isError && (
        <p
          className="m-0 rounded-lg bg-destructive-soft px-2.5 py-2 text-2xs text-destructive"
          role="alert"
        >
          {t("chat.workspaceChatPage.creationOrReceiptConfirmationFailedSafeTo")}
        </p>
      )}
      <footer className="flex justify-end gap-2">
        <Button
          variant="outline"
          size="sm"
          type="button"
          disabled={rejecting || submit.isPending}
          onClick={onReject}
        >
          {t("chat.workspaceChatPage.reject")}
        </Button>
        <Button
          size="sm"
          type="button"
          disabled={!canSubmit || rejecting || submit.isPending}
          onClick={() => submit.mutate()}
        >
          {submit.isPending ? t("chat.workspaceChatPage.creating_f5fd26") : t("chat.workspaceChatPage.confirmAndCreateDevelopmentMachine")}
        </Button>
      </footer>
    </section>
  );
}
