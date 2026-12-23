import { accountMaaSGet, accountMaaSRetry, platformMaaSGet, platformMaaSSelect } from "../api/generated/maas-integration/maas-integration";
import { createRequestId } from "./request-id";

export type MaaSPlatformStatus = Awaited<ReturnType<typeof platformMaaSGet>>["data"];
export type MaaSAccountStatus = Awaited<ReturnType<typeof accountMaaSGet>>["data"];
export const maasPlatformKey = (userId: string) => ["maas", "platform", userId] as const;
export const maasAccountKey = (userId: string) => ["maas", "account", userId] as const;

export const getMaaSPlatformStatus = async (signal?: AbortSignal) => (await platformMaaSGet({ signal })).data;
export const getMaaSAccountStatus = async (signal?: AbortSignal) => (await accountMaaSGet({ signal })).data;
export const selectBuiltinMaaS = async (expectedRevision: number) => (await platformMaaSSelect({ expectedRevision }, { headers: { "Idempotency-Key": createRequestId() } })).data;
export const retryMaaSAccount = async () => (await accountMaaSRetry({ headers: { "Idempotency-Key": createRequestId() } })).data;
