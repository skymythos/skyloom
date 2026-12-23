import { useState } from "react";
import { AlertCircle, Check, Copy } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { copyTextOrThrow } from "../../lib/clipboard";
import { TraceIdButton } from "../../components/trace-id-button";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { ExpiryDatePicker, expiryPayload, type ExpiryValue } from "../../components/ui/expiry-date-picker";
import { Input } from "../../components/ui/input";
import { SaveButton } from "../../components/ui/save-button";
import { useI18n } from "../../components/use-i18n";
import { formatTranslatedError } from "../../lib/i18n-errors";
import {
  openApiKeysQueryKeys,
  rebindOpenApiKeyOwner,
  revokeOpenApiKey,
  rotateOpenApiKey,
  type OpenApiKey,
  type OpenApiKeyCreated,
} from "../../lib/openapi-keys-api";
import { useSettingsMutation } from "../../lib/settings-mutation";

export function CreatedSecretDialog({
  created,
  onClose,
}: {
  created: OpenApiKeyCreated | null;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);

  const copySecret = async () => {
    if (!created) return;
    try {
      await copyTextOrThrow(created.token);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };

  return (
    <Dialog
      open={created !== null}
      title={t("openApiKeys.secretDialogTitle")}
      onClose={onClose}
      closeDisabled={false}
      footer={(
        <Button type="button" onClick={() => { setCopied(false); onClose(); }}>
          {t("openApiKeys.secretDone")}
        </Button>
      )}
    >
      <div className="space-y-4">
        <div role="alert" className="flex gap-2 rounded-lg border border-warning bg-warning-soft p-3 text-xs leading-5 text-foreground">
          <AlertCircle className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
          <span>{t("openApiKeys.secretDialogWarning")}</span>
        </div>
        <div className="space-y-1.5">
          <label htmlFor="created-openapi-secret" className="block text-xs font-medium text-foreground">
            {t("openApiKeys.secretField")}
          </label>
          <div className="flex items-center gap-2">
            <Input
              id="created-openapi-secret"
              readOnly
              value={created?.token ?? ""}
              aria-label={t("openApiKeys.secretField")}
              className="font-mono text-xs"
            />
            <Button type="button" variant="outline" size="sm" onClick={() => void copySecret()}>
              {copied ? <Check className="size-3.5" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
              {copied ? t("openApiKeys.secretCopied") : t("openApiKeys.secretCopy")}
            </Button>
          </div>
        </div>
      </div>
    </Dialog>
  );
}

export function RotateKeyDialog({
  keyItem,
  onClose,
  onRotated,
}: {
  keyItem: OpenApiKey | null;
  onClose: () => void;
  onRotated: (created: OpenApiKeyCreated) => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [expiry, setExpiry] = useState<ExpiryValue>({ mode: "keep" });
  const mutation = useSettingsMutation({
    meta: { feedback: { success: false, error: "inline" } },
    mutationFn: async () => {
      if (!keyItem) throw new Error("Missing key");
      return rotateOpenApiKey({
        workspaceId: keyItem.workspaceId,
        keyId: keyItem.id,
        expectedRevision: keyItem.revision,
        ...expiryPayload(expiry),
      });
    },
    onSuccess: async (created) => {
      if (keyItem) {
        await client.invalidateQueries({ queryKey: openApiKeysQueryKeys.all(keyItem.workspaceId) });
      }
      onClose();
      onRotated(created);
    },
  });

  return (
    <Dialog
      open={keyItem !== null}
      title={t("openApiKeys.rotateTitle")}
      onClose={() => { mutation.reset(); onClose(); }}
      busy={mutation.isPending}
      footer={(
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" disabled={mutation.isPending} onClick={() => { mutation.reset(); onClose(); }}>
            {t("openApiKeys.cancel")}
          </Button>
          <SaveButton type="button" pending={mutation.isPending} onClick={() => mutation.mutate()}>
            {t("openApiKeys.rotateConfirm")}
          </SaveButton>
        </div>
      )}
    >
      <div className="space-y-4">
        <p className="text-xs leading-5 text-muted-foreground">{t("openApiKeys.rotateBody")}</p>
        <div className="space-y-1.5">
          <span className="block text-xs font-medium text-foreground">{t("openApiKeys.fieldExpiry")}</span>
          <ExpiryDatePicker allowKeep value={expiry} onChange={setExpiry} />
        </div>
        {mutation.isError && (
          <div role="alert" className="flex gap-2 text-xs text-destructive">
            <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <span>{formatTranslatedError(t, mutation.error)}<TraceIdButton error={mutation.error} inline /></span>
          </div>
        )}
      </div>
    </Dialog>
  );
}

export function RevokeKeyDialog({
  keyItem,
  onClose,
}: {
  keyItem: OpenApiKey | null;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const mutation = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: async () => {
      if (!keyItem) throw new Error("Missing key");
      return revokeOpenApiKey({
        workspaceId: keyItem.workspaceId,
        keyId: keyItem.id,
        expectedRevision: keyItem.revision,
      });
    },
    onSuccess: async () => {
      if (keyItem) {
        await client.invalidateQueries({ queryKey: openApiKeysQueryKeys.all(keyItem.workspaceId) });
      }
      onClose();
    },
  });

  return (
    <Dialog
      open={keyItem !== null}
      tone="danger"
      title={t("openApiKeys.revokeTitle", { name: keyItem?.name ?? "" })}
      onClose={() => { mutation.reset(); onClose(); }}
      busy={mutation.isPending}
      footer={(
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" data-dialog-cancel="" disabled={mutation.isPending} onClick={() => { mutation.reset(); onClose(); }}>
            {t("openApiKeys.cancel")}
          </Button>
          <Button type="button" variant="destructive" disabled={mutation.isPending} onClick={() => mutation.mutate()}>
            {t("openApiKeys.revokeConfirm")}
          </Button>
        </div>
      )}
    >
      <div className="space-y-3">
        <p className="text-xs leading-5 text-muted-foreground">{t("openApiKeys.revokeBody")}</p>
        {mutation.isError && (
          <div role="alert" className="flex gap-2 text-xs text-destructive">
            <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <span>{formatTranslatedError(t, mutation.error)}<TraceIdButton error={mutation.error} inline /></span>
          </div>
        )}
      </div>
    </Dialog>
  );
}

export function RebindOwnerDialog({
  keyItem,
  actorName,
  onClose,
}: {
  keyItem: OpenApiKey | null;
  actorName: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const mutation = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: async () => {
      if (!keyItem) throw new Error("Missing key");
      return rebindOpenApiKeyOwner({
        workspaceId: keyItem.workspaceId,
        keyId: keyItem.id,
        expectedRevision: keyItem.revision,
      });
    },
    onSuccess: async () => {
      if (keyItem) {
        await client.invalidateQueries({ queryKey: openApiKeysQueryKeys.all(keyItem.workspaceId) });
      }
      onClose();
    },
  });

  return (
    <Dialog
      open={keyItem !== null}
      title={t("openApiKeys.rebindTitle")}
      onClose={() => { mutation.reset(); onClose(); }}
      busy={mutation.isPending}
      footer={(
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" disabled={mutation.isPending} onClick={() => { mutation.reset(); onClose(); }}>
            {t("openApiKeys.cancel")}
          </Button>
          <SaveButton type="button" pending={mutation.isPending} onClick={() => mutation.mutate()}>
            {t("openApiKeys.rebindConfirm")}
          </SaveButton>
        </div>
      )}
    >
      <div className="space-y-3">
        <p className="text-xs leading-5 text-muted-foreground">{t("openApiKeys.rebindBody", { name: actorName })}</p>
        {mutation.isError && (
          <div role="alert" className="flex gap-2 text-xs text-destructive">
            <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <span>{formatTranslatedError(t, mutation.error)}<TraceIdButton error={mutation.error} inline /></span>
          </div>
        )}
      </div>
    </Dialog>
  );
}
