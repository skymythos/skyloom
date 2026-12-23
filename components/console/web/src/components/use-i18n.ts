import { useCallback, useMemo } from "react";
import { formatDateTime, formatNumber, localeFor, translate, type MessageKey, type MessageValues } from "../lib/i18n";
import { useConsolePreferences } from "./console-preferences";
import { formatConsoleError } from "../lib/i18n-errors";

export function useI18n() {
  const { language } = useConsolePreferences();
  const t = useCallback((key: MessageKey, values?: MessageValues) => translate(language, key, values), [language]);
  return useMemo(() => ({
    language,
    locale: localeFor(language),
    t,
    formatDateTime: (value: string | number | Date, options?: Intl.DateTimeFormatOptions) => formatDateTime(language, value, options),
    formatNumber: (value: number, options?: Intl.NumberFormatOptions) => formatNumber(language, value, options),
    formatError: (error: unknown, fallbackKey?: MessageKey) => formatConsoleError(language, error, fallbackKey),
  }), [language, t]);
}
