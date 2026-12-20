import {
  skybotLocalConnectorBrowseDirectories,
  skybotLocalConnectorGitChanges,
  skybotLocalConnectorGitDiff,
  skybotLocalConnectorListFiles,
  skybotLocalConnectorListJobs,
  skybotLocalConnectorMutateFile,
  skybotLocalConnectorOpenBrowserURL,
  skybotLocalConnectorOpenIDE,
  skybotLocalConnectorPair,
  skybotLocalConnectorPickDirectory,
  skybotLocalConnectorReadFile,
  skybotLocalConnectorSaveWorkspaces,
  skybotLocalConnectorStatus,
  skybotLocalConnectorUnpair,
} from "../api/generated/skybot-local-connector/skybot-local-connector";
import type {
  LocalConnectorBrowseResult,
  LocalConnectorDirectory,
  LocalConnectorGitChangesResult,
  LocalConnectorGitDiffResult,
  LocalConnectorJobEntry,
  LocalConnectorJobsResult,
  LocalConnectorOpenBrowserResult,
  LocalConnectorOpenIDEResult,
  LocalConnectorPairingCode,
  LocalConnectorPickResult,
  LocalConnectorStatus,
  LocalConnectorWorkspaceFileMutateRequest,
  LocalConnectorWorkspaceFileMutateResult,
  LocalConnectorWorkspaceFileReadResult,
  LocalConnectorWorkspaceFilesResult,
  SkybotLocalConnectorListJobsParams,
} from "../api/generated/models";

export type {
  LocalConnectorBrowseResult,
  LocalConnectorDirectory,
  LocalConnectorGitChangesResult,
  LocalConnectorGitDiffResult,
  LocalConnectorJobEntry,
  LocalConnectorJobsResult,
  LocalConnectorOpenBrowserResult,
  LocalConnectorOpenIDEResult,
  LocalConnectorPairingCode,
  LocalConnectorPickResult,
  LocalConnectorStatus,
  LocalConnectorWorkspaceFileMutateRequest,
  LocalConnectorWorkspaceFileMutateResult,
  LocalConnectorWorkspaceFileReadResult,
  LocalConnectorWorkspaceFilesResult,
  SkybotLocalConnectorListJobsParams,
};

export const SKYBOT_OPEN_SOURCE_URL = "https://github.com/SkyMythos-ai/skybot";

export function getSkyBotOpenSourceUrl(): string {
  const configured = import.meta.env.VITE_SKYBOT_REPO_URL;
  if (typeof configured === "string" && configured.trim()) {
    return configured.trim();
  }
  return SKYBOT_OPEN_SOURCE_URL;
}

export const localConnectorQueryKey = ["skybot-local-connector", "status"] as const;
export const localConnectorJobsQueryKey = ["skybot-local-connector", "jobs"] as const;

export async function getLocalConnectorStatus(): Promise<LocalConnectorStatus> {
  const env = await skybotLocalConnectorStatus();
  return env.data;
}

export async function createLocalConnectorPairing(): Promise<LocalConnectorPairingCode> {
  const env = await skybotLocalConnectorPair({});
  return env.data;
}

export async function unpairLocalConnector(): Promise<boolean> {
  const env = await skybotLocalConnectorUnpair({});
  return env.data.unpaired;
}

export async function pickLocalConnectorDirectory(prompt?: string): Promise<LocalConnectorPickResult> {
  const env = await skybotLocalConnectorPickDirectory({ prompt });
  return env.data;
}

export async function browseLocalConnectorDirectories(path?: string): Promise<LocalConnectorBrowseResult> {
  const env = await skybotLocalConnectorBrowseDirectories(path ? { path } : undefined);
  return env.data;
}

export async function saveLocalConnectorWorkspaces(
  expectedRevision: number,
  directories: LocalConnectorDirectory[],
): Promise<LocalConnectorStatus> {
  const env = await skybotLocalConnectorSaveWorkspaces({ expectedRevision, directories });
  return env.data;
}

export async function listLocalConnectorFiles(directoryId?: string): Promise<LocalConnectorWorkspaceFilesResult> {
  const env = await skybotLocalConnectorListFiles(directoryId ? { directoryId } : undefined);
  return env.data;
}

export async function readLocalConnectorFile(
  path: string,
  directoryId?: string,
): Promise<LocalConnectorWorkspaceFileReadResult> {
  const env = await skybotLocalConnectorReadFile(directoryId ? { path, directoryId } : { path });
  return env.data;
}

export async function mutateLocalConnectorFile(
  req: LocalConnectorWorkspaceFileMutateRequest,
): Promise<LocalConnectorWorkspaceFileMutateResult> {
  const env = await skybotLocalConnectorMutateFile(req);
  return env.data;
}

export async function getLocalConnectorGitChanges(directoryId?: string): Promise<LocalConnectorGitChangesResult> {
  const env = await skybotLocalConnectorGitChanges(directoryId ? { directoryId } : undefined);
  return env.data;
}

export async function getLocalConnectorGitDiff(
  path: string,
  directoryId?: string,
): Promise<LocalConnectorGitDiffResult> {
  const env = await skybotLocalConnectorGitDiff(directoryId ? { path, directoryId } : { path });
  return env.data;
}

export async function openLocalConnectorIDE(
  directoryId?: string,
  installIfMissing = false,
  target: "auto" | "desktop" | "web" = "auto",
): Promise<LocalConnectorOpenIDEResult> {
  const env = await skybotLocalConnectorOpenIDE({ directoryId, installIfMissing, target });
  return env.data;
}

export async function openLocalConnectorBrowserURL(url: string): Promise<LocalConnectorOpenBrowserResult> {
  const env = await skybotLocalConnectorOpenBrowserURL({ url });
  return env.data;
}

export async function listLocalConnectorJobs(
  params?: SkybotLocalConnectorListJobsParams,
): Promise<LocalConnectorJobsResult> {
  const env = await skybotLocalConnectorListJobs(params);
  return env.data;
}
