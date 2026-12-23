import { mcpEnvironmentKeys, mcpVariableKey, mcpVariablePrefix, mcpVariableSuffix } from "../lib/mcp-value-bindings";
import { useEffect, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { useI18n } from "../components/use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { createRequestId } from "../lib/request-id";
import { useSettingsMutation } from "../lib/settings-mutation";
import { previewMCPTools, type MCPConnection, type MCPToolPreview } from "../lib/mcp-assets-api";
import { definitionIssue, initialLocalMCP, prepareMCPDefinition, previewSource, type MCPKeyValueRow } from "./mcp-create-definition";
import { completeMCPCreation, isMCPDefinitionRejection, type MCPCreationProgress, type MCPCreationSubmission } from "./mcp-create-progress";

export function useMCPCreation() {
  const { t } = useI18n(); const navigate = useNavigate(); const { workspaceId = "" } = useParams();
  const [scope, setScope] = useState<"workspace" | "public">("workspace");
  const [source, setSource] = useState<MCPConnection>(initialLocalMCP);
  const [resourceName, setResourceName] = useState("");
  const [headers, setHeaders] = useState<MCPKeyValueRow[]>([]); const [environment, setEnvironment] = useState<MCPKeyValueRow[]>([]); const [secret, setSecret] = useState("");
  const [query, setQuery] = useState<MCPKeyValueRow[]>([]);
  const [preview, setPreview] = useState<MCPToolPreview>(); const [selected, setSelected] = useState<string[]>([]);
  const [previewing, setPreviewing] = useState(false); const [reading, setReading] = useState(false); const [saving, setSaving] = useState(false); const [error, setError] = useState<unknown>();
  const [, renderProgress] = useState(0); const generation = useRef(0); const alive = useRef(true);
  const progress = useRef<MCPCreationProgress>({ savedKeys: new Set() }); const submission = useRef<MCPCreationSubmission | undefined>(undefined);
  const submitting = useRef(false);
  const creation = useSettingsMutation({
    mutationFn: (snapshot: MCPCreationSubmission) => completeMCPCreation(t, workspaceId, snapshot, progress.current, () => { if (alive.current) renderProgress(value => value + 1); }, key => { if (!alive.current) return; if (key === "MCP_OAUTH_CLIENT_SECRET") setSecret(""); else if (key.startsWith("MCP_QUERY_")) setQuery(rows => rows.map(row => `MCP_QUERY_${row.id.replace(/[^A-Za-z0-9]/g, "").toUpperCase()}` === key ? { ...row, value: "" } : row)); else setHeaders(rows => rows.map(row => `MCP_HEADER_${row.id.replace(/[^A-Za-z0-9]/g, "").toUpperCase()}` === key ? { ...row, value: "" } : row)); }),
    meta: { feedback: { error: "inline" } },
  });
  useEffect(() => { alive.current = true; return () => { generation.current += 1; alive.current = false; }; }, []);
  const invalidate = () => { generation.current += 1; setPreview(undefined); setSelected([]); setPreviewing(false); setError(undefined); };
  const changeSource = (next: MCPConnection) => {
    invalidate(); setSource(next);
  };
  const discover = async () => {
    invalidate(); const issue = definitionIssue(source, headers, environment, secret, query, resourceName); if (issue) { setError(issue); return; }
    if (mcpEnvironmentKeys(previewSource(source, headers, environment, query).parameterBindings).length) { setError(new LocalizedError("mcp.binding.configureBeforeDiscovery")); return; }
    const request = generation.current; setPreviewing(true);
    try {
      const result = await previewMCPTools(t, { workspaceId, source: previewSource(source, headers, environment, query) }, createRequestId());
      if (request !== generation.current) return;
      setPreview(result); setSelected(result.tools.map(tool => tool.name));
    } catch (cause) { if (request === generation.current) setError(cause); }
    finally { if (request === generation.current) setPreviewing(false); }
  };
  const save = async () => {
    if (submitting.current || previewing || reading) return;
    submitting.current = true; setSaving(true); setError(undefined);
    try {
      if (!submission.current) {
        const issue = definitionIssue(source, headers, environment, secret, query, resourceName);
        if (issue) throw issue;
        if (!resourceName.trim()) throw new LocalizedError("mcp.onboarding.requiredName");
        if (!/^[a-z][a-z0-9-]{0,62}$/.test(resourceName)) throw new LocalizedError("mcp.onboarding.invalidResourceID");
        const oauth = source.auth?.type === "oauth";
        const needsEnvironment = mcpEnvironmentKeys(previewSource(source, headers, environment, query).parameterBindings).length > 0;
        let resolvedPreview = preview; let selectedTools = selected;
        if (source.type === "openapi" && !oauth && !needsEnvironment && !resolvedPreview) {
          const request = generation.current;
          resolvedPreview = await previewMCPTools(t, { workspaceId, source: previewSource(source, headers, environment, query) }, createRequestId());
          if (!alive.current || request !== generation.current) return;
          selectedTools = resolvedPreview.tools.map(tool => tool.name);
          setPreview(resolvedPreview); setSelected(selectedTools);
          if (!selectedTools.length) throw new LocalizedError("mcp.onboarding.noTools");
        }
        if (source.type !== "local_mcp" && !oauth && !needsEnvironment && (!resolvedPreview || !selectedTools.length)) throw new LocalizedError("mcp.onboarding.previewFirst");
        const publicationSource = source.type === "openapi" ? { ...source, ...resolvedPreview?.source } : source;
        if (publicationSource.type === "openapi" && publicationSource.document) delete publicationSource.documentUrl;
        const prepared = prepareMCPDefinition(publicationSource, headers, environment, secret, resourceName, source.type === "local_mcp" || oauth || needsEnvironment ? undefined : selectedTools, query);
        submission.current = { ...prepared, name: resourceName, displayName: resourceName, requestId: createRequestId(), oauth, scope };
      }
      const url = await creation.mutateAsync(submission.current);
      if (!alive.current) return;
      if (submission.current.oauth) window.location.assign(url); else navigate(url);
    } catch (cause) { if (!progress.current.asset && isMCPDefinitionRejection(cause)) { submission.current = undefined; progress.current.createKey = undefined; } if (alive.current) setError(cause); }
    finally { submitting.current = false; if (alive.current) setSaving(false); }
  };
  const changeResourceName = (name: string) => {
    const rename = (rows: MCPKeyValueRow[]) => rows.map(row => row.binding?.kind === "envRef" && row.binding.key.startsWith(mcpVariablePrefix(resourceName)) ? { ...row, binding: { ...row.binding, key: mcpVariableKey(name, mcpVariableSuffix(resourceName, row.binding.key)) } } : row);
    setHeaders(rename); setQuery(rename); setEnvironment(rename); setResourceName(name); invalidate();
  };
  const needsEnvironment = mcpEnvironmentKeys(previewSource(source, headers, environment, query).parameterBindings).length > 0;
  return { needsEnvironment, workspaceId, scope, setScope, source, resourceName, headers, query, setQuery, environment, secret, preview, selected, previewing, reading, saving, error, progress: progress.current, frozen: Boolean(submission.current), invalidate, changeSource, discover, save, setResourceName: changeResourceName, setHeaders, setEnvironment, setSecret, setSelected, setReading };
}
