import { llmGatewayKeyManagementGet, llmGatewayKeyManagementSave, llmGatewayKeyManagementVerify } from "../api/generated/platform-config/platform-config";
import type { GatewayKeyManagementProvider, GatewayKeyManagementRequest, GatewayKeyManagementStatus } from "../api/generated/models";
import { createRequestId } from "./request-id";

export type KeyManagementProvider = GatewayKeyManagementProvider;
export type KeyManagementStatus = GatewayKeyManagementStatus;
export type KeyManagementInput = GatewayKeyManagementRequest;

const commandHeaders = () => ({ headers: { "Idempotency-Key": createRequestId() } });

export const getKeyManagement = async (gatewayId: string, signal?: AbortSignal) => (await llmGatewayKeyManagementGet({ gatewayId }, { signal })).data;
export const verifyKeyManagement = async (input: KeyManagementInput) => (await llmGatewayKeyManagementVerify(input, commandHeaders())).data;
export const saveKeyManagement = async (input: KeyManagementInput) => (await llmGatewayKeyManagementSave(input, commandHeaders())).data;
