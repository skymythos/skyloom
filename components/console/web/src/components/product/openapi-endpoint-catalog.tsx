import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { copyTextOrThrow } from "../../lib/clipboard";
import type { OpenApiKeyScope } from "../../lib/openapi-keys-api";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { useI18n } from "../use-i18n";
import { PageSection } from "./page";

export interface OpenApiEndpointSpec {
  method: "GET" | "POST";
  path: string;
  scope: OpenApiKeyScope;
  title: string;
  description: string;
  curlExample: string;
}

export function OpenApiEndpointCatalog({
  endpoints,
  title,
  description,
}: {
  endpoints: readonly OpenApiEndpointSpec[];
  title?: string;
  description?: string;
}) {
  const { t } = useI18n();
  const [copiedPath, setCopiedPath] = useState<string | null>(null);

  const copyCurl = async (key: string, command: string) => {
    try {
      await copyTextOrThrow(command);
      setCopiedPath(key);
    } catch {
      setCopiedPath(null);
    }
  };

  return (
    <PageSection
      title={title ?? t("openApiKeys.catalog.title")}
      description={description ?? t("openApiKeys.catalog.description")}
      variant="plain"
    >
      <div className="space-y-3">
        {endpoints.map((endpoint) => {
          const itemKey = `${endpoint.method} ${endpoint.path}`;
          const isCopied = copiedPath === itemKey;
          return (
            <div
              key={itemKey}
              className="rounded-lg border border-border bg-surface-subtle/50 p-3.5"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <Badge tone={endpoint.method === "POST" ? "warning" : "info"}>
                    {endpoint.method}
                  </Badge>
                  <code className="break-all font-mono text-xs font-semibold text-foreground">
                    {endpoint.path}
                  </code>
                </div>
                <div className="flex items-center gap-2">
                  <Badge tone="muted" aria-label={t("openApiKeys.catalog.requiredScope")}>
                    <span className="font-mono">{endpoint.scope}</span>
                  </Badge>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => void copyCurl(itemKey, endpoint.curlExample)}
                  >
                    {isCopied ? <Check className="size-3.5" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
                    {isCopied ? t("openApiKeys.catalog.copied") : t("openApiKeys.catalog.copyCurl")}
                  </Button>
                </div>
              </div>
              <p className="mt-2 text-xs font-medium text-foreground">{endpoint.title}</p>
              <p className="mt-0.5 text-xs leading-5 text-muted-foreground">{endpoint.description}</p>
              <pre className="mt-2.5 overflow-x-auto rounded-md border border-border bg-background p-2.5 font-mono text-xs leading-5 text-foreground">
                <code>{endpoint.curlExample}</code>
              </pre>
            </div>
          );
        })}
      </div>
    </PageSection>
  );
}
