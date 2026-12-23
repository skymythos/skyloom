import { Disclosure } from "../components/ui/disclosure";
import { Badge } from "../components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import type { MCPToolDefinition } from "../lib/mcp-assets-api";

const constraintKeys = [
  "enum", "const", "default", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum",
  "multipleOf", "minLength", "maxLength", "pattern", "format", "minItems", "maxItems",
  "uniqueItems", "minProperties", "maxProperties",
] as const;

const unsupportedKeywords = [
  "$ref", "allOf", "anyOf", "oneOf", "if", "then", "else", "not",
  "dependencies", "dependentRequired", "dependentSchemas",
];

function executionLabel(tool: MCPToolDefinition): string {
  const method = tool.execution?.method?.toUpperCase();
  const path = tool.execution?.path;
  if (method && path) return `${method} ${path}`;
  if (tool.execution?.type) return `${tool.execution.type}${tool.execution.toolName ? ` · ${tool.execution.toolName}` : ""}`;
  return `MCP tools/call · ${tool.name}`;
}

/** 展示 Gateway 返回的工具合同；支持常规 Tabs 与工作台 Req/Resp 上下分段视图。 */
export function MCPToolDefinitionView({
  tool,
  inputView = "schema",
  scrollMode = "bounded",
  layout = "tabs",
}: {
  tool: MCPToolDefinition;
  inputView?: "schema" | "parameters";
  scrollMode?: "bounded" | "parent";
  layout?: "tabs" | "workbench";
}) {
  if (layout === "workbench") {
    return <WorkbenchToolDefinition tool={tool} scrollMode={scrollMode} />;
  }
  return <TabbedToolDefinition tool={tool} inputView={inputView} scrollMode={scrollMode} />;
}

function TabbedToolDefinition({ tool, inputView, scrollMode }: { tool: MCPToolDefinition; inputView: "schema" | "parameters"; scrollMode: "bounded" | "parent" }) {
  const { t } = useI18n();
  const panes = [
    { key: "input", title: t("mcp.marketplaceMcpAssetDetail.inputParameters"), value: tool.inputSchema },
    { key: "output", title: t("mcp.marketplaceMcpAssetDetail.outputStructure"), value: tool.outputSchema },
    { key: "execution", title: t("mcp.tools.execution"), value: tool.execution },
    { key: "raw", title: t("mcp.marketplaceMcpAssetDetail.completeDefinition"), value: tool },
  ];
  return (
    <div className="grid min-w-0 gap-4">
      <div>
        <h3 className={`break-all font-mono font-semibold ${inputView === "parameters" ? "text-base" : "text-sm"}`}>{tool.name}</h3>
        <p className={`mt-2 max-w-3xl break-words whitespace-pre-wrap leading-6 text-muted-foreground ${inputView === "parameters" ? "text-sm" : "text-xs"}`}>
          {tool.description || t("mcp.marketplaceMcpAssetDetail.noToolDescription")}
        </p>
      </div>
      <Tabs defaultValue="input">
        <TabsList variant="underline" aria-label={t("mcp.marketplaceMcpAssetDetail.toolDefinition")}>
          {panes.map((pane) => <TabsTrigger variant="underline" key={pane.key} value={pane.key}>{pane.title}</TabsTrigger>)}
        </TabsList>
        {panes.map((pane) => (
          <TabsContent key={pane.key} value={pane.key}>
            {pane.key === "input" && inputView === "parameters" ? (
              <SchemaFieldsTable schema={tool.inputSchema} scrollMode={scrollMode} tableLabel={t("mcp.marketplaceMcpAssetDetail.inputParameters")} emptyText={t("mcp.tools.noNamedParameters")} overviewText={t("mcp.tools.parameterOverview")} rawTitle={t("mcp.tools.rawInputSchema")} />
            ) : (
              <pre className={`${scrollMode === "bounded" ? "max-h-80 overflow-auto" : "overflow-x-auto"} max-w-full bg-muted/40 p-4 font-mono text-xs leading-6`}>
                {pane.value ? JSON.stringify(pane.value, null, 2) : pane.key === "execution" ? t("mcp.tools.noExecution") : t("mcp.marketplaceMcpAssetDetail.theServiceDeclaresNoOutputStructure")}
              </pre>
            )}
          </TabsContent>
        ))}
      </Tabs>
    </div>
  );
}

function WorkbenchToolDefinition({ tool, scrollMode }: { tool: MCPToolDefinition; scrollMode: "bounded" | "parent" }) {
  const { t } = useI18n();
  const preClass = `${scrollMode === "bounded" ? "max-h-80 overflow-auto" : "overflow-x-auto"} max-w-full rounded-lg bg-muted/40 p-4 font-mono text-xs leading-6`;
  return (
    <div className="grid min-w-0 gap-5">
      <Tabs defaultValue="contract" className="grid min-w-0 gap-4">
        <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border pb-4">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="break-all font-mono text-base font-semibold">{tool.name}</h3>
              <Badge tone="muted">{executionLabel(tool)}</Badge>
            </div>
            <p className="mt-2 max-w-3xl break-words whitespace-pre-wrap text-sm leading-6 text-muted-foreground">
              {tool.description || t("mcp.marketplaceMcpAssetDetail.noToolDescription")}
            </p>
          </div>
          <TabsList aria-label={t("mcp.marketplaceMcpAssetDetail.toolDefinition")} className="shrink-0">
            <TabsTrigger value="contract">{t("mcp.tools.structuredContract")}</TabsTrigger>
            <TabsTrigger value="raw">{t("mcp.marketplaceMcpAssetDetail.completeDefinition")}</TabsTrigger>
          </TabsList>
        </div>

        <TabsContent value="contract" className="grid min-w-0 gap-6">
          <section className="grid min-w-0 gap-3" aria-label={t("mcp.marketplaceMcpAssetDetail.inputParameters")}>
            <div className="flex items-center gap-2">
              <h4 className="text-xs font-semibold text-foreground">{t("mcp.marketplaceMcpAssetDetail.inputParameters")}</h4>
              <Badge tone="info">{t("mcp.tools.requestTag")}</Badge>
            </div>
            <SchemaFieldsTable
              schema={tool.inputSchema}
              scrollMode={scrollMode}
              tableLabel={t("mcp.marketplaceMcpAssetDetail.inputParameters")}
              emptyText={t("mcp.tools.noNamedParameters")}
              overviewText={t("mcp.tools.parameterOverview")}
              rawTitle={t("mcp.tools.rawInputSchema")}
            />
          </section>

          <section className="grid min-w-0 gap-3 border-t border-border pt-5" aria-label={t("mcp.marketplaceMcpAssetDetail.outputStructure")}>
            <div className="flex items-center gap-2">
              <h4 className="text-xs font-semibold text-foreground">{t("mcp.marketplaceMcpAssetDetail.outputStructure")}</h4>
              <Badge tone="success">{t("mcp.tools.responseTag")}</Badge>
            </div>
            {tool.outputSchema ? (
              <SchemaFieldsTable
                schema={tool.outputSchema}
                scrollMode={scrollMode}
                tableLabel={t("mcp.marketplaceMcpAssetDetail.outputStructure")}
                emptyText={t("mcp.tools.noNamedOutputFields")}
                overviewText={t("mcp.tools.outputOverview")}
                rawTitle={t("mcp.tools.rawOutputSchema")}
              />
            ) : (
              <p className="rounded-lg border border-border bg-muted/20 px-4 py-3 text-xs text-muted-foreground">
                {t("mcp.marketplaceMcpAssetDetail.theServiceDeclaresNoOutputStructure")}
              </p>
            )}
          </section>
        </TabsContent>

        <TabsContent value="raw">
          <pre className={preClass}>{JSON.stringify(tool, null, 2)}</pre>
        </TabsContent>
      </Tabs>
    </div>
  );
}

function SchemaFieldsTable({ schema, scrollMode, tableLabel, emptyText, overviewText, rawTitle }: {
  schema: Record<string, unknown>; scrollMode: "bounded" | "parent"; tableLabel: string; emptyText: string; overviewText: string; rawTitle: string;
}) {
  const { t } = useI18n();
  const properties = schema.properties;
  const invalidRequired = schema.required !== undefined && (!Array.isArray(schema.required) || schema.required.some((value) => typeof value !== "string"));
  const preClass = `${scrollMode === "bounded" ? "max-h-80 overflow-auto" : "overflow-x-auto"} max-w-full bg-muted/40 p-4 font-mono text-xs leading-6`;
  if (!isRecord(properties) || schema.type !== "object" || invalidRequired || unsupportedKeywords.some((key) => key in schema)) {
    return <pre className={preClass}>{JSON.stringify(schema, null, 2)}</pre>;
  }
  const required = Array.isArray(schema.required) ? schema.required : [];
  return (
    <div className="grid min-w-0 gap-3">
      {Object.keys(properties).length === 0 ? (
        <p className="text-xs text-muted-foreground">{emptyText}</p>
      ) : (
        <Table aria-label={tableLabel} className="table-fixed text-xs">
          <TableHeader>
            <TableRow>
              <TableHead className="w-1/4">{t("mcp.tools.parameterName")}</TableHead>
              <TableHead className="w-28">{t("mcp.tools.parameterType")}</TableHead>
              <TableHead className="w-16">{t("mcp.tools.parameterRequired")}</TableHead>
              <TableHead>{t("mcp.tools.parameterDescription")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {Object.entries(properties).map(([name, value]) => <SchemaFieldRow key={name} name={name} value={value} isRequired={required.includes(name)} />)}
          </TableBody>
        </Table>
      )}
      <p className="text-xs text-muted-foreground">{overviewText}</p>
      <Disclosure title={rawTitle}><pre className={preClass}>{JSON.stringify(schema, null, 2)}</pre></Disclosure>
    </div>
  );
}

function SchemaFieldRow({ name, value, isRequired }: { name: string; value: unknown; isRequired: boolean }) {
  const { t } = useI18n();
  const field = isRecord(value) ? value : {};
  const types = ["$ref", "allOf", "anyOf", "oneOf", "if", "then", "else", "not"].some((key) => key in field)
    ? undefined
    : Array.isArray(field.type)
      ? field.type.filter((type) => typeof type === "string").join(" | ")
      : field.type;
  const constraints = constraintKeys.filter((key) => Object.prototype.hasOwnProperty.call(field, key));
  return (
    <TableRow>
      <TableCell className="break-all font-mono whitespace-normal">{name}</TableCell>
      <TableCell className="break-words whitespace-normal">{typeof types === "string" ? types : t("mcp.tools.schemaDetails")}</TableCell>
      <TableCell>{isRequired ? t("mcp.tools.parameterYes") : t("mcp.tools.parameterNo")}</TableCell>
      <TableCell className="break-words whitespace-normal text-muted-foreground">
        {typeof field.description === "string" ? field.description : !constraints.length && "—"}
        {constraints.length > 0 && (
          <div className="flex flex-wrap gap-x-3 gap-y-1 font-mono">
            {constraints.map((key) => <span key={key} className="max-w-full break-all">{key}: {JSON.stringify(field[key])}</span>)}
          </div>
        )}
      </TableCell>
    </TableRow>
  );
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
