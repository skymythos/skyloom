import { useId } from "react";
import { formatTranslatedError } from "../lib/i18n-errors";
import type { createManagedKnowledgeBase } from "../lib/http-api";
import { PageFormField } from "./product/page";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { SaveButton } from "./ui/save-button";
import { SelectControl } from "./ui/select";
import { Textarea } from "./ui/textarea";
import { useI18n } from "./use-i18n";

export type KnowledgeBaseCreateScope = Parameters<
  typeof createManagedKnowledgeBase
>[0]["scope"];

export function KnowledgeBaseCreateDialog({
  open,
  scope,
  name,
  description,
  pending,
  error,
  onScope,
  onName,
  onDescription,
  onSubmit,
  onClose,
}: {
  open: boolean;
  scope: KnowledgeBaseCreateScope;
  name: string;
  description: string;
  pending: boolean;
  error: unknown;
  onScope: (value: KnowledgeBaseCreateScope) => void;
  onName: (value: string) => void;
  onDescription: (value: string) => void;
  onSubmit: () => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const formId = useId();
  const nameId = useId();
  const summaryId = useId();
  return (
    <Dialog
      open={open}
      title={t("knowledge.create")}
      initialFocusSelector='[data-knowledge-base-name]'
      closeDisabled={pending}
      busy={pending}
      onClose={onClose}
      footer={
        <>
          <Button
            variant="outline"
            type="button"
            disabled={pending}
            onClick={onClose}
          >
            {t("knowledge.cancel")}
          </Button>
          <SaveButton
            form={formId}
            type="submit"
            pending={pending}
            pendingLabel={t("knowledge.creating")}
            disabled={!name.trim()}
          >
            {t("knowledge.createAction")}
          </SaveButton>
        </>
      }
    >
      <form
        id={formId}
        className="grid gap-4"
        onSubmit={(event) => {
          event.preventDefault();
          if (name.trim() && !pending) onSubmit();
        }}
      >
        <PageFormField htmlFor={nameId} label={t("knowledge.name")}>
          <Input
            id={nameId}
            data-knowledge-base-name
            aria-label={t("knowledge.knowledgePage.knowledgeBaseName")}
            value={name}
            disabled={pending}
            onChange={(event) => onName(event.target.value)}
            placeholder={t("knowledge.namePlaceholder")}
          />
        </PageFormField>
        <PageFormField htmlFor={summaryId} label={t("knowledge.summary")}>
          <Textarea
            id={summaryId}
            value={description}
            disabled={pending}
            onChange={(event) => onDescription(event.target.value)}
            placeholder={t("knowledge.summaryPlaceholder")}
          />
        </PageFormField>
        <PageFormField label={t("knowledge.visibility")}>
          <SelectControl
            ariaLabel={t("knowledge.visibility")}
            placeholder={t("knowledge.selectVisibility")}
            value={scope}
            disabled={pending}
            options={[
              { value: "workspace", label: t("knowledge.scopeWorkspace") },
              { value: "public", label: t("knowledge.scopePublic") },
            ]}
            onChange={(value) => {
              if (value === "workspace" || value === "public") onScope(value);
            }}
          />
        </PageFormField>
        {Boolean(error) && (
          <p className="text-xs text-destructive" role="alert">
            {t("knowledge.createFailed", {
              detail: formatTranslatedError(
                t,
                error,
                "knowledge.knowledgePage.unknownError",
              ),
            })}
          </p>
        )}
      </form>
    </Dialog>
  );
}
