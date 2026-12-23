import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { configureDeveloperAgentCLIProfile } from "../../lib/http-api";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { useI18n } from "../../components/use-i18n";
import type { DeveloperAgentCLIProfile, LLMGateway } from "../../lib/types";
import {
  cliProfileDraft,
  cliProfileDraftDirty,
  prepareCLIProfileSave,
  refreshCLIProfileDrafts,
  type CLIProfileDraft,
  type CLIProfileSaveBatch,
} from "./gateway-model-helpers";

export function useDeveloperCLIProfilesController({
  profiles,
  gateways,
  ownerId,
  bindScope,
}: {
  profiles: DeveloperAgentCLIProfile[] | undefined;
  gateways: LLMGateway[] | undefined;
  ownerId: string | undefined;
  bindScope: () => () => void;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const [cliDrafts, setCLIDrafts] = useState<Record<string, CLIProfileDraft>>({});
  const [cliErrors, setCLIErrors] = useState<Record<string, unknown>>({});
  const cliSaveInFlight = useRef(false);
  const [cliSavedProfiles, setCLISavedProfiles] = useState<Record<string, boolean>>({});

  useEffect(() => {
    if (!profiles) return;
    setCLIDrafts((current) => refreshCLIProfileDrafts(current, profiles));
  }, [profiles]);

  const acceptSavedCLIProfile = (profile: DeveloperAgentCLIProfile) => {
    queryClient.setQueryData<DeveloperAgentCLIProfile[]>(["admin", "developer-agent-cli-profiles"], (values) => {
      const currentProfiles = values ?? [];
      return currentProfiles.some((value) => value.cliId === profile.cliId)
        ? currentProfiles.map((value) => (value.cliId === profile.cliId ? profile : value))
        : [...currentProfiles, profile];
    });
    setCLIDrafts((values) => ({ ...values, [profile.cliId]: cliProfileDraft(profile) }));
    setCLISavedProfiles((values) => ({ ...values, [profile.cliId]: true }));
  };

  const mutation = useSettingsMutation({
    meta: { feedback: { error: "inline", success: (result: { failed: boolean }) => (result.failed ? undefined : t("feedback.settingsSaved")) } },
    mutationFn: async ({ inputs, guard }: CLIProfileSaveBatch) => {
      let failed = false;
      try {
        for (const input of inputs) {
          guard();
          const outcome = await configureDeveloperAgentCLIProfile(input).then(
            (profile) => ({ profile }),
            (error: unknown) => ({ error }),
          );
          guard();
          if ("error" in outcome) {
            failed = true;
            setCLIErrors((values) => ({ ...values, [input.cliId]: outcome.error }));
          } else {
            acceptSavedCLIProfile(outcome.profile);
          }
        }
        return { failed };
      } finally {
        cliSaveInFlight.current = false;
      }
    },
  });

  const saveCLIProfiles = () => {
    if (cliSaveInFlight.current) return;
    const { inputs, errors } = prepareCLIProfileSave(cliDrafts, gateways ?? []);
    setCLIErrors(errors);
    if (Object.keys(errors).length || !inputs.length) return;
    const scopeGuard = bindScope();
    const guard = () => {
      scopeGuard();
      if (queryClient.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== ownerId) throw new Error("onboarding_scope_changed");
    };
    guard();
    cliSaveInFlight.current = true;
    mutation.mutate({ inputs, guard });
  };

  const editCLIProfile = (cliId: string, change: Partial<Pick<CLIProfileDraft, "modelKey" | "enabled">>) => {
    if (cliSaveInFlight.current) return;
    setCLIDrafts((values) => ({ ...values, [cliId]: { ...values[cliId], ...change } }));
    setCLISavedProfiles((values) => ({ ...values, [cliId]: false }));
    setCLIErrors((values) => {
      const next = { ...values };
      delete next[cliId];
      return next;
    });
  };

  return {
    cliDrafts,
    cliErrors,
    cliSavedProfiles,
    cliProfilesDraftDirty: Object.values(cliDrafts).some(cliProfileDraftDirty),
    savePending: mutation.isPending,
    saveCLIProfiles,
    editCLIProfile,
  };
}
