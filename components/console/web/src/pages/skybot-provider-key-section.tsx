import { useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState } from "react";
import { ApiClientError } from "../api/errors";
import { PageFormField } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { AlertDialog } from "../components/ui/alert-dialog";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import {
  deepSeekPersonalModel, personalModelKeyQuery, personalModelWriteKey, writePersonalModelKey,
  type PersonalModelKey, type useSkybotPersonalModelKeys,
} from "../lib/skybot-personal-models";

type KeyQuery = ReturnType<typeof useSkybotPersonalModelKeys>;
const provider = deepSeekPersonalModel;
const [gateway] = provider.keys;

export function SkybotProviderKeySection({ userId, query }: { userId: string; query: KeyQuery }) {
  const { t } = useI18n();
  const credential = query.data?.find(item => item.gatewayId === gateway);
  if (!query.isSuccess || !credential) {
    return <div className="space-y-2 text-xs">
      <p role={query.isError ? "alert" : "status"}>{t(query.isPending ? "common.loading" : "connectors.skybot.keyUnavailable")}</p>
      {!query.isPending && <Button size="sm" variant="outline" onClick={() => void query.refetch()}>{t("common.retry")}</Button>}
    </div>;
  }
  return <ProviderKeyForm userId={userId} credential={credential} />;
}

function ProviderKeyForm({ userId, credential }: { userId: string; credential: PersonalModelKey }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const keyId = useId();
  const input = useRef<HTMLInputElement>(null);
  const [secret, setSecret] = useState("");
  const [revoking, setRevoking] = useState(false);
  const mutation = useSettingsMutation({
    mutationKey: personalModelWriteKey(userId),
    meta: { feedback: { error: "inline" } },
    mutationFn: (action: "save" | "revoke") => writePersonalModelKey(gateway, credential.revision, action === "save" ? secret.trim() : undefined),
    onSuccess: value => {
      setSecret("");
      setRevoking(false);
      client.setQueryData<PersonalModelKey[]>(personalModelKeyQuery(userId), current => current?.map(key => key.gatewayId === value.gatewayId ? value : key));
      void client.invalidateQueries({ queryKey: personalModelKeyQuery(userId) });
      void client.invalidateQueries({ predicate: ({ queryKey: key }) =>
        key[0] === "chat-configuration" && key[2] === userId
        || key[0] === "models" && key[1] === "available" && key[3] === "personal_task" && key[4] === userId,
      });
    },
    onError: error => {
      if (error instanceof ApiClientError && error.status === 409) void client.invalidateQueries({ queryKey: personalModelKeyQuery(userId) });
    },
  });
  const error = mutation.isError && !revoking && <p role="alert" className="text-xs text-destructive">{t("connectors.personal.writeFailed")}</p>;
  return <form method="post" action="/api/v1/skybot/personal-model-keys/set" className="grid gap-3 text-xs"
    onSubmit={event => { event.preventDefault(); if (secret.trim() && !mutation.isPending) mutation.mutate("save"); }}>
    <PageFormField label={t("connectors.skybot.apiKey")} htmlFor={keyId}
      aside={<Button asChild variant="link" size="inline"><a href={provider.keySite} target="_blank" rel="noreferrer">{t("connectors.skybot.officialKeySite", { name: provider.name })}</a></Button>}>
      <Input id={keyId} ref={input} name="apiKey" type="password" autoComplete="new-password" spellCheck={false}
        required maxLength={16384} value={secret} aria-describedby={keyId + "-help"} disabled={mutation.isPending}
        onChange={event => { setSecret(event.target.value); if (mutation.isError) mutation.reset(); }} />
    </PageFormField>
    <p id={keyId + "-help"} className="text-muted-foreground">{t("connectors.skybot.keyUsage")}</p>
    {error}
    <div className="flex flex-wrap items-center gap-2">
      <SaveButton size="sm" pending={mutation.isPending && mutation.variables === "save"} disabled={revoking || mutation.isPending}>
        {t(credential.configured ? "connectors.skybot.updateKey" : "connectors.skybot.saveKey")}
      </SaveButton>
      {(credential.configured || credential.needsReauthorization) && <Button type="button" variant="outline" size="sm" disabled={mutation.isPending}
        onClick={() => { mutation.reset(); setRevoking(true); }}>{t("connectors.skybot.removeKey")}</Button>}
    </div>
    <AlertDialog open={revoking} title={t("connectors.skybot.removeKey")} description={t("connectors.skybot.removeKeyHelp")}
      fallbackFocusRef={input} busy={mutation.isPending} cancelLabel={t("common.cancel")} actionLabel={t("connectors.skybot.removeKey")}
      onCancel={() => setRevoking(false)} onAction={() => mutation.mutate("revoke")}>
      {mutation.isError && <p role="alert" className="text-xs text-destructive">{t("connectors.personal.writeFailed")}</p>}
    </AlertDialog>
  </form>;
}
