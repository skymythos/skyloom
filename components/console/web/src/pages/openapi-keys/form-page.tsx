import { useEffect, useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertCircle } from "lucide-react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { PageColumn, PageFormField, PageFormGrid, PageFrame, PageHeader, PageSection, PageState } from "../../components/product/page";
import { TraceIdButton } from "../../components/trace-id-button";
import { Button } from "../../components/ui/button";
import { ExpiryDatePicker, expiryPayload, type ExpiryValue } from "../../components/ui/expiry-date-picker";
import { Input } from "../../components/ui/input";
import { SaveButton } from "../../components/ui/save-button";
import { useI18n } from "../../components/use-i18n";
import { useCurrentIdentity } from "../../lib/auth-api";
import { formatTranslatedError } from "../../lib/i18n-errors";
import {
  createOpenApiKey,
  getOpenApiKey,
  getOpenApiKeyScopeCatalog,
  openApiKeyDetailHref,
  openApiKeysHref,
  openApiKeysQueryKeys,
  updateOpenApiKey,
  type OpenApiKeyCreated,
  type OpenApiKeyScope,
} from "../../lib/openapi-keys-api";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { canManageWorkspaceSettings } from "../../lib/workspace-settings-api";
import { CreatedSecretDialog } from "./dialogs";
import { buildInitialDraftGrants, draftGrantsToPayload, findFirstInvalidScope, ScopeWorkbench, type ScopeDraftMap } from "./scope-workbench";

export function OpenApiKeyFormPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const client = useQueryClient();
  const { workspaceId = "", keyId = "" } = useParams();
  const [searchParams] = useSearchParams();
  const isEdit = Boolean(keyId);

  const identity = useCurrentIdentity();
  const isAdmin = canManageWorkspaceSettings(identity.data, workspaceId);

  const catalogQuery = useQuery({
    queryKey: openApiKeysQueryKeys.catalog(workspaceId),
    queryFn: () => getOpenApiKeyScopeCatalog(workspaceId),
    enabled: Boolean(workspaceId && isAdmin),
    retry: false,
  });
  const keyQuery = useQuery({
    queryKey: openApiKeysQueryKeys.detail(workspaceId, keyId),
    queryFn: () => getOpenApiKey(workspaceId, keyId),
    enabled: Boolean(workspaceId && keyId && isEdit && isAdmin),
    retry: false,
  });

  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [expiry, setExpiry] = useState<ExpiryValue>({ mode: "preset", days: 90 });
  const [draft, setDraft] = useState<ScopeDraftMap>({});
  const [activeScope, setActiveScope] = useState<OpenApiKeyScope>("automation:runs:create");
  const [initialized, setInitialized] = useState(false);
  const [validationError, setValidationError] = useState<string | null>(null);
  const [createdKey, setCreatedKey] = useState<OpenApiKeyCreated | null>(null);

  const scopeParam = searchParams.get("scope") ?? undefined;
  const resourceTypeParam = searchParams.get("resourceType") ?? undefined;
  const resourceIdParam = searchParams.get("resourceId") ?? undefined;

  useEffect(() => {
    if (initialized || !catalogQuery.data) return;
    if (isEdit && !keyQuery.data) return;
    const items = catalogQuery.data.scopes;
    if (isEdit && keyQuery.data) {
      setName(keyQuery.data.name);
      setDescription(keyQuery.data.description ?? "");
      setDraft(buildInitialDraftGrants(items, keyQuery.data.grants));
      const firstGranted = keyQuery.data.grants[0]?.scope ?? items[0]?.scope;
      if (firstGranted) setActiveScope(firstGranted);
    } else {
      setDraft(buildInitialDraftGrants(items, undefined, {
        scope: scopeParam,
        resourceType: resourceTypeParam,
        resourceId: resourceIdParam,
      }));
      const targetScope = items.find((item) => item.scope === scopeParam)?.scope ?? items[0]?.scope;
      if (targetScope) setActiveScope(targetScope);
    }
    setInitialized(true);
  }, [catalogQuery.data, initialized, isEdit, keyQuery.data, resourceIdParam, resourceTypeParam, scopeParam]);

  const mutation = useSettingsMutation({
    meta: { feedback: { error: "inline", success: isEdit ? "openApiKeys.saveUpdate" : false } },
    mutationFn: async () => {
      const items = catalogQuery.data?.scopes ?? [];
      const grants = draftGrantsToPayload(items, draft);
      if (isEdit && keyQuery.data) {
        const updated = await updateOpenApiKey({
          workspaceId,
          keyId: keyQuery.data.id,
          expectedRevision: keyQuery.data.revision,
          name: name.trim(),
          description: description.trim() || undefined,
          grants,
        });
        return { kind: "updated" as const, key: updated };
      }
      const created = await createOpenApiKey({
        workspaceId,
        name: name.trim(),
        description: description.trim() || undefined,
        ...expiryPayload(expiry),
        grants,
      });
      return { kind: "created" as const, created };
    },
    onSuccess: async (result) => {
      await client.invalidateQueries({ queryKey: openApiKeysQueryKeys.all(workspaceId) });
      if (result.kind === "created") {
        setCreatedKey(result.created);
      } else {
        navigate(openApiKeyDetailHref(workspaceId, result.key.id));
      }
    },
  });

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    setValidationError(null);
    if (!name.trim()) {
      setValidationError(t("openApiKeys.validationNameRequired"));
      return;
    }
    const items = catalogQuery.data?.scopes ?? [];
    const grants = draftGrantsToPayload(items, draft);
    if (grants.length === 0) {
      setValidationError(t("openApiKeys.validationNoGrant"));
      return;
    }
    const invalidScope = findFirstInvalidScope(items, draft);
    if (invalidScope) {
      setActiveScope(invalidScope.scope);
      setValidationError(t("openApiKeys.validationEmptyTarget", { scope: invalidScope.label }));
      return;
    }
    mutation.mutate();
  };

  const loading = identity.isLoading || catalogQuery.isLoading || (isEdit && keyQuery.isLoading);
  const loadError = identity.error ?? catalogQuery.error ?? (isEdit ? keyQuery.error : null);

  return (
    <PageFrame>
      <PageColumn variant="settings" className="gap-5">
        <PageHeader
          back={{
            label: isEdit ? t("openApiKeys.backDetail") : t("openApiKeys.back"),
            to: isEdit ? openApiKeyDetailHref(workspaceId, keyId) : openApiKeysHref(workspaceId),
          }}
          title={t(isEdit ? "openApiKeys.editTitle" : "openApiKeys.createTitle")}
          description={t(isEdit ? "openApiKeys.editDescription" : "openApiKeys.createDescription")}
        />

        {identity.data && !isAdmin ? (
          <PageState kind="error" title={t("workspaceSettings.denied")} />
        ) : loading ? (
          <PageState kind="loading" title={t("common.loading")} />
        ) : loadError || !catalogQuery.data ? (
          <PageState
            kind="error"
            title={t("feedback.loadFailed.title")}
            action={<Button type="button" variant="outline" onClick={() => { void catalogQuery.refetch(); void keyQuery.refetch(); }}>{t("common.retry")}</Button>}
          />
        ) : (
          <form onSubmit={handleSubmit} className="space-y-6">
            <PageSection title={t("openApiKeys.basicSection")}>
              <PageFormGrid>
                <PageFormField label={t("openApiKeys.fieldName")} htmlFor="openapi-key-name">
                  <Input
                    id="openapi-key-name"
                    maxLength={100}
                    value={name}
                    onChange={(event) => setName(event.target.value)}
                    placeholder={t("openApiKeys.fieldNamePlaceholder")}
                  />
                </PageFormField>
                {!isEdit && (
                  <PageFormField label={t("openApiKeys.fieldExpiry")} htmlFor="openapi-key-expiry">
                    <ExpiryDatePicker id="openapi-key-expiry" value={expiry} onChange={setExpiry} />
                  </PageFormField>
                )}
              </PageFormGrid>
              <PageFormField label={t("openApiKeys.fieldDescription")} htmlFor="openapi-key-description" className="mt-4">
                <Input
                  id="openapi-key-description"
                  maxLength={500}
                  value={description}
                  onChange={(event) => setDescription(event.target.value)}
                  placeholder={t("openApiKeys.fieldDescriptionPlaceholder")}
                />
              </PageFormField>
            </PageSection>

            <PageSection title={t("openApiKeys.scopeSection")} description={t("openApiKeys.scopeSectionDesc")}>
              {validationError && (
                <div role="alert" className="mb-3 flex gap-2 rounded-lg border border-destructive bg-destructive-soft p-3 text-xs text-destructive">
                  <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                  <span>{validationError}</span>
                </div>
              )}
              <ScopeWorkbench
                items={catalogQuery.data.scopes}
                draft={draft}
                activeScope={activeScope}
                onActiveScopeChange={setActiveScope}
                onDraftChange={(next) => { setDraft(next); setValidationError(null); }}
                disabled={mutation.isPending}
              />
            </PageSection>

            {mutation.isError && (
              <div role="alert" className="flex gap-2 rounded-lg border border-destructive bg-destructive-soft p-3 text-xs text-destructive">
                <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                <span>{formatTranslatedError(t, mutation.error)}<TraceIdButton error={mutation.error} inline /></span>
              </div>
            )}

            <div className="flex justify-end gap-2">
              <Button asChild variant="ghost" disabled={mutation.isPending}>
                <Link to={isEdit ? openApiKeyDetailHref(workspaceId, keyId) : openApiKeysHref(workspaceId)}>
                  {t("openApiKeys.cancel")}
                </Link>
              </Button>
              <SaveButton pending={mutation.isPending}>
                {t(isEdit ? "openApiKeys.saveUpdate" : "openApiKeys.saveCreate")}
              </SaveButton>
            </div>
          </form>
        )}
      </PageColumn>

      <CreatedSecretDialog
        created={createdKey}
        onClose={() => {
          const targetId = createdKey?.key.id;
          setCreatedKey(null);
          if (targetId) {
            navigate(openApiKeyDetailHref(workspaceId, targetId));
          }
        }}
      />
    </PageFrame>
  );
}
