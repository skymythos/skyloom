import { useQueryClient } from "@tanstack/react-query";
import { useSettingsMutation } from "../lib/settings-mutation";
import { saveAccountProfile } from "../lib/http-api";
import type { AccountProfile } from "../lib/types";
import { useConsolePreferences } from "./console-preferences";
import { prepareLocale } from "../lib/i18n";

/** 切换界面语言并保存到账号资料；保存失败时回滚到上一个语言。 */
export function useSaveAccountLanguage(error: "inline" | "toast" = "toast") {
  const queryClient = useQueryClient();
  const { setLanguage } = useConsolePreferences();
  return useSettingsMutation({
    meta: { feedback: { error } },
    mutationKey: ["account", "profile", "language"],
    scope: { id: "account-profile" },
    mutationFn: (next: AccountProfile["language"]) => {
      const current = queryClient.getQueryData<AccountProfile>(["account", "profile"]);
      if (!current) throw new Error("account profile is unavailable");
      return saveAccountProfile({ profile: { ...current, language: next }, expectedRevision: current.revision, expectedUserRevision: current.userRevision });
    },
    onMutate: async (next) => {
      await prepareLocale(next);
      const previous = queryClient.getQueryData<AccountProfile>(["account", "profile"]);
      if (previous) queryClient.setQueryData<AccountProfile>(["account", "profile"], { ...previous, language: next });
      setLanguage(next);
      return { previous };
    },
    onError: (_error, _next, context) => {
      if (!context?.previous) return;
      const previous = context.previous;
      queryClient.setQueryData<AccountProfile>(["account", "profile"], (current) =>
        current && current.userId === previous.userId ? { ...current, language: previous.language } : current,
      );
      setLanguage(previous.language);
    },
    onSuccess: (saved) => { queryClient.setQueryData(["account", "profile"], saved); setLanguage(saved.language); },
  });
}
