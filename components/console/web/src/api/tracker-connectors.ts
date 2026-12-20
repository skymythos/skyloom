import {
  trackerConnectorAdminList,
  trackerConnectorAdminOAuthConfig,
  trackerConnectorAdminOAuthConfigSave,
  trackerConnectorAdminSave,
  trackerConnectorCredentialDelete,
  trackerConnectorCredentialSet,
  trackerConnectorCredentialStatus,
  trackerConnectorListAvailable,
  trackerConnectorOAuthBegin,
  trackerConnectorOAuthRefresh,
  trackerConnectorOAuthRevoke,
  trackerConnectorOAuthStatus,
} from "./generated/tracker-connectors/tracker-connectors";
import type {
  TrackerConnector,
  TrackerOAuthBeginRequest,
  TrackerOAuthConfigSaveRequest,
} from "./generated/models";
import { createRequestId } from "../lib/request-id";

const idempotentHeaders = () => ({ headers: { "Idempotency-Key": createRequestId() } });

export async function listTrackerConnectors() {
  return (await trackerConnectorListAvailable()).data;
}

export async function getTrackerCredentials(connectorId?: string) {
  return (await trackerConnectorCredentialStatus(connectorId ? { connectorId } : undefined)).data;
}

export async function setTrackerCredential(input: {
  connectorId: string;
  token: string;
  expectedRevision: number;
}) {
  return (await trackerConnectorCredentialSet(input, idempotentHeaders())).data;
}

export async function deleteTrackerCredential(input: {
  connectorId: string;
  expectedRevision: number;
}) {
  return (await trackerConnectorCredentialDelete(input, idempotentHeaders())).data;
}

export async function listAdminTrackerConnectors() {
  return (await trackerConnectorAdminList()).data;
}

export async function saveAdminTrackerConnector(input: {
  connector: TrackerConnector;
  expectedRevision: number;
}) {
  return (await trackerConnectorAdminSave(input, idempotentHeaders())).data;
}

export async function beginTrackerOAuth(input: TrackerOAuthBeginRequest) {
  return (await trackerConnectorOAuthBegin(input, idempotentHeaders())).data;
}

export async function getTrackerOAuthStatus(connectorId: string, workspaceId: string) {
  return (await trackerConnectorOAuthStatus({ connectorId, workspaceId })).data;
}

export async function refreshTrackerOAuth(input: { connectorId: string; workspaceId: string }) {
  return (await trackerConnectorOAuthRefresh(input, idempotentHeaders())).data;
}

export async function revokeTrackerOAuth(input: {
  connectorId: string;
  workspaceId: string;
  expectedRevision: number;
}) {
  return (await trackerConnectorOAuthRevoke(input, idempotentHeaders())).data;
}

export async function getTrackerOAuthConfig(connectorId: string) {
  return (await trackerConnectorAdminOAuthConfig({ connectorId })).data;
}

export async function saveTrackerOAuthConfig(input: TrackerOAuthConfigSaveRequest) {
  return (await trackerConnectorAdminOAuthConfigSave(input, idempotentHeaders())).data;
}
