import {
  coworkDashboard,
  coworkDefinitionList,
  coworkEventsDeliveryList,
  coworkEventsDeliveryRetry,
  coworkRunList,
} from "./generated/cowork/cowork";
import type {
  CoworkDashboard,
  CoworkDashboardPeriod,
  CoworkRun,
} from "./generated/models";
import { createRequestId } from "../lib/request-id";

export type { CoworkDashboard, CoworkRun };

export const listCoworkDefinitions = async (workspaceId: string) =>
  (await coworkDefinitionList({ workspaceId })).data ?? [];

export const listCoworkRuns = async (workspaceId: string) =>
  (await coworkRunList({ workspaceId })).data ?? [];

export const getCoworkDashboard = async (workspaceId: string, period: string) =>
  (await coworkDashboard({ workspaceId, period: period as CoworkDashboardPeriod })).data;

export const listCoworkDeliveries = async (workspaceId: string) =>
  (await coworkEventsDeliveryList({ workspaceId })).data;

export const retryCoworkDelivery = async (workspaceId: string, deliveryId: string) =>
  (await coworkEventsDeliveryRetry(
    { workspaceId, deliveryId },
    { headers: { "Idempotency-Key": createRequestId() } },
  )).data;
