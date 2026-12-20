import { LocalizedError } from "./i18n-errors";

export type Wire = Record<string, unknown>;
export function object(value: unknown): Wire {
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new LocalizedError("chat.colleagueApi.theEmployeeAPIReturnedAnInvalidObject");
  return value as Wire;
}
export function text(value: unknown, fallback = ""): string {
  if (value === undefined || value === null) return fallback;
  if (typeof value !== "string") throw new LocalizedError("chat.colleagueApi.theEmployeeAPITextFieldIsInvalid");
  return value;
}
export function number(value: unknown): number {
  if (typeof value !== "number" || !Number.isSafeInteger(value) || value < 0)
    throw new LocalizedError("chat.colleagueApi.theEmployeeAPIVersionPaginationFieldIs");
  return value;
}
export function list(value: unknown): unknown[] {
  if (value === null || value === undefined) return [];
  if (!Array.isArray(value)) throw new LocalizedError("chat.colleagueApi.employeeAPIListFieldIsInvalid");
  return value;
}
export function strings(value: unknown): string[] {
  return list(value).map((item) => text(item));
}
export const commandOptions = (key: string) => ({
  headers: { "Idempotency-Key": key },
});
