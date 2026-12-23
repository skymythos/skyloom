import { Streamdown, type PluginConfig } from "streamdown";
import { code } from "@streamdown/code";
import { math } from "@streamdown/math";
import { createMermaidPlugin } from "@streamdown/mermaid";
import { parseDocument } from "yaml";
import { Badge } from "./ui/badge";
import { Disclosure } from "./ui/disclosure";
import { useI18n } from "./use-i18n";

const plugins: PluginConfig = {
  code,
  math,
  mermaid: createMermaidPlugin({
    config: { securityLevel: "strict", startOnLoad: false },
  }),
};

const frontmatterBoundary =
  /^(?:\uFEFF)?---[\t ]*\r?\n([\s\S]*?)\r?\n---[\t ]*(?:\r?\n|$)/;
const featuredMetadataKeys = new Set(["title", "tags", "updated"]);
const maxFrontmatterBytes = 64 * 1024;
const maxAliasCount = 50;

export interface KnowledgeMarkdownContent {
  body: string;
  frontmatter?: {
    raw: string;
    value: Record<string, unknown>;
  };
}

// Invalid or non-object frontmatter is intentionally left in the body. A
// document reader must never make source text disappear merely because it
// resembles a frontmatter boundary.
export function splitKnowledgeMarkdown(
  content: string,
): KnowledgeMarkdownContent {
  const match = frontmatterBoundary.exec(content);
  if (!match) return { body: content };

  if (new TextEncoder().encode(match[1]).byteLength > maxFrontmatterBytes)
    return { body: content };

  let value: unknown;
  try {
    const parsed = parseDocument(match[1], { uniqueKeys: true });
    if (parsed.errors.length > 0) return { body: content };
    value = parsed.toJS({ maxAliasCount });
  } catch {
    return { body: content };
  }
  if (!isRecord(value)) return { body: content };

  return {
    body: content.slice(match[0].length).replace(/^\r?\n/, ""),
    frontmatter: { raw: match[0], value },
  };
}

// This component is lazy-loaded by the Knowledge workspace. Keeping these
// renderers here prevents Mermaid, Shiki and KaTeX from becoming Console
// startup dependencies.
export function KnowledgeRichMarkdown({ content }: { content: string }) {
  const { t } = useI18n();
  const document = splitKnowledgeMarkdown(content);
  const metadata = document.frontmatter?.value;
  const title = textValue(metadata?.title);
  const tags = tagsValue(metadata?.tags);
  const updated = textValue(metadata?.updated);
  const hasAdditionalMetadata =
    metadata &&
    Object.entries(metadata).some(
      ([key, value]) =>
        !featuredMetadataKeys.has(key) ||
        !isRenderableFeaturedMetadata(key, value),
    );

  return (
    <div className="min-w-0 break-words text-sm leading-7 [&_h1]:mb-5 [&_h1]:text-2xl [&_h1]:font-semibold [&_h2]:mt-7 [&_h2]:mb-3 [&_h2]:text-xl [&_h2]:font-semibold [&_h3]:mt-5 [&_h3]:mb-2 [&_h3]:text-base [&_h3]:font-semibold [&_p]:my-3 [&_ul]:my-3 [&_ul]:list-disc [&_ul]:pl-6 [&_ol]:my-3 [&_ol]:list-decimal [&_ol]:pl-6 [&_pre]:max-w-full [&_pre]:overflow-x-auto [&_blockquote]:border-l-2 [&_blockquote]:border-border [&_blockquote]:pl-4 [&_blockquote]:text-muted-foreground [&_img]:max-w-full [&_a]:text-primary [&_a]:underline">
      {metadata && (
        <section
          className="mb-6 border-b border-border pb-4"
          aria-label={t("knowledge.metadata.label")}
        >
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 text-xs text-muted-foreground">
            {title && (
              <strong className="min-w-0 break-words text-sm font-semibold text-foreground">
                {title}
              </strong>
            )}
            {tags.map((tag) => (
              <Badge
                key={tag}
                className="max-w-full break-all whitespace-normal font-medium"
              >
                {tag}
              </Badge>
            ))}
            {updated && (
              <time className="max-w-full break-words">
                {t("knowledge.metadata.updated", { value: updated })}
              </time>
            )}
          </div>
          {hasAdditionalMetadata && (
            <Disclosure
              title={t("knowledge.metadata.more")}
              className="mt-3 rounded-lg bg-muted/30"
            >
              <pre className="m-0 max-h-56 overflow-auto whitespace-pre-wrap break-words font-mono text-2xs leading-5 text-muted-foreground">
                {document.frontmatter!.raw}
              </pre>
            </Disclosure>
          )}
        </section>
      )}
      <Streamdown
        mode="static"
        skipHtml
        controls={false}
        plugins={plugins}
      >
        {document.body}
      </Streamdown>
    </div>
  );
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

function textValue(value: unknown) {
  return typeof value === "string" ||
    typeof value === "number" ||
    typeof value === "boolean"
    ? String(value)
    : "";
}

function tagsValue(value: unknown) {
  const values = Array.isArray(value) ? value : [value];
  return [...new Set(values.map(textValue).filter(Boolean))];
}

function isRenderableFeaturedMetadata(key: string, value: unknown) {
  if (key === "tags") {
    const values = Array.isArray(value) ? value : [value];
    return (
      values.length > 0 && values.every((item) => Boolean(textValue(item)))
    );
  }
  return Boolean(textValue(value));
}
