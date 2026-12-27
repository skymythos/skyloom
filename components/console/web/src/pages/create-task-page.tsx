import { RepositoryBranchFields } from "../components/repository-branch-fields";
import { useGitRepositories } from "../lib/use-git-repositories";
import { compatibleModelRuntimes } from "../lib/model-runtimes";
import { formatTranslatedError } from "../lib/i18n-errors";
import { type WorkflowFeedback, workflowMessage, formatWorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { useI18n } from "../components/use-i18n";
import { translate, type MessageKey, type Translator } from "../lib/i18n";
import { createRequestId } from "../lib/request-id";
import { writeBrowserStorage } from "../lib/browser-storage";
import { parseStoredTaskDraft } from "./create-task-draft-storage";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, Database, FileText, Link2, MessageSquareText, Plus, Search, Ticket, Trash2, Upload, X } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { createTask, getGitIssue, getUserGitCredentials, getUserLLMCredentials, listAccessibleKnowledgeBases, listAgentRuntimeCatalog, listAvailableModels, listFlowDefinitions, listGitBranches, listGitConnectors, listRequirementSources, type FlowDefinitionView } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { isPersonalProviderGateway } from "../lib/personal-provider-model";
import type { GitConnector, ManagedKnowledgeBase, TaskDocument, TaskSnapshot, TaskConnectorSelection, WorkItem } from "../lib/types";
import { Button } from "../components/ui/button";
import { Checkbox } from "../components/ui/checkbox";
import { ComboboxControl } from "../components/ui/combobox";
import { FileUpload } from "../components/ui/file-upload";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Textarea } from "../components/ui/textarea";
import { AssistantTextarea } from "../components/assistant-textarea";
import { Dialog } from "../components/ui/dialog";
import type { OverlayLayer } from "../components/ui/overlay-layer-context";
import { cn } from "../lib/utils";
import { useConsolePreferences } from "../components/console-preferences";
import { PageFrame, PageHeader, PageSection, PageFormField, PageFormGrid } from "../components/product/page";
import { useTaskMCPConfiguration } from "./task-mcp-configuration";
import { mergeTaskArtifactAllowedTools, TaskMCPAllowedToolsField } from "../components/mcp-governance/mcp-allowed-tools-editor";
import { classifyTrackerIssueError, listAvailableTrackerConnectors, listTrackerCredentialStatuses, readTrackerIssue, readyTrackerConnectors, trackerConnectorForIssue, trackerFailureNeedsCredential, type TrackerIssueFailure } from "../lib/tracker-issue";
export type RequirementSourceID = "markdown" | "git-issue" | "lark" | "feishu" | "slack" | "dingtalk" | "wecom" | "linear" | "jira";
type TrackerSourceID = "linear" | "jira";
/** identity 的 requirement-source-list 是动态数组：这里只定义前端认识的全部来源与顺序。 */
const requirementSourceIDs: readonly RequirementSourceID[] = ["markdown", "git-issue", "lark", "feishu", "slack", "dingtalk", "wecom", "linear", "jira"];
const isTrackerSource = (source: RequirementSourceID): source is TrackerSourceID => source === "linear" || source === "jira";
const isWorkItemSource = (source: RequirementSourceID) => source === "git-issue" || isTrackerSource(source);
/** WorkItem.provider 使用的第三方产品名称。 */
const trackerProviderName = (source: TrackerSourceID) => source === "linear" ? "Linear" : "Jira";
const TRACKER_FAILURE_MESSAGES: Record<TrackerIssueFailure, MessageKey> = { "invalid-url": "task.createTaskPage.trackerInvalidUrl", unauthorized: "task.createTaskPage.trackerUnauthorized", forbidden: "task.createTaskPage.trackerForbidden", "not-found": "task.createTaskPage.trackerNotFound", conflict: "task.createTaskPage.trackerConflict", "credential-missing": "task.createTaskPage.trackerCredentialUnavailable", "provider-unavailable": "task.createTaskPage.trackerUnavailable", unknown: "task.createTaskPage.trackerFailed" };
type TaskDocumentDraft = TaskDocument & { clientKey: string; fileSize?: number };
type WorkItemDraft = WorkItem & { clientKey: string };
export type RequirementSourceDraft = { clientKey: string; type: RequirementSourceID; document?: TaskDocumentDraft; workItem?: WorkItemDraft; suggestedTaskName?: string };
const directRequirementSource = "Direct input";
const directRequirementVersion = "inline-v1";
export interface CreateTaskInitialDraft {
  mcpEnvironmentId?: string;
  connectorSelections?: TaskConnectorSelection[];
  sourceTaskId?: string;
  requirementText?: string;
  taskName: string;
  selectedFlow: string;
  selectedGitConnectorId: string;
  repository: string;
  repositoryAuthority?: string;
  branch: string;
  documents: TaskDocument[];
  workItems: WorkItem[];
  knowledgeBaseIds?: string[];
  flowInputs: Record<string, string>;
  executionTarget?: { kind: "sandbox_pool" } | { kind: "local_machine"; machineId: string };
}
let nextContextClientKey = 0;
const documentDraft = (document: TaskDocument & { fileSize?: number }): TaskDocumentDraft => ({ ...document, clientKey: `task-document-${++nextContextClientKey}` });
const workItemDraft = (item: WorkItem): WorkItemDraft => ({ ...item, clientKey: `task-work-item-${++nextContextClientKey}` });
const isDirectRequirementDocument = (document: TaskDocument) => document.source === directRequirementSource && document.version === directRequirementVersion;
const directRequirementDocument = (content: string): TaskDocument => ({ kind: "prd", title: "Task requirement", source: directRequirementSource, version: directRequirementVersion, content: content.trim() });
const requirementSourceDraft = (type: RequirementSourceID, clientKey = `task-source-${++nextContextClientKey}`): RequirementSourceDraft => {
  if (type === "git-issue") return { clientKey, type, workItem: workItemDraft({ provider: "Git", key: "issue", title: "Git Issue", uri: "", status: "Open" }) };
  if (isTrackerSource(type)) {
    const provider = trackerProviderName(type);
    return { clientKey, type, workItem: workItemDraft({ provider, key: "issue", title: provider, uri: "", status: "Open" }) };
  }
  if (type === "lark" || type === "feishu" || type === "slack" || type === "dingtalk" || type === "wecom") {
    const source = ({ lark: "Lark", feishu: "Feishu", slack: "Slack", dingtalk: "DingTalk", wecom: "WeCom" } as const)[type];
    return { clientKey, type, document: documentDraft({ kind: "prd", title: `${source} requirement document`, source, uri: "", version: "latest" }) };
  }
  return { clientKey, type };
};
const cleanDocument = ({ clientKey: _clientKey, fileSize: _fileSize, ...document }: TaskDocumentDraft): TaskDocument => {
  if (!document.content?.trim()) return { ...document, content: undefined };
  const { uri: _uri, ...inlineDocument } = document;
  return { ...inlineDocument, content: document.content.trim() };
};
const cleanWorkItem = ({ clientKey: _, ...item }: WorkItemDraft): WorkItem => item;
const fieldClass = "field grid min-w-0 gap-1.5 text-xs font-medium text-foreground [&>span]:flex [&>span]:min-w-0 [&>span]:items-center [&>span]:justify-between [&>span]:gap-2 [&>span>code]:rounded [&>span>code]:bg-muted [&>span>code]:px-1.5 [&>span>code]:py-0.5 [&>span>code]:font-mono [&>span>code]:text-3xs [&>span>code]:font-normal [&>span>code]:text-muted-foreground [&>small]:text-2xs [&>small]:leading-relaxed [&>small]:text-muted-foreground";
const fieldErrorClass = "field-error mt-2 block text-2xs leading-relaxed text-destructive";
const cancelActionClass = "inline-flex min-h-9 items-center gap-1.5 rounded-md px-2 text-sm font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";
export function createTaskDraftFromSnapshot(task: TaskSnapshot): CreateTaskInitialDraft {
  const documents = task.context?.documents ?? [];
  return {
    sourceTaskId: task.taskId,
    mcpEnvironmentId: task.artifactConfiguration?.environmentId,
    connectorSelections: task.connectorSelections?.map(selection => ({ ...selection })),
    requirementText: documents.find(isDirectRequirementDocument)?.content ?? "",
    taskName: task.title,
    selectedFlow: task.flowId === "generated" ? "intelligent" : task.flowId,
    selectedGitConnectorId: task.git?.connectorId ?? "",
    repository: task.repository,
    repositoryAuthority: task.git?.repositoryAuthority,
    branch: task.baseBranch,
    documents: documents.filter((document) => !isDirectRequirementDocument(document)),
    workItems: task.context?.workItems ?? [],
    knowledgeBaseIds: task.knowledge?.knowledgeBaseIds ?? [],
    flowInputs: task.context?.flowInputs ?? {},
    executionTarget: task.executionTarget,
  };
}
function initialRequirementSources(draft?: CreateTaskInitialDraft): RequirementSourceDraft[] {
  if (!draft) return [];
  return restoreRequirementSources({
    documents: draft.documents.filter((document) => !isDirectRequirementDocument(document)).map(documentDraft),
    workItems: draft.workItems.map(workItemDraft),
  });
}
export function CreateTaskPage({ mode = "page", initialDraft, onCancel, onCreated, onPendingChange }: { mode?: "page" | "drawer"; initialDraft?: CreateTaskInitialDraft; onCancel?: () => void; onCreated?: (taskId: string) => void; onPendingChange?: (pending: boolean) => void }) {
  const { t } = useI18n();
  const { workspaceId } = useParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const rootRef = useRef<HTMLDivElement>(null);
  const taskNameMode = useRef<"automatic" | "manual">(initialDraft?.taskName.trim() ? "manual" : "automatic");
  const automaticTaskName = useRef<string | undefined>(undefined);
  const issueLookups = useRef(new Map<string, string>());
  const { language } = useConsolePreferences();
  const en = language === "en";
  const [formAttempted, setFormAttempted] = useState(false);
  const [draftReady, setDraftReady] = useState(false);
  const restoredWorkspace = useRef("");
  const draftStorageReadable = useRef(true);
  const [selectedFlow, setSelectedFlow] = useState(initialDraft?.selectedFlow ?? "intelligent");
  const [requirementText, setRequirementText] = useState(initialDraft?.requirementText ?? "");
  const [taskName, setTaskName] = useState(initialDraft?.taskName ?? "");
  const [selectedGitConnectorId, setSelectedGitConnectorId] = useState(initialDraft?.selectedGitConnectorId ?? "");
  const [repository, setRepository] = useState(initialDraft?.repository ?? "");
  const [branch, setBranch] = useState(initialDraft?.branch ?? "");
  const [requirementSources, setRequirementSources] = useState<RequirementSourceDraft[]>(() => initialRequirementSources(initialDraft));
  const [knowledgeBaseIds, setKnowledgeBaseIds] = useState<string[]>(initialDraft?.knowledgeBaseIds ?? []);
  const [sourceDialogOpen, setSourceDialogOpen] = useState(false);
  const [connectorSelections, setConnectorSelections] = useState<TaskConnectorSelection[]>(initialDraft?.connectorSelections ?? []);
  const [mcpAllowedTools, setMcpAllowedTools] = useState<Record<string, string[]>>({});
  const [flowInputs, setFlowInputs] = useState<Record<string, string>>(initialDraft?.flowInputs ?? {});
  const [modelChoice, setModelChoice] = useState<{ scope: string; key: string }>();
  const user = useCurrentIdentity();
  const [executionTarget, setExecutionTarget] = useState<CreateTaskInitialDraft["executionTarget"]>(initialDraft?.executionTarget ?? { kind: "sandbox_pool" });
  const Content = mode === "drawer" ? "div" : "main";
  const modelScope = JSON.stringify([workspaceId, user.data?.userId]);
  const modelsQuery = useQuery({ queryKey: ["models", "available", workspaceId, "personal_task", user.data?.userId], queryFn: () => listAvailableModels(workspaceId!, "personal_task"), enabled: Boolean(workspaceId) && !user.isPending, retry: false });
  const runtimeCatalogQuery = useQuery({ queryKey: ["agent-runtimes", workspaceId], queryFn: () => listAgentRuntimeCatalog(workspaceId!), enabled: Boolean(workspaceId), retry: false });
  const flowRegistryQuery = useQuery({ queryKey: ["flows", workspaceId], queryFn: () => listFlowDefinitions(workspaceId!), enabled: Boolean(workspaceId), retry: false });
  const credentialsQuery = useQuery({ queryKey: ["user", "llm-credentials", workspaceId], queryFn: () => getUserLLMCredentials(undefined, workspaceId), retry: false });
	const requirementSourcesQuery = useQuery({ queryKey: ["requirement-sources", "available", workspaceId], queryFn: () => listRequirementSources(workspaceId!), enabled: Boolean(workspaceId), retry: false });
	const knowledgeBasesQuery = useQuery({ queryKey: ["knowledge-bases", "accessible"], queryFn: () => listAccessibleKnowledgeBases(), retry: false });
	const gitConnectorsQuery = useQuery({ queryKey: ["git-connectors", "available"], queryFn: listGitConnectors, retry: false });
  const gitCredentialsQuery = useQuery({ queryKey: ["user", "git-credentials"], queryFn: () => getUserGitCredentials(), retry: false });
  const machineTargetReason = executionTarget?.kind === "local_machine" ? t("environment.cloudOnly.localDraft") : "";
  const registryFlow = flowRegistryQuery.data?.find((item) => item.name === selectedFlow);
  const registryRelease = publishedFlowRelease(registryFlow);
  const mcpConfiguration = useTaskMCPConfiguration(workspaceId ?? "", registryRelease?.spec);
  const connectorRequirements = mcpConfiguration.data?.requirements ?? [];
  const selectedConnectors = connectorSelections.filter(selection => connectorRequirements.some(requirement => requirement.capabilityId === selection.capabilityId && requirement.slot === selection.slot));
  const connectorOptions = (requirement: typeof connectorRequirements[number]) => (mcpConfiguration.data?.connections ?? []).filter(connection => !requirement.environments || requirement.environments.includes(connection.environmentName));
  const connectorsReady = connectorRequirements.every(requirement => connectorOptions(requirement).some(connection => selectedConnectors.some(selection => selection.capabilityId === requirement.capabilityId && selection.slot === requirement.slot && selection.connectorId === connection.connectorId)));
  const registryFlowOptions = (flowRegistryQuery.data ?? []).flatMap((definition) => {
    const release = publishedFlowRelease(definition);
    return release ? [{ value: definition.name, label: t("task.createTaskPage.workspaceFlowOption", {title: release.spec.title || definition.name}) }] : [];
  });
  const inputDefinitions = readFlowInputDefinitions(registryRelease?.spec.inputs);
  const resolvedFlowInputs = Object.fromEntries(inputDefinitions.map((input) => [input.name, input.name === "repository" ? repository.trim() : (flowInputs[input.name] ?? "").trim()]));
  const flowInputsAreValid = inputDefinitions.every((input) => !input.required || Boolean(resolvedFlowInputs[input.name]));
  const flowSelectionReady = selectedFlow === "intelligent" || Boolean(registryRelease);
  const flow = selectedFlow === "intelligent"
    ? { id: "intelligent", name: t("task.createTaskPage.intelligentOrchestration"), version: "auto", worknodes: 0, description: t("task.createTaskPage.thePlatformAgentComposesAnApprovedTask") }
    : { id: registryFlow?.name ?? selectedFlow, name: registryRelease?.spec.title ?? registryFlow?.name ?? selectedFlow, version: registryRelease?.version ?? "", worknodes: registryRelease?.spec.worknodes.length ?? 0, description: registryRelease?.spec.description ?? t("workflow.detail.workspacePrivateFlow") };
  const models = modelsQuery.data ?? [];
  const requiredRuntimeIDs = new Set((registryRelease?.spec.worknodes ?? []).map((worknode) => worknode.agentRuntime?.trim()).filter((runtimeID): runtimeID is string => Boolean(runtimeID)));
  const runtimeProfiles = (runtimeCatalogQuery.data ?? []).map((runtime) => ({ cliId: runtime.runtimeId, supportedProtocols: runtime.modelProtocols, requiresTokenCapacities: runtime.requiresTokenCapacities }));
  const compatibleModels = requiredRuntimeIDs.size === 0 ? models : models.filter((model) => {
    const supported = compatibleModelRuntimes(model, runtimeProfiles);
    return [...requiredRuntimeIDs].every((runtimeID) => supported.some((runtime) => runtime.cliId === runtimeID));
  });
  const configuredGateways = new Set((credentialsQuery.data ?? []).filter((item) => item.configured).map((item) => item.gatewayId));
  const isConfigured = (gatewayId: string) => isPersonalProviderGateway(gatewayId) || configuredGateways.has(gatewayId);
  const platformModels = compatibleModels.filter(item => !isPersonalProviderGateway(item.gatewayId));
  const defaultModel = platformModels.find(item => item.isDefault && isConfigured(item.gatewayId))
    ?? platformModels.find(item => isConfigured(item.gatewayId)) ?? platformModels[0];
  const explicitModelKey = modelChoice?.scope === modelScope ? modelChoice.key : undefined;
  const selectedModelKey = explicitModelKey ?? (defaultModel ? modelKey(defaultModel.gatewayId, defaultModel.logicalName) : "");
  const selectedModel = compatibleModels.find(item => modelKey(item.gatewayId, item.logicalName) === selectedModelKey);
  const selectedOfficial = isPersonalProviderGateway(selectedModel?.gatewayId);

  const selectedCredentialReady = Boolean(selectedModel && isConfigured(selectedModel.gatewayId));
	const configuredGitConnectorIDs = useMemo(() => new Set((gitCredentialsQuery.data ?? []).filter((credential) => credential.configured).map((credential) => credential.connectorId)), [gitCredentialsQuery.data]);
	const authorizedGitConnectors = useMemo(() => (gitConnectorsQuery.data ?? []).filter((connector) => connector.enabled && configuredGitConnectorIDs.has(connector.id)), [configuredGitConnectorIDs, gitConnectorsQuery.data]);
  const repositoriesQuery = useGitRepositories(authorizedGitConnectors);
  const repositories = repositoriesQuery.repositories;
  const selectedRepository = repositories.find((item) => item.cloneUrl === repository && (!selectedGitConnectorId || item.connectorId === selectedGitConnectorId));
  const selectedGitConnector = authorizedGitConnectors.find((connector) => connector.id === selectedRepository?.connectorId);
  const branchesQuery = useQuery({ queryKey: ["git-branches", selectedGitConnector?.id, selectedRepository?.fullName], queryFn: () => listGitBranches(selectedGitConnector!.id, selectedRepository!.fullName), enabled: Boolean(selectedGitConnector && selectedRepository), retry: false });
	const branches = branchesQuery.data ?? [];
	const gitSelectionReady = Boolean(selectedGitConnector && selectedRepository && branch && branches.some((item) => item.name === branch));
  const enabledRequirementSources = new Set<RequirementSourceID>(["markdown", "git-issue", ...(Array.isArray(requirementSourcesQuery.data) ? requirementSourcesQuery.data.map((source) => source.id as RequirementSourceID) : [])]);
  useEffect(() => {
    const candidate = automaticNameFromSources(requirementSources);
    if (!candidate) {
      const previousAutomaticName = automaticTaskName.current;
      automaticTaskName.current = undefined;
      setTaskName((current) => taskNameMode.current === "automatic" && current === previousAutomaticName ? "" : current);
      return;
    }
    if (taskNameMode.current !== "automatic") return;
    automaticTaskName.current = candidate;
    setTaskName(candidate);
  }, [requirementSources]);
  useEffect(() => {
    const timers: number[] = [];
    for (const source of requirementSources) {
      if (source.type !== "git-issue" || !source.workItem?.uri) continue;
      const issueURI = source.workItem.uri;
      const connector = connectorForIssue(issueURI, authorizedGitConnectors);
      if (!connector) continue;
      const lookupKey = `${connector.id}:${issueURI}`;
      if (issueLookups.current.get(source.clientKey) === lookupKey) continue;
      issueLookups.current.set(source.clientKey, lookupKey);
      timers.push(window.setTimeout(() => {
        void getGitIssue(connector.id, issueURI).then((issue) => {
          setRequirementSources((current) => current.map((item) => {
            if (item.clientKey !== source.clientKey || item.workItem?.uri !== issueURI) return item;
            return { ...item, workItem: { ...item.workItem, provider: issue.provider === "github" ? "GitHub" : "GitLab", key: issue.key, title: issue.title, status: issue.state || item.workItem.status } };
          }));
        }).catch(() => undefined);
      }, 300));
    }
    return () => timers.forEach((timer) => window.clearTimeout(timer));
  }, [authorizedGitConnectors, requirementSources]);
  useEffect(() => {
    if (!initialDraft || repositoriesQuery.isLoading || repositories.length === 0) return;
    if (repositories.some((item) => item.cloneUrl === repository)) return;
    const authority = initialDraft.repositoryAuthority?.replace(/^https?:\/\//, "").replace(/\.git$/, "");
    const current = repository.replace(/^https?:\/\//, "").replace(/\.git$/, "");
    const match = repositories.find((item) => item.fullName === repository || item.fullName === current || item.webUrl.replace(/^https?:\/\//, "").replace(/\.git$/, "") === authority);
    if (match) setRepository(match.cloneUrl);
  }, [initialDraft, repositories, repositoriesQuery.isLoading, repository]);
  useEffect(() => {
    if (!selectedRepository || branch || branchesQuery.isLoading) return;
    if (branches.some((item) => item.name === selectedRepository.defaultBranch)) setBranch(selectedRepository.defaultBranch);
  }, [selectedRepository, branch, branches, branchesQuery.isLoading]);
  const attachedDocuments = requirementSources.flatMap((source) => source.document ? [source.document] : []);
  const documents = [...(requirementText.trim() ? [directRequirementDocument(requirementText)] : []), ...attachedDocuments.map(cleanDocument)];
  const workItems = requirementSources.flatMap((source) => source.workItem ? [source.workItem] : []);
  const requirementMissing = !requirementText.trim() && requirementSources.length === 0 && knowledgeBaseIds.length === 0;
  const requirementSourcesAreValid = requirementSources.every(validRequirementSource);
  const contextIsValid = !requirementMissing && requirementSourcesAreValid;
  const checkPlatformCredential = !selectedOfficial && Boolean(selectedModel);
  const modelChecksLoading = user.isPending || modelsQuery.isLoading || (checkPlatformCredential && credentialsQuery.isLoading) || (requiredRuntimeIDs.size > 0 && runtimeCatalogQuery.isLoading);
  const modelCheckError = modelsQuery.isError || (checkPlatformCredential && credentialsQuery.isError) || (requiredRuntimeIDs.size > 0 && runtimeCatalogQuery.isError);
  const modelBlockReason = modelChecksLoading
    ? (t("task.createTaskPage.checkingModelAvailability"))
    : modelsQuery.isError ? (t("task.createTaskPage.unableToLoadAvailableModelsRetryThe"))
    : checkPlatformCredential && credentialsQuery.isError ? (t("task.createTaskPage.unableToCheckModelCredentialsRetryThe"))
    : requiredRuntimeIDs.size > 0 && runtimeCatalogQuery.isError ? (t("task.createTaskPage.unableToCheckFlowRuntimeCompatibilityRetry"))
    : models.length === 0 ? (t("task.createTaskPage.noModelsAreAvailableAskAnAdministrator3"))
    : compatibleModels.length === 0 ? (t("task.createTaskPage.noModelSupportsThisFlowRuntimeSelect"))
    : !selectedModel ? t("task.createTaskPage.selectExecutionModel")
    : !selectedCredentialReady ? (t("task.createTaskPage.configureYourPersonalApiKeyForValue", { value1: selectedModel?.gatewayName ?? selectedModel?.gatewayId ?? "the model service" }))
    : "";
  const gitBlockReason = gitConnectorsQuery.isLoading || gitCredentialsQuery.isLoading
    ? (t("task.createTaskPage.loadingGitServicesAndAuthorizations"))
    : gitConnectorsQuery.isError || gitCredentialsQuery.isError ? (t("task.createTaskPage.unableToReadGitServicesOrAuthorizations"))
    : authorizedGitConnectors.length === 0 ? (t("task.createTaskPage.authorizeAGitServiceInConnectionsFirst"))
    : repositoriesQuery.isLoading ? (t("task.createTaskPage.loadingRepositories"))
    : repositoriesQuery.isError && !selectedRepository ? (t("task.createTaskPage.unableToLoadRepositoriesRefreshTheRepository"))
    : !selectedRepository ? (t("task.createTaskPage.selectAnAvailableRepository"))
    : branchesQuery.isLoading ? (t("task.createTaskPage.loadingBranches"))
    : branchesQuery.isError ? (t("task.createTaskPage.unableToLoadBranchesRefreshTheBranch"))
    : !gitSelectionReady ? (t("task.createTaskPage.selectAnAvailableBaseBranch"))
    : "";
  const mcpBlockReason = registryRelease && (mcpConfiguration.isPending || mcpConfiguration.isError)
    ? t(mcpConfiguration.isError ? "task.mcpConfiguration.unavailable" : "task.mcpConfiguration.loading") : "";
  const validationMessage = !contextIsValid ? requirementContextError(requirementMissing, requirementSources, en, t)
    : !taskName.trim() ? (t("task.createTaskPage.enterATaskName"))
    : gitBlockReason || (!flowSelectionReady ? (t("task.createTaskPage.selectAnAvailableFlowRelease"))
    : !flowInputsAreValid ? (t("task.createTaskPage.completeRequiredFlowInputsValue", { value1: inputDefinitions.filter((input) => input.required && !resolvedFlowInputs[input.name]).map((input) => humanizeFlowInput(input.name, en, t)).join(", ") }))
    : machineTargetReason || modelBlockReason || mcpBlockReason || (!connectorsReady ? t("task.connectors.required") : ""));
  const formIsValid = Boolean(workspaceId) && !validationMessage && !modelBlockReason;
  const submitFeedback = modelBlockReason || mcpBlockReason || (formAttempted ? validationMessage : "");
  const credentialMissing = !modelChecksLoading && !modelCheckError && Boolean(selectedModel) && compatibleModels.length > 0 && !selectedCredentialReady;
  const recheck = () => {
    if (registryRelease) void mcpConfiguration.refetch();
    void modelsQuery.refetch(); void credentialsQuery.refetch(); void runtimeCatalogQuery.refetch();
    void gitConnectorsQuery.refetch(); void gitCredentialsQuery.refetch();
  };
  useEffect(() => {
    if (!workspaceId || restoredWorkspace.current === workspaceId) return;
    restoredWorkspace.current = workspaceId;
    draftStorageReadable.current = true;
    if (mode === "drawer") {
      writeBrowserStorage("sessionStorage", `fusion:create-task:${workspaceId}`, null);
      setDraftReady(true);
      return;
    }
    try {
      const raw = sessionStorage.getItem(`fusion:create-task:${workspaceId}`);
      if (raw) {
        const draft = parseStoredTaskDraft(raw);
        draftStorageReadable.current = draft.compatible;
        if (draft.selectedFlow) setSelectedFlow(draft.selectedFlow);
        taskNameMode.current = draft.taskName?.trim() ? "manual" : "automatic";
        automaticTaskName.current = undefined;
        setRequirementText(draft.requirementText ?? ""); setTaskName(draft.taskName ?? ""); setSelectedGitConnectorId(draft.selectedGitConnectorId ?? ""); setRepository(draft.repository ?? ""); setBranch(draft.branch ?? "");
        setRequirementSources(restoreRequirementSources(draft)); setKnowledgeBaseIds(Array.isArray(draft.knowledgeBaseIds) ? draft.knowledgeBaseIds : []); setFlowInputs(draft.flowInputs ?? {}); setConnectorSelections(Array.isArray(draft.connectorSelections) ? draft.connectorSelections : []);
        if (draft.executionTarget?.kind === "sandbox_pool" || draft.executionTarget?.kind === "local_machine" && typeof draft.executionTarget.machineId === "string") setExecutionTarget(draft.executionTarget);
      }
    } catch { draftStorageReadable.current = false; /* 未能读回的草稿不以默认表单覆盖；当前输入仍可创建任务。 */ }
    setDraftReady(true);
  }, [mode, workspaceId]);
  useEffect(() => {
    if (mode === "drawer" || !workspaceId || !draftReady || !draftStorageReadable.current) return;
    writeBrowserStorage("sessionStorage", `fusion:create-task:${workspaceId}`, JSON.stringify({ selectedFlow, requirementText, taskName, selectedGitConnectorId, repository, branch, requirementSources, knowledgeBaseIds, flowInputs, connectorSelections, executionTarget }));
  }, [mode, workspaceId, draftReady, selectedFlow, requirementText, taskName, selectedGitConnectorId, repository, branch, requirementSources, knowledgeBaseIds, flowInputs, connectorSelections, executionTarget]);
  const mutation = useMutation({
    mutationFn: (idempotencyKey: string) => createTask({ idempotencyKey, workspaceId: workspaceId!, title: taskName.trim(), flowId: flow.id, flowVersion: flow.id === "intelligent" ? "auto" : flow.version.startsWith("v") ? flow.version.slice(1) : flow.version, gitConnectorId: selectedGitConnector?.id ?? "", repository: repository.trim(), baseBranch: branch.trim(), flowInputs: resolvedFlowInputs, documents, workItems: workItems.map(cleanWorkItem), knowledgeBaseIds, modelRef: { gatewayId: selectedModel!.gatewayId, model: selectedModel!.logicalName }, connectorSelections: selectedConnectors, artifactConfiguration: { environmentId: "default", artifacts: mergeTaskArtifactAllowedTools(mcpConfiguration.data?.artifactConfiguration.artifacts ?? [], mcpAllowedTools) }, executionTarget: { kind: "sandbox_pool" } }),
    retry: 1,
    onSuccess: (taskId) => {
      writeBrowserStorage("sessionStorage", `fusion:create-task:${workspaceId}`, null);
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      if (onCreated) onCreated(taskId);
      else navigate(`/w/${workspaceId}/tasks/${taskId}`);
    },
  });
  useEffect(() => { onPendingChange?.(mutation.isPending); }, [mutation.isPending, onPendingChange]);
  const submitTask = () => {
    setFormAttempted(true);
    if (formIsValid) {
      mutation.mutate(createRequestId());
      return;
    }
    window.requestAnimationFrame(() => {
      const selector = requirementMissing
        ? '[data-requirement-text]'
        : !requirementSourcesAreValid ? '[data-add-requirement-source]'
        : !taskName.trim() ? '[data-task-field="task-name"]'
          : !selectedGitConnector ? '[data-task-field="repository"] button'
          : !selectedRepository ? '[data-task-field="repository"] button'
          : !gitSelectionReady ? '[data-task-field="base-branch"] button'
          : !flowSelectionReady ? '[data-task-field="flow"] button'
            : '[data-task-field="flow-input"] :is(input,textarea,button)';
      rootRef.current?.querySelector<HTMLElement>(selector)?.focus();
    });
  };
  const body = (
    <>
      {mode === "page" && <PageHeader back={{ to: `/w/${workspaceId}/tasks`, label: t("task.createTaskPage.backToTasks") }} title={t("task.createTaskDrawer.createTask")} />}
      <Content className={cn("w-full min-w-0", mode === "drawer" && "m-0 pb-23 pt-3 px-6")}>
        <section className={cn("mt-6 overflow-hidden rounded-xl border border-border bg-surface", mode === "drawer" && "m-0 overflow-visible rounded-none border-0 bg-transparent")} aria-label={t("task.createTaskDrawer.createTask")}>
          {initialDraft?.sourceTaskId && <div className="grid grid-cols-[auto_1fr] items-center gap-x-2.5 gap-y-1 rounded-md border border-border border-l-[3px] border-l-accent bg-accent-soft p-2.5" role="note"><span className="text-xs font-semibold text-foreground">{t("task.createTaskPage.prefilledFromTask")}</span><code className="justify-self-end text-2xs text-muted-foreground">{initialDraft.sourceTaskId}</code><small className="col-span-full text-2xs leading-relaxed text-muted-foreground">{t("task.createTaskPage.reviewTheInputsThenCreateANew")}</small></div>}
          <div className="grid px-6">
            <section className="border-b border-border-soft py-6">
              <PageFormField label={t("task.createTaskPage.executionModel")}>
                <SelectControl ariaLabel={t("task.createTaskPage.executionModel")} value={selectedModel ? selectedModelKey : ""}
                  placeholder={t("task.createTaskPage.selectExecutionModel")} disabled={mutation.isPending || modelsQuery.isPending}
                  options={compatibleModels.map(model => ({
                    value: modelKey(model.gatewayId, model.logicalName),
                    label: [model.logicalName, model.gatewayName, ...(isPersonalProviderGateway(model.gatewayId) ? [t("connectors.skybot.apiKey")] : [])].join(" · "),
                  }))}
                  onChange={key => { setModelChoice({ scope: modelScope, key }); mutation.reset(); }} />
              </PageFormField>
            </section>
            <section className="border-b border-border-soft py-6">
              <header className="mb-3 flex flex-row items-baseline justify-between gap-4">
                <h2 className={cn("m-0 text-sm font-semibold text-foreground", mode === "drawer" && "text-sm")}>{t("task.createTaskPage.taskRequirement")}</h2>
                <p id="task-requirement-help" className="m-0 text-xs leading-relaxed text-muted-foreground">{t("task.createTaskPage.describeTheGoalOrAddAtLeast")}</p>
              </header>
              <AssistantTextarea
                data-requirement-text
                aria-label={t("task.createTaskPage.taskRequirement")}
                aria-describedby={formAttempted && requirementMissing ? "task-requirement-help task-requirement-error" : "task-requirement-help"}
                aria-invalid={formAttempted && requirementMissing}
                className="min-h-40"
                rows={7}
                value={requirementText}
                onValueChange={setRequirementText}
                assistanceLabel={t("task.createTaskPage.taskRequirement")}
                purpose="requirements"
                placeholder={t("task.createTaskPage.describeWhatTheAgentShouldCompleteIncluding")}
              />
              <div className="mt-3 flex gap-2 flex-row items-center justify-between">
                <Button data-add-requirement-source variant="outline" size="sm" type="button" onClick={() => setSourceDialogOpen(true)}><Plus size={14} />{t("task.createTaskPage.addSource")}</Button>
                <span className="text-xs leading-relaxed text-muted-foreground">{t("task.createTaskPage.knowledgeMarkdownGitIssue")}</span>
              </div>
              {(knowledgeBaseIds.length > 0 || requirementSources.length > 0) && <div className="mt-3 space-y-2">
                {knowledgeBaseIds.map((knowledgeBaseID) => {
                  const base = knowledgeBasesQuery.data?.find((item) => item.id === knowledgeBaseID);
                  return <SourceSummaryRow key={knowledgeBaseID} icon={<Database size={15} />} label={t("task.createTaskPage.knowledgeBase")} title={base?.name ?? knowledgeBaseID} onRemove={() => setKnowledgeBaseIds((current) => current.filter((id) => id !== knowledgeBaseID))} />;
                })}
                {requirementSources.map((source) => <SourceSummaryRow key={source.clientKey} icon={requirementSourceIcon(source.type)} label={requirementSourceLabel(source.type, t)} title={source.type === "markdown" ? source.document?.version ?? "" : source.workItem?.title ?? source.document?.uri ?? source.workItem?.uri ?? ""} onRemove={() => setRequirementSources((current) => current.filter((item) => item.clientKey !== source.clientKey))} />)}
              </div>}
              {formAttempted && !contextIsValid && <small id="task-requirement-error" className={fieldErrorClass}>{requirementContextError(requirementMissing, requirementSources, en, t)}</small>}
            </section>
            <section className="border-b border-border-soft py-6">
              <h2 className="mb-4 text-sm font-semibold text-foreground">{t("task.createTaskPage.taskAndRepository")}</h2>
              <div data-slot="task-baseline-fields" className="grid gap-5">
                <label className={fieldClass}><span>{t("task.createTaskPage.taskName")}</span><Input data-task-field="task-name" aria-label={t("task.createTaskPage.taskName")} aria-invalid={formAttempted && !taskName.trim()} value={taskName} onChange={(event) => { taskNameMode.current = event.target.value.trim() ? "manual" : "automatic"; setTaskName(event.target.value); }} placeholder={t("task.createTaskPage.exampleImproveTheAgentSessionWorkbench")} />{formAttempted && !taskName.trim() && <small className={fieldErrorClass}>{t("task.createTaskPage.enterATaskName")}</small>}</label>
                <RepositoryBranchFields authorizedGitConnectors={authorizedGitConnectors} repositoriesQuery={repositoriesQuery} selectedRepository={selectedRepository} branchesQuery={branchesQuery} branch={branch} onRepositoryChange={item => { setSelectedGitConnectorId(item.connectorId); setRepository(item.cloneUrl); setBranch(""); }} onBranchChange={setBranch} />
                <small className="text-xs text-muted-foreground">{t("git.connections.autoSelect")}</small>
                {repositoriesQuery.isError && repositories.length > 0 && <small className="text-xs text-destructive" role="status">{t("git.connections.partialCatalog")}</small>}
                {formAttempted && !gitSelectionReady && <small className={fieldErrorClass}>{t("task.createTaskPage.selectAnAvailableRepositoryAndBaseBranch")}</small>}
              </div>
            </section>
            {machineTargetReason && <section className="space-y-3 border-b border-border py-6" aria-label={t("task.createTaskPage.executionTarget")}>
              <p role="alert" className="text-sm text-destructive">{machineTargetReason}</p>
              <Button variant="outline" type="button" onClick={() => setExecutionTarget({ kind: "sandbox_pool" })}>{t("environment.cloudOnly.useCloudSandbox")}</Button>
            </section>}
            <section className="space-y-4 border-b border-border-soft py-6">
              <div data-task-field="flow" className={cn(fieldClass, "max-w-2xl")}><span>{t("task.createTaskPage.taskFlow")}</span><SelectControl ariaLabel={t("task.createTaskPage.taskFlow")} value={selectedFlow} placeholder={t("task.createTaskPage.selectTaskFlow")} options={[{ value: "intelligent", label: t("task.createTaskPage.intelligentOrchestrationRecommended") }, ...registryFlowOptions]} onChange={(value) => { setSelectedFlow(value); setFlowInputs({}); setConnectorSelections([]); setMcpAllowedTools({}); }} />{!flowRegistryQuery.isLoading && !flowSelectionReady && <small className={fieldErrorClass}>{t("task.createTaskPage.thePreviouslySelectedFlowReleaseIsNo")}</small>}</div>
            </section>
            {connectorRequirements.length > 0 && <PageSection title={t("task.connectors.title")}><PageFormGrid>
              {connectorRequirements.map(requirement => <PageFormField key={`${requirement.capabilityId}/${requirement.slot}`} label={`${requirement.name} · ${requirement.slot}`}>
                <SelectControl ariaLabel={`${requirement.name} · ${requirement.slot}`} value={selectedConnectors.find(selection => selection.capabilityId === requirement.capabilityId && selection.slot === requirement.slot)?.connectorId ?? ""} placeholder={t("task.connectors.choose")} options={connectorOptions(requirement).map(connection => ({ value: connection.connectorId, label: connection.name }))} onChange={connectorId => setConnectorSelections(current => [...current.filter(selection => selection.capabilityId !== requirement.capabilityId || selection.slot !== requirement.slot), { capabilityId: requirement.capabilityId, slot: requirement.slot, connectorId }])} />
              </PageFormField>)}
            </PageFormGrid></PageSection>}
            {(mcpConfiguration.data?.artifactConfiguration.artifacts ?? []).some(item => item.kind === "mcp") && <TaskMCPAllowedToolsField workspaceId={workspaceId ?? ""} artifacts={mcpConfiguration.data?.artifactConfiguration.artifacts ?? []} value={mcpAllowedTools} onChange={setMcpAllowedTools} disabled={mutation.isPending} />}
            {registryRelease && inputDefinitions.length > 0 && <section className="py-6">
              <header className="mb-4 flex items-start gap-2.5 text-muted-foreground"><FileText className="mt-0.5 shrink-0" size={16} /><span className="grid gap-1"><strong className="text-sm font-semibold text-foreground">{flow.name} {t("task.createTaskPage.inputs")}</strong><small className="text-2xs text-muted-foreground">{t("task.createTaskPage.inputSchemaFromFlow")}</small></span></header>
              <div className="grid gap-4 rounded-lg border border-border-soft bg-surface p-4 grid-cols-2">{inputDefinitions.map((input) => <label data-task-field="flow-input" className={cn(fieldClass, input.type === "markdown" && "col-span-2")} key={input.name}><span>{humanizeFlowInput(input.name, en, t)}{input.required && " *"}<code>{input.type}</code></span>{input.name === "repository" ? <Input className="font-mono" aria-label={t("environment.environmentBindingSelect.valueValue", { value1: t("workflow.detail.flowInput"), value2: input.name })} value={repository} readOnly /> : input.type === "markdown" ? <Textarea aria-label={t("environment.environmentBindingSelect.valueValue", { value1: t("workflow.detail.flowInput"), value2: input.name })} rows={6} value={flowInputs[input.name] ?? ""} onChange={(event) => setFlowInputs((current) => ({ ...current, [input.name]: event.target.value }))} placeholder={t("task.createTaskPage.describeTheObjectiveConstraintsAndAcceptanceCriteria")} /> : input.type === "boolean" ? <Checkbox aria-label={t("environment.environmentBindingSelect.valueValue", { value1: t("workflow.detail.flowInput"), value2: input.name })} checked={flowInputs[input.name] === "true"} onCheckedChange={(checked) => setFlowInputs((current) => ({ ...current, [input.name]: checked === true ? "true" : "false" }))} /> : <Input aria-label={t("environment.environmentBindingSelect.valueValue", { value1: t("workflow.detail.flowInput"), value2: input.name })} value={flowInputs[input.name] ?? ""} onChange={(event) => setFlowInputs((current) => ({ ...current, [input.name]: event.target.value }))} />}<small>{input.name === "repository" ? (t("task.createTaskPage.boundToTheRepositorySelectedAbove")) : (t("task.createTaskPage.frozenAsFlowinputsValue", { value1: input.name }))}</small></label>)}</div>
              {formAttempted && !flowInputsAreValid && <small className={fieldErrorClass}>{t("task.createTaskPage.completeAllRequiredInputsForThisFlow")}</small>}
            </section>}
            </div>
            {mutation.isError && <div className="mt-4 rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs leading-relaxed text-destructive mx-6">{t("task.createTaskPage.creationFailed")}{formatTranslatedError(t, mutation.error, "task.createTaskPage.checkTheInputsAndTryAgain")}</div>}
            <footer className={cn("flex min-h-18 flex-col gap-3 border-t border-border-soft bg-surface-subtle py-3 px-6", mode === "drawer" && "sticky bottom-0 z-[2] bg-surface-raised -mx-6")}>
              {submitFeedback && <div className="w-full min-w-0 text-xs leading-relaxed" data-slot="task-create-feedback">
                <p id="task-submit-feedback" role="status" className={cn("m-0 break-words", modelChecksLoading ? "text-muted-foreground" : "text-destructive")}>{submitFeedback}</p>
                {(modelBlockReason || mcpBlockReason || gitConnectorsQuery.isError || gitCredentialsQuery.isError || (formAttempted && authorizedGitConnectors.length === 0)) && <div className="mt-2 flex flex-wrap items-center gap-2">
                  {credentialMissing && <Link className={cancelActionClass} to={`/w/${workspaceId}/connectors?connector=${encodeURIComponent(`model:${selectedModel!.gatewayId}`)}`} target="_blank" rel="noopener noreferrer">{t("task.createTaskPage.configureModelCredentials")}</Link>}
                  {formAttempted && authorizedGitConnectors.length === 0 && <Link className={cancelActionClass} to={`/w/${workspaceId}/connectors`} target="_blank" rel="noopener noreferrer">{t("task.createTaskPage.authorizeGitService")}</Link>}
                  <Button variant="ghost" size="sm" type="button" disabled={modelsQuery.isFetching || credentialsQuery.isFetching || runtimeCatalogQuery.isFetching || gitConnectorsQuery.isFetching || gitCredentialsQuery.isFetching || mcpConfiguration.isFetching} onClick={recheck}>{t("environment.agentEnvironmentOnboarding.checkAgain")}</Button>
                </div>}
              </div>}
              <div className="flex w-full items-center justify-between gap-3">{mode === "drawer" ? <Button variant="ghost" type="button" disabled={mutation.isPending} onClick={onCancel}>{t("environment.environmentDetail.cancel")}</Button> : <Link className={cancelActionClass} to={`/w/${workspaceId}/tasks`}>{t("environment.environmentDetail.cancel")}</Link>}<Button aria-describedby={submitFeedback ? "task-submit-feedback" : undefined} disabled={Boolean(modelBlockReason || machineTargetReason || mcpBlockReason) || mutation.isPending} onClick={submitTask}>{mutation.isPending ? (t("task.createTaskPage.creatingTask")) : (t("task.createTaskPage.createTask"))}<ArrowRight size={16} /></Button></div>
            </footer>
        </section>
      </Content>
      <RequirementSourcesDialog layer={mode === "drawer" ? "nested" : "default"} open={sourceDialogOpen} en={en} sources={requirementSources} knowledgeBaseIds={knowledgeBaseIds} knowledgeBases={knowledgeBasesQuery.data ?? []} knowledgeLoading={knowledgeBasesQuery.isLoading} enabledSources={enabledRequirementSources} authorizedGitConnectors={authorizedGitConnectors} onClose={() => setSourceDialogOpen(false)} onSave={(nextSources, nextKnowledgeBaseIds) => { setRequirementSources(nextSources); setKnowledgeBaseIds(nextKnowledgeBaseIds); setSourceDialogOpen(false); }} />
    </>
  );
  return mode === "page"
    ? <PageFrame ref={rootRef} className="h-auto min-h-full w-full min-w-0 overflow-visible">{body}</PageFrame>
    : <div ref={rootRef} className="flex h-auto min-h-0 w-full min-w-0 flex-1 flex-col overflow-auto">{body}</div>;
}
function SourceSummaryRow({ icon, label, title, onRemove }: { icon: ReactNode; label: string; title: string; onRemove: () => void }) {
  return <SourceItemRow icon={icon} label={label} title={title} onRemove={onRemove} />;
}

function SourceItemRow({ icon, label, title, meta, onRemove }: { icon: ReactNode; label?: string; title: string; meta?: string; onRemove: () => void }) {
  const { t } = useI18n();
  return <div className="flex min-w-0 items-center gap-3 rounded-xl border border-border bg-surface px-3 py-2.5">
    <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground" aria-hidden="true">{icon}</span>
    <span className="min-w-0 flex-1">{label && <small className="block text-2xs leading-relaxed text-muted-foreground">{label}</small>}<strong className="block truncate text-sm font-semibold text-foreground" title={title}>{title}</strong>{meta && <small className="block truncate text-xs leading-relaxed text-muted-foreground" title={meta}>{meta}</small>}</span>
    <Button variant="ghost" size="icon" type="button" className="size-8 min-h-8 text-muted-foreground hover:text-destructive" aria-label={t("environment.environmentDetail.deleteValue", { value1: title })} onClick={onRemove}><Trash2 size={15} /></Button>
  </div>;
}

type SourceDialogCategory = "knowledge" | RequirementSourceID;

function RequirementSourcesDialog({ layer, open, en, sources, knowledgeBaseIds, knowledgeBases, knowledgeLoading, enabledSources, authorizedGitConnectors, onClose, onSave }: {
  layer: OverlayLayer;
  open: boolean;
  en: boolean;
  sources: RequirementSourceDraft[];
  knowledgeBaseIds: string[];
  knowledgeBases: ManagedKnowledgeBase[];
  knowledgeLoading: boolean;
  enabledSources: Set<RequirementSourceID>;
  authorizedGitConnectors: GitConnector[];
  onClose: () => void;
  onSave: (sources: RequirementSourceDraft[], knowledgeBaseIds: string[]) => void;
}) {
  const { t } = useI18n();
  const { workspaceId } = useParams<{ workspaceId: string }>();
  const [active, setActive] = useState<SourceDialogCategory>("knowledge");
  const [draftSources, setDraftSources] = useState<RequirementSourceDraft[]>([]);
  const [draftKnowledgeBaseIds, setDraftKnowledgeBaseIds] = useState<string[]>([]);
  const [search, setSearch] = useState("");
  const [url, setURL] = useState("");
  const [error, setError] = useState<WorkflowFeedback>("");
  const [trackerConnectorId, setTrackerConnectorId] = useState("");
  const [trackerBusy, setTrackerBusy] = useState(false);
  const [trackerFailure, setTrackerFailure] = useState<TrackerIssueFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setActive("knowledge");
    setDraftSources(sources.map((source) => ({ ...source, document: source.document ? { ...source.document } : undefined, workItem: source.workItem ? { ...source.workItem } : undefined })));
    setDraftKnowledgeBaseIds([...knowledgeBaseIds]);
    setSearch("");
    setURL("");
    setError("");
    setTrackerConnectorId("");
    setTrackerFailure(null);
  }, [knowledgeBaseIds, open, sources]);

  useEffect(() => {
    setTrackerConnectorId("");
    setTrackerFailure(null);
    setTrackerBusy(false);
  }, [active]);

  // tracker 数据只在打开且停在 Linear/Jira 类别时读取；身份来源列表决定类别是否出现。
  const activeTracker = isTrackerSource(active as RequirementSourceID) ? active as TrackerSourceID : undefined;
  const activeLinkSource = !activeTracker && active !== "knowledge" && active !== "markdown" ? active as Exclude<RequirementSourceID, "markdown"> : undefined;
  const trackerConnectorsQuery = useQuery({ queryKey: ["tracker-connectors", "available"], queryFn: listAvailableTrackerConnectors, enabled: open && Boolean(activeTracker), retry: false });
  // Jira 的 OAuth 授权按工作区归属，状态查询必须带 workspaceId；Linear 个人凭据忽略该参数。
  const trackerCredentialsQuery = useQuery({ queryKey: ["tracker-connectors", "credential-status", workspaceId], queryFn: () => listTrackerCredentialStatuses(workspaceId), enabled: open && Boolean(activeTracker), retry: false });
  const trackerProvider = activeTracker ? trackerProviderName(activeTracker) : "";
  const trackerConnectors = (trackerConnectorsQuery.data ?? []).filter((connector) => connector.enabled && connector.provider === activeTracker);
  const trackerReady = readyTrackerConnectors(trackerConnectors, trackerCredentialsQuery.data ?? []);
  const trackerLoading = Boolean(activeTracker) && (trackerConnectorsQuery.isLoading || trackerCredentialsQuery.isLoading);
  const trackerFailed = Boolean(activeTracker) && (trackerConnectorsQuery.isError || trackerCredentialsQuery.isError);
  const matchingTrackerConnector = activeTracker ? trackerConnectorForIssue(url.trim(), trackerReady) : undefined;
  const selectedTrackerConnector = trackerReady.find((connector) => connector.id === trackerConnectorId) ?? matchingTrackerConnector ?? trackerReady[0];

  const sourceCategories = requirementSourceIDs.filter((source) => enabledSources.has(source) || draftSources.some((draft) => draft.type === source));
  const categories: Array<{ id: SourceDialogCategory; label: string; icon: ReactNode; count: number }> = [
    { id: "knowledge", label: t("task.createTaskPage.knowledge"), icon: <Database size={16} />, count: draftKnowledgeBaseIds.length },
    ...sourceCategories.map((source) => ({ id: source, label: requirementSourceLabel(source, t), icon: requirementSourceIcon(source), count: draftSources.filter((item) => item.type === source).length })),
  ];
  const filteredKnowledgeBases = knowledgeBases.filter((base) => `${base.name} ${base.description ?? ""}`.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()));
  const total = draftSources.length + draftKnowledgeBaseIds.length;

  async function addMarkdown(files: FileList | null) {
    if (!files?.length) return;
    const additions = await Promise.all([...files].map(async (file) => {
      const content = await file.text();
      const document = documentDraft({ kind: "prd", title: file.name.replace(/\.md$/i, ""), source: "Markdown file", uri: "", version: file.name, content, fileSize: file.size });
      return { ...requirementSourceDraft("markdown"), document, suggestedTaskName: firstMarkdownHeading(content) ?? document.title };
    }));
    const existingFiles = new Set(draftSources.flatMap((source) => source.type === "markdown" && source.document ? [`${source.document.version}:${source.document.content ?? ""}`] : []));
    const unique = additions.filter((source) => source.document && !existingFiles.has(`${source.document.version}:${source.document.content ?? ""}`));
    setDraftSources((current) => [...current, ...unique]);
    setError(unique.length === additions.length ? "" : (t("task.createTaskPage.duplicateFilesWereSkipped")));
  }

  function addURLSource() {
    if (active === "knowledge" || active === "markdown" || active === "jira" || active === "linear") return;
    const nextURL = url.trim();
    if (!validReference(nextURL)) {
      setError(workflowMessage("task.createTaskPage.enterAValidHttpSLink"));
      return;
    }
    if (draftSources.some((source) => (source.document?.uri ?? source.workItem?.uri) === nextURL)) {
      setError(workflowMessage("task.createTaskPage.thisSourceHasAlreadyBeenAdded"));
      return;
    }
    if (active === "git-issue" && !connectorForIssue(nextURL, authorizedGitConnectors)) {
      setError(workflowMessage("task.createTaskPage.useAnIssueLinkFromAnAuthorized"));
      return;
    }
    const next = requirementSourceDraft(active);
    if (active === "git-issue" && next.workItem) next.workItem = { ...next.workItem, uri: nextURL, ...gitIssueMetadata(nextURL, connectorForIssue(nextURL, authorizedGitConnectors)?.provider) };
    else if (next.document) next.document = { ...next.document, uri: nextURL };
    setDraftSources((current) => [...current, next]);
    setURL("");
    setError("");
  }

  /** Linear/Jira：先读取 Issue 元数据，成功后才写入资料；失败按状态码给出可读原因。 */
  async function addTrackerIssue() {
    if (!activeTracker) return;
    const nextURL = url.trim();
    // tracker issue URL 必须是 https：后端会拒绝 http、外部 host 与带 query 的链接。
    if (!validReference(nextURL) || new URL(nextURL).protocol !== "https:") {
      setTrackerFailure(null);
      setError(workflowMessage("task.createTaskPage.trackerEnterValidLink", { value1: trackerProvider }));
      return;
    }
    if (draftSources.some((source) => (source.document?.uri ?? source.workItem?.uri) === nextURL)) {
      setTrackerFailure(null);
      setError(workflowMessage("task.createTaskPage.thisSourceHasAlreadyBeenAdded"));
      return;
    }
    const connector = trackerReady.find((item) => item.id === trackerConnectorId) ?? trackerConnectorForIssue(nextURL, trackerReady);
    if (!connector) {
      setTrackerFailure(null);
      setError(workflowMessage("task.createTaskPage.trackerLinkNotConfigured", { value1: trackerProvider }));
      return;
    }
    setTrackerBusy(true);
    setError("");
    setTrackerFailure(null);
    try {
      const issue = await readTrackerIssue(connector.id, nextURL, workspaceId);
      const source = requirementSourceDraft(activeTracker);
      source.workItem = workItemDraft({ provider: trackerProvider, key: issue.key, title: issue.title, uri: issue.webUrl || nextURL, status: issue.state || "Open" });
      setDraftSources((current) => [...current, source]);
      setURL("");
    } catch (cause) {
      const failure = classifyTrackerIssueError(cause);
      setTrackerFailure(failure);
      setError(workflowMessage(TRACKER_FAILURE_MESSAGES[failure], { value1: trackerProvider }));
    } finally {
      setTrackerBusy(false);
    }
  }

  function removeSource(clientKey: string) {
    setDraftSources((current) => current.filter((source) => source.clientKey !== clientKey));
  }

  return <Dialog
    layer={layer}
    open={open}
    title={t("task.createTaskPage.addSources")}
    eyebrow={t("task.createTaskPage.taskContext")}
    initialFocusSelector='[data-source-category="knowledge"]'
    backdropClassName="min-w-0 p-4"
    className="w-full max-w-4xl overflow-hidden shadow-popover h-auto max-h-[min(47.5rem,calc(100dvh-2rem))] rounded-2xl border"
    bodyClassName="min-h-0 overflow-hidden p-0"
    footerClassName="justify-between"
    onClose={onClose}
    footer={<><span className="text-xs tabular-nums text-muted-foreground">{t("task.createTaskPage.valueSelected", { value1: total })}</span><div className="flex items-center gap-2"><Button variant="ghost" type="button" onClick={onClose}>{t("environment.environmentDetail.cancel")}</Button><Button type="button" onClick={() => onSave(draftSources, draftKnowledgeBaseIds)}>{t("task.createTaskPage.saveValueSources", { value1: total })}</Button></div></>}
  >
    <div className="grid h-full min-h-0 grid-cols-[184px_minmax(0,1fr)] grid-rows-1">
      <nav className="min-w-0 gap-1 overflow-x-auto border-border-soft bg-surface-subtle block overflow-y-auto border-r border-b-0 p-3" aria-label={t("task.createTaskPage.sourceCategories")}>
        {categories.map((category) => <Button
          key={category.id}
          type="button"
          variant="ghost"
          data-source-category={category.id}
          className={cn("h-auto min-h-10 justify-start rounded-md border-0 px-3 py-2.5 text-left text-sm font-medium mb-1 w-full min-w-0", active === category.id ? "bg-surface-selected font-semibold text-console-action hover:bg-surface-selected hover:text-console-action" : "text-muted-foreground hover:bg-surface-hover hover:text-foreground")}
          onClick={() => { setActive(category.id); setURL(""); setError(""); setTrackerFailure(null); }}
        >
          <span aria-hidden="true">{category.icon}</span><span className="flex-1">{category.label}</span>{category.count > 0 && <span className={cn("inline-flex min-h-5 min-w-5 items-center justify-center rounded-full border px-1.5 text-3xs tabular-nums", active === category.id ? "border-console-action/20 bg-surface-raised text-console-action" : "border-border bg-muted text-muted-foreground")}>{category.count}</span>}
        </Button>)}
      </nav>
      <div className="min-h-0 overflow-y-auto p-6">
        {active === "knowledge" && <section aria-label={t("task.createTaskPage.selectKnowledgeBases")}>
          <SourceDialogHeading title={t("task.createTaskPage.knowledgeBases")} description={t("task.createTaskPage.searchAndSelectOneOrMoreKnowledge")} />
          <div className="relative mt-5"><Search size={16} className="pointer-events-none absolute left-3 top-1/2 z-[1] -translate-y-1/2 text-muted-foreground" aria-hidden="true" /><Input className="pl-9" aria-label={t("task.createTaskPage.searchKnowledgeBases")} value={search} onChange={(event) => setSearch(event.target.value)} placeholder={t("task.createTaskPage.searchByNameOrDescription")} /></div>
          <div className="mt-3 divide-y divide-border-soft overflow-hidden rounded-xl border border-border bg-surface">
            {knowledgeLoading && <p className="m-0 px-4 py-8 text-center text-sm text-muted-foreground">{t("task.createTaskPage.loadingKnowledgeBases")}</p>}
            {!knowledgeLoading && filteredKnowledgeBases.length === 0 && <p className="m-0 px-4 py-8 text-center text-sm text-muted-foreground">{t("task.createTaskPage.noMatchingKnowledgeBase")}</p>}
            {filteredKnowledgeBases.map((base) => {
              const checked = draftKnowledgeBaseIds.includes(base.id);
              return <label key={base.id} className="flex cursor-pointer items-start gap-3 px-4 py-3 text-left transition-colors hover:bg-surface-hover focus-within:bg-surface-hover">
                <Checkbox className="mt-0.5" checked={checked} onCheckedChange={() => setDraftKnowledgeBaseIds((current) => checked ? current.filter((id) => id !== base.id) : [...current, base.id])} />
                <span className="min-w-0 flex-1"><strong className="block truncate text-sm font-semibold text-foreground">{base.name}</strong><small className="mt-1 block line-clamp-2 text-xs leading-5 text-muted-foreground">{base.description || `${base.scope} · ${base.ownerWorkspaceId}`}</small></span>
              </label>;
            })}
          </div>
        </section>}
        {active === "markdown" && <section aria-label={t("task.createTaskPage.uploadMarkdown")}>
          <SourceDialogHeading title="Markdown" description={t("task.createTaskPage.uploadOneOrMoreMdFilesTheir")} />
          <FileUpload className="mt-5" ariaLabel={t("task.createTaskPage.uploadMarkdownFiles")} title={t("task.createTaskPage.chooseMarkdownFiles")} accept=".md,text/markdown" multiple onFiles={addMarkdown} />
          <DraftSourceList sources={draftSources.filter((source) => source.type === "markdown")} onRemove={removeSource} />
        </section>}
        {activeLinkSource && <section aria-label={t("workflow.detail.value1Sources", { value1: requirementSourceLabel(activeLinkSource, t) })}>
          <SourceDialogHeading title={requirementSourceLabel(activeLinkSource, t)} description={activeLinkSource === "git-issue" ? (t("task.createTaskPage.pasteAnIssueLinkFromAnAuthorized")) : (t("task.createTaskPage.pasteADocumentOrMessageLinkFrom"))} />
          <div className="mt-5 flex gap-2 flex-row"><div className="relative min-w-0 flex-1"><Link2 size={16} className="pointer-events-none absolute left-3 top-1/2 z-[1] -translate-y-1/2 text-muted-foreground" aria-hidden="true" /><Input className="pl-9" aria-label={t("environment.environmentBindingSelect.valueValue", { value1: requirementSourceLabel(activeLinkSource, t), value2: t("workflow.detail.link") })} value={url} onChange={(event) => { setURL(event.target.value); setError(""); }} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); addURLSource(); } }} placeholder={requirementSourcePlaceholder(activeLinkSource)} /></div><Button type="button" onClick={addURLSource}><Plus size={14} />{t("task.createTaskPage.add")}</Button></div>
          <DraftSourceList sources={draftSources.filter((source) => source.type === activeLinkSource)} onRemove={removeSource} />
        </section>}
        {activeTracker && <section aria-label={t("workflow.detail.value1Sources", { value1: trackerProvider })}>
          <SourceDialogHeading title={trackerProvider} description={t("task.createTaskPage.trackerPasteIssueLink", { value1: trackerProvider })} />
          {trackerLoading && <p className="mt-5 text-sm leading-relaxed text-muted-foreground" role="status">{t("task.createTaskPage.trackerLoading", { value1: trackerProvider })}</p>}
          {!trackerLoading && trackerFailed && <div className="mt-5 grid justify-items-start gap-3">
            <p role="status" className="m-0 text-sm leading-relaxed text-destructive">{t("task.createTaskPage.trackerLoadFailed", { value1: trackerProvider })}</p>
            <Button variant="outline" size="sm" type="button" onClick={() => { void trackerConnectorsQuery.refetch(); void trackerCredentialsQuery.refetch(); }}>{t("environment.agentEnvironmentOnboarding.checkAgain")}</Button>
          </div>}
          {!trackerLoading && !trackerFailed && trackerConnectors.length === 0 && <TrackerGuidance message={t("task.createTaskPage.trackerNoConnector", { value1: trackerProvider })} action={t("task.createTaskPage.trackerConfigureConnector")} to={`/w/${workspaceId}/connectors`} />}
          {!trackerLoading && !trackerFailed && trackerConnectors.length > 0 && trackerReady.length === 0 && <TrackerGuidance message={t("task.createTaskPage.trackerCredentialMissing", { value1: trackerProvider })} action={t("task.createTaskPage.trackerConfigureCredential")} to={`/w/${workspaceId}/connectors`} />}
          {!trackerLoading && !trackerFailed && trackerReady.length > 0 && <>
            {trackerReady.length > 1 && <div className="mt-5 max-w-sm"><SelectControl ariaLabel={t("task.createTaskPage.trackerConnector")} value={selectedTrackerConnector?.id ?? ""} placeholder={t("task.createTaskPage.trackerConnector")} options={trackerReady.map((connector) => ({ value: connector.id, label: connector.name }))} onChange={setTrackerConnectorId} /></div>}
            <div className="mt-5 flex gap-2 flex-row"><div className="relative min-w-0 flex-1"><Link2 size={16} className="pointer-events-none absolute left-3 top-1/2 z-[1] -translate-y-1/2 text-muted-foreground" aria-hidden="true" /><Input className="pl-9" aria-label={t("environment.environmentBindingSelect.valueValue", { value1: trackerProvider, value2: t("workflow.detail.link") })} value={url} onChange={(event) => { setURL(event.target.value); setError(""); setTrackerFailure(null); }} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void addTrackerIssue(); } }} placeholder={requirementSourcePlaceholder(activeTracker)} /></div><Button type="button" disabled={trackerBusy} onClick={() => void addTrackerIssue()}>{trackerBusy ? t("task.createTaskPage.trackerReadingIssue") : t("task.createTaskPage.add")}</Button></div>
            <DraftSourceList sources={draftSources.filter((source) => source.type === activeTracker)} onRemove={removeSource} />
          </>}
        </section>}
        {error && <div className="mt-3 grid justify-items-start gap-2">
          <p className="m-0 text-sm leading-relaxed text-destructive" role="alert">{formatWorkflowFeedback(t, error)}</p>
          {trackerFailure && trackerFailureNeedsCredential(trackerFailure) && <Button asChild variant="outline" size="sm"><Link to={`/w/${workspaceId}/connectors`} target="_blank" rel="noopener noreferrer">{t("task.createTaskPage.trackerConfigureCredential")}</Link></Button>}
        </div>}
      </div>
    </div>
  </Dialog>;
}

function SourceDialogHeading({ title, description }: { title: string; description: string }) {
  return <header><h3 className="m-0 text-lg font-semibold tracking-[-.02em] text-foreground">{title}</h3><p className="mt-1.5 max-w-[65ch] text-sm leading-6 text-muted-foreground">{description}</p></header>;
}

/** tracker 集成缺少 connector 或个人凭据时的引导：只给出配置入口，不伪造接入成功。 */
function TrackerGuidance({ message, action, to }: { message: string; action: string; to: string }) {
  return <div className="mt-5 grid justify-items-start gap-3 rounded-xl border border-dashed border-border bg-surface-subtle px-5 py-6 text-sm text-muted-foreground">
    <p className="m-0 max-w-[65ch] leading-6">{message}</p>
    <Button asChild variant="outline" size="sm"><Link to={to} target="_blank" rel="noopener noreferrer">{action}</Link></Button>
  </div>;
}

function DraftSourceList({ sources, onRemove }: { sources: RequirementSourceDraft[]; onRemove: (clientKey: string) => void }) {
  if (sources.length === 0) return null;
  return <div className="mt-5 space-y-2">{sources.map((source) => {
    const title = source.document?.version ?? source.workItem?.title ?? source.document?.uri ?? source.workItem?.uri ?? "";
    const meta = source.type === "markdown" ? formatFileSize(source.document?.fileSize ?? 0) : source.document?.uri ?? source.workItem?.uri ?? "";
    return <SourceItemRow key={source.clientKey} icon={requirementSourceIcon(source.type)} title={title} meta={meta} onRemove={() => onRemove(source.clientKey)} />;
  })}</div>;
}

function validDocument(document: TaskDocument) { return Boolean(document.title.trim() && document.source.trim() && document.version.trim() && (document.content !== undefined ? document.content.trim() : validReference(document.uri ?? ""))); }
function validWorkItem(item: WorkItem) { return Boolean(item.provider.trim() && item.key.trim() && item.title.trim() && validReference(item.uri)); }
function validRequirementSource(source: RequirementSourceDraft) { return isWorkItemSource(source.type) ? Boolean(source.workItem && validWorkItem(source.workItem)) : Boolean(source.document && validDocument(source.document)); }
function validReference(value: string) { try { const url = new URL(value); return url.protocol === "http:" || url.protocol === "https:"; } catch { return false; } }
function modelKey(gatewayId: string, logicalName: string) { return `${gatewayId}/${logicalName}`; }

type FlowInputDefinition = { name: string; type: string; required: boolean };
function publishedFlowRelease(definition?: FlowDefinitionView) {
  if (!definition) return undefined;
  const latest = definition.tags.latest;
  return definition.releases.find((release) => release.version === latest) ?? definition.releases[0];
}
function readFlowInputDefinitions(inputs?: Record<string, { type?: string; required?: boolean }>): FlowInputDefinition[] {
  return Object.entries(inputs ?? {}).map(([name, input]) => ({ name, type: input.type ?? "string", required: input.required !== false }));
}
function humanizeFlowInput(name: string, en = false, t: Translator = (key, values) => translate("zh-CN", key, values)) { return ({ request: t("task.createTaskPage.taskRequirements"), repository: t("task.createTaskPage.repository") } as Record<string, string>)[name] ?? name.replaceAll("_", " "); }
function requirementSourceLabel(source: RequirementSourceID, t: Translator = (key, values) => translate("zh-CN", key, values)) { return ({ markdown: "Markdown", "git-issue": "Git Issue", lark: t("task.createTaskPage.larkDocuments"), feishu: t("task.createTaskPage.feishuDocuments"), slack: "Slack", dingtalk: t("knowledgeSync.source.dingtalk"), wecom: t("knowledgeSync.source.wecom"), linear: "Linear", jira: "Jira" } as const)[source]; }
function requirementSourceIcon(source: RequirementSourceID) {
  if (isWorkItemSource(source)) return <Ticket size={15} />;
  if (source === "lark" || source === "feishu" || source === "dingtalk" || source === "wecom") return <FileText size={15} />;
  if (source === "slack") return <MessageSquareText size={15} />;
  return <Upload size={15} />;
}
function requirementSourcePlaceholder(source: Exclude<RequirementSourceID, "markdown">) { return ({ "git-issue": "https://github.com/org/repo/issues/123", lark: "https://example.larksuite.com/docx/...", feishu: "https://example.feishu.cn/docx/...", slack: "https://workspace.slack.com/...", dingtalk: "https://alidocs.dingtalk.com/i/nodes/...", wecom: "https://doc.weixin.qq.com/doc/...", linear: "https://linear.app/acme/issue/ENG-123/title", jira: "https://acme.atlassian.net/browse/ENG-123" } as const)[source]; }
function requirementContextError(missing: boolean, sources: RequirementSourceDraft[], en: boolean, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  const source = sources.find((item) => !validRequirementSource(item));
  if (!source && missing) return t("task.createTaskPage.describeTheTaskRequirementOrAddAt");
  if (!source) return "";
  if (source.type === "markdown") return t("task.createTaskPage.chooseAMarkdownFileWithContentFor");
  return t("task.createTaskPage.enterAValidValueHttpSLink", { value1: requirementSourceLabel(source.type, t) });
}
function restoreRequirementSources(draft: { requirementSources?: RequirementSourceDraft[]; documents?: TaskDocumentDraft[]; workItems?: WorkItemDraft[]; requirementSource?: RequirementSourceID }) {
  if (Array.isArray(draft.requirementSources) && draft.requirementSources.length > 0) {
    return draft.requirementSources.map((source) => ({ ...source, clientKey: typeof source.clientKey === "string" && source.clientKey ? source.clientKey : `task-source-${++nextContextClientKey}` }));
  }
  const restored: RequirementSourceDraft[] = [];
  for (const document of Array.isArray(draft.documents) ? draft.documents : []) {
    const type: RequirementSourceID = document.source === "Lark" ? "lark" : document.source === "Feishu" ? "feishu" : document.source === "Slack" ? "slack" : document.source === "DingTalk" ? "dingtalk" : document.source === "WeCom" ? "wecom" : "markdown";
    restored.push({ clientKey: `task-source-${++nextContextClientKey}`, type, document });
  }
  for (const workItem of Array.isArray(draft.workItems) ? draft.workItems : []) restored.push({ clientKey: `task-source-${++nextContextClientKey}`, type: workItemRequirementSource(workItem), workItem });
  return restored.length > 0 ? restored : draft.requirementSource ? [requirementSourceDraft(draft.requirementSource)] : [];
}
/** 已保存工作项的来源类别：provider 是持久元数据，Linear/Jira 回填成对应来源。 */
function workItemRequirementSource(item: WorkItem): RequirementSourceID {
  const provider = item.provider.trim().toLocaleLowerCase();
  if (provider === "linear") return "linear";
  if (provider === "jira") return "jira";
  return "git-issue";
}
function formatFileSize(size: number) { return size >= 1024 ? `${(size / 1024).toFixed(size >= 10 * 1024 ? 0 : 1)} KB` : `${size} B`; }
function gitIssueMetadata(uri: string, connectorProvider?: GitConnector["provider"]): Pick<WorkItem, "provider" | "key" | "title"> {
  try {
    const url = new URL(uri);
    const segments = url.pathname.split("/").filter(Boolean);
    const key = /^\d+$/.test(segments.at(-1) ?? "") ? segments.at(-1)! : "issue";
    const provider = connectorProvider === "gitlab" || url.hostname.includes("gitlab") ? "GitLab" : connectorProvider === "github" || url.hostname.includes("github") ? "GitHub" : "Git";
    return { provider, key, title: `${provider} Issue #${key}` };
  } catch {
    return { provider: "Git", key: "issue", title: "Git Issue" };
  }
}

function firstMarkdownHeading(content: string) {
  let fence: string | undefined;
  for (const rawLine of content.replace(/^\uFEFF/, "").split(/\r?\n/)) {
    const line = rawLine.trimStart();
    const marker = /^(?:```|~~~)/.exec(line)?.[0];
    if (marker) { fence = fence ? undefined : marker; continue; }
    if (fence) continue;
    const match = /^#(?:\s+|$)(.*)$/.exec(line);
    if (!match) continue;
    const title = match[1].replace(/\s+#+\s*$/, "").trim();
    if (title) return title;
  }
  return undefined;
}

function automaticNameFromSources(sources: RequirementSourceDraft[]) {
  for (const source of sources) {
    if (source.type === "markdown") {
      const title = source.suggestedTaskName?.trim() || source.document?.title.trim();
      if (title) return title;
    }
    if (isWorkItemSource(source.type) && source.workItem && source.workItem.key !== "issue" && validReference(source.workItem.uri)) return source.workItem.title.trim();
  }
  return undefined;
}

function connectorForIssue(uri: string, connectors: GitConnector[]) {
  try {
    const issueURL = new URL(uri);
    if (issueURL.protocol !== "https:" || !/^\d+$/.test(issueURL.pathname.split("/").filter(Boolean).at(-1) ?? "")) return undefined;
    return connectors.find((connector) => {
      const baseURL = new URL(connector.baseUrl);
      if (issueURL.origin !== baseURL.origin) return false;
      const basePath = baseURL.pathname.replace(/\/$/, "");
      if (basePath && issueURL.pathname !== basePath && !issueURL.pathname.startsWith(`${basePath}/`)) return false;
      const relative = issueURL.pathname.slice(basePath.length).split("/").filter(Boolean);
      return connector.provider === "github"
        ? relative.length === 4 && relative[2] === "issues"
        : relative.length >= 5 && relative.at(-3) === "-" && relative.at(-2) === "issues";
    });
  } catch {
    return undefined;
  }
}
