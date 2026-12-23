import { clsx, type ClassValue } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";
import { formatDateTime, type ConsoleLocale } from "./i18n";

/** 让 tailwind-merge 认识 styles.css 中新增的字号令牌，按字号而不是颜色合并。 */
const twMerge = extendTailwindMerge({ extend: { theme: { text: ["2xs", "3xs"] } } });

export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(1)} KB`;
}

export function formatTime(value: string, locale: ConsoleLocale = "zh-CN"): string {
  return formatDateTime(locale, value, {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}
