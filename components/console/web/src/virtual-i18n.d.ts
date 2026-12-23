declare module "virtual:console-i18n" {
  export const keyIndex: Readonly<Record<string, number>>;
  export const defaultCatalog: readonly import("./lib/i18n-types").MessageTemplate[] | null;
  export function loadLocaleCatalog(locale: import("./lib/i18n-types").ConsoleLocale): Promise<readonly import("./lib/i18n-types").MessageTemplate[]>;
}
declare module "virtual:console-boot-catalog" {
  export const bootMessages: Record<"zh-CN" | "en", { loading: string; failed: string; retry: string }>;
}
declare module "virtual:console-test-locales" {
  export const testCatalogs: Record<import("./lib/i18n-types").ConsoleLocale, readonly import("./lib/i18n-types").MessageTemplate[]>;
}

declare global {
  var __FUSION_LOCALE_FETCH__: Partial<Record<import("./lib/i18n-types").ConsoleLocale, Promise<Response>>> | undefined;
}
