import { useI18n } from "./use-i18n";
import { Children, createElement, isValidElement, memo, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { Streamdown, defaultRemarkPlugins, defaultRehypePlugins, type Components } from "streamdown";
import { ChatCopyButton } from "./chat-message-presentation";
import { ChatCodeHighlight } from "./chat-code-highlight";
import { Button } from "./ui/button";
import { Table } from "./ui/table";
import { DisclosureRoot, DisclosureTrigger, DisclosureContent } from "./ui/disclosure";
import { useChatFileNavigation, useChatImagePreviewContext, useChatInternalLinkNavigation, type ChatImagePreviewContextValue } from "./chat-file-navigation";
import { ChatImageAttachment } from "./session-image-preview";
import type { ChatFileTarget } from "../lib/chat-file-target";
import { extractChatImageTargets, parseChatFileHref, remarkChatFiles, rehypeChatFiles } from "../lib/remark-chat-files";
import { resolveExplicitImageScope } from "../lib/session-image-preview";
import type { ConversationFileScope } from "../lib/types";

function InternalAwareLink(props: unknown) {
  const { href, children } = props as { href?: string; children?: ReactNode };
  const openInternalLink = useChatInternalLinkNavigation();
  if (href && openInternalLink) {
    return (
      <Button asChild variant="link" size="inline" className="inline whitespace-normal break-all text-chat font-normal text-info">
        <a
          href={href}
          onClick={(event) => {
            if (openInternalLink(href)) event.preventDefault();
          }}
        >
          {children}
        </a>
      </Button>
    );
  }
  return <a href={href} target="_blank" rel="noopener noreferrer">{children}</a>;
}

function ResolvedChatImageAttachment({
  target,
  alt,
  imagePreview,
  fallbackMode,
  inline = false,
  label,
  onOpenInFiles,
}: {
  target: ChatFileTarget;
  alt?: string;
  imagePreview: ChatImagePreviewContextValue;
  fallbackMode: "label" | "hide";
  inline?: boolean;
  label?: string;
  onOpenInFiles?: () => void;
}) {
  const explicitScope = resolveExplicitImageScope(target.path);
  const [resolved, setResolved] = useState<{ scope: ConversationFileScope; path: string } | null | undefined>(() =>
    explicitScope ?? undefined,
  );
  const [visible, setVisible] = useState(() => Boolean(explicitScope) || typeof IntersectionObserver === "undefined");
  const sentinelRef = useRef<HTMLSpanElement | null>(null);

  useEffect(() => {
    setResolved(explicitScope ?? undefined);
  }, [explicitScope?.scope, explicitScope?.path, target.path, imagePreview.workspaceId, imagePreview.conversationId]);

  useEffect(() => {
    if (explicitScope || visible || typeof IntersectionObserver === "undefined") {
      if (!visible) setVisible(true);
      return;
    }
    const node = sentinelRef.current;
    if (!node) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setVisible(true);
          observer.disconnect();
        }
      },
      { rootMargin: "200px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [explicitScope, visible]);

  useEffect(() => {
    if (explicitScope || !imagePreview.enabled || !visible) return;
    if (!imagePreview.resolveTarget) {
      setResolved(null);
      return;
    }
    let active = true;
    void imagePreview.resolveTarget(target).then((match) => {
      if (!active) return;
      setResolved(match ? { scope: match.scope, path: match.path } : null);
    });
    return () => { active = false; };
  }, [explicitScope, visible, imagePreview, target]);

  if (resolved === null) {
    if (fallbackMode === "hide") return null;
    if (inline && onOpenInFiles) {
      return (
        <Button type="button" variant="link" size="inline" className="inline whitespace-normal break-all text-chat font-normal text-info" onClick={onOpenInFiles}>
          {label ?? alt ?? target.path}
        </Button>
      );
    }
    return <span className="break-all">{label ?? alt ?? target.path}</span>;
  }

  if (!resolved) {
    if (fallbackMode === "hide") {
      return <span ref={sentinelRef} className="inline-block size-0 overflow-hidden" aria-hidden="true" />;
    }
    return <span ref={sentinelRef} className="break-all">{label ?? alt ?? target.path}</span>;
  }

  return (
    <ChatImageAttachment
      workspaceId={imagePreview.workspaceId}
      conversationId={imagePreview.conversationId}
      scope={resolved.scope}
      path={resolved.path}
      alt={alt}
      label={label ?? target.path}
      enabled={imagePreview.enabled}
      fallbackMode={fallbackMode}
      inline={inline}
      readFile={imagePreview.readFile}
      onOpenInFiles={onOpenInFiles}
    />
  );
}

function FileImage(props: unknown) {
  const { src, alt } = props as { src?: string; alt?: string };
  const navigate = useChatFileNavigation();
  const imagePreview = useChatImagePreviewContext();
  const target = src ? parseChatFileHref(src) : undefined;
  if (!target) {
    return <img src={src} alt={alt ?? ""} />;
  }
  const openInFiles = navigate ? () => { void navigate(target); } : undefined;
  if (!imagePreview?.enabled) {
    if (openInFiles) {
      return (
        <Button type="button" variant="link" size="inline" className="inline whitespace-normal break-all text-chat font-normal text-info" onClick={openInFiles}>
          {alt || target.path}
        </Button>
      );
    }
    return <span className="break-all">{alt || target.path}</span>;
  }
  return (
    <ResolvedChatImageAttachment
      target={target}
      alt={alt}
      label={alt || target.path}
      imagePreview={imagePreview}
      fallbackMode="label"
      inline
      onOpenInFiles={openInFiles}
    />
  );
}

function FileLink(props: unknown) {
  const { href, children } = props as { href: string; children?: ReactNode };
  const { t, formatError } = useI18n();
  const navigate = useChatFileNavigation();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>();
  const target = parseChatFileHref(href);
  return <><Button asChild variant="link" size="inline" className="inline whitespace-normal break-all text-chat font-normal text-info"><a href={href} aria-busy={pending || undefined} title={t("chat.sessionFilesPanel.openFile", { value1: target?.path ?? "" })} onClick={event => {
    event.preventDefault();
    if (!navigate || !target || pending) return;
    setError(undefined); setPending(true);
    void navigate(target).catch(setError).finally(() => setPending(false));
  }}>{children}</a></Button>{error !== undefined && <span role="alert" className="ml-2 text-sm text-destructive">{formatError(error, "chat.sessionFilesPanel.unableToReadFilePleaseTryAgain")}</span>}</>;
}

export function CodeFence(propsValue: unknown) {
  const { t } = useI18n();
  const { children } = propsValue as { children?: ReactNode };
  const child = Children.toArray(children as ReactNode).find(isValidElement);
  const props = child?.props as { children?: ReactNode; className?: string } | undefined;
  const text = String(props?.children ?? "").replace(/\n$/, "");
  const language = props?.className?.match(/language-([^\s]+)/)?.[1] ?? "code";
  const lineCount = text ? text.split("\n").length : 0;
  const isDiff = /^(diff|patch)$/i.test(language);
  const [open, setOpen] = useState(() => !isDiff);
  const additions = isDiff ? text.split("\n").filter(line => line.startsWith("+") && !line.startsWith("+++")).length : 0;
  const deletions = isDiff ? text.split("\n").filter(line => line.startsWith("-") && !line.startsWith("---")).length : 0;
  return <DisclosureRoot open={open} onOpenChange={setOpen} data-slot="chat-code-block" className="my-5 min-w-0 overflow-hidden rounded-xl bg-muted">
    <div className="flex min-w-0 items-center justify-between gap-2 px-2 py-1 text-xs text-muted-foreground">
      <DisclosureTrigger asChild>
        <Button variant="ghost" size="sm" className="group shrink truncate" aria-label={open ? t("chat.chatMarkdown.collapseCodeBlock") : t("chat.chatMarkdown.expandCodeBlock")}>
          <ChevronRight aria-hidden="true" size={14} className="shrink-0 transition-transform group-data-[state=open]:rotate-90 motion-reduce:transition-none" />
          <span className="truncate font-mono font-normal" title={language}>{language}</span>
        </Button>
      </DisclosureTrigger>
      <div className="flex shrink-0 items-center gap-2">{isDiff && <span className="font-mono"><span className="text-success">+{additions}</span> <span className="text-destructive">-{deletions}</span></span>}<span>{t("chat.chatMarkdown.lines", { value1: lineCount })}</span><ChatCopyButton text={text} label={t("chat.chatMarkdown.copyCode")} /></div>
    </div>
    <DisclosureContent>
      <pre className="m-0 max-w-full overflow-x-auto whitespace-pre px-4 pt-1 pb-4 font-mono text-chat leading-6" tabIndex={0} aria-label={t("chat.chatMarkdown.code", { value1: language })}><code><ChatCodeHighlight text={text} language={language} /></code></pre>
    </DisclosureContent>
  </DisclosureRoot>;
}
const components: Components = {
  "chat-file-link": FileLink,
  "chat-file-image": FileImage,
  pre: CodeFence,
  table: (props: unknown) => <Table stickyColumns="none" containerClassName="my-5" className="w-full border-collapse text-left text-chat">{(props as { children?: ReactNode }).children}</Table>,
  th: (props: unknown) => <th className="border-b border-border px-3 py-2 font-semibold">{(props as { children?: ReactNode }).children}</th>,
  td: (props: unknown) => <td className="border-b border-border px-3 py-2">{(props as { children?: ReactNode }).children}</td>,
  code: ({ children }) => <code className="rounded bg-muted px-1 py-0.5 font-mono text-chat">{children}</code>,
};

// 嵌入详情分区时下移正文标题，不让指令里的 h1 抢占页面标题语义。
const sectionHeadings: Components = Object.fromEntries([1, 2, 3, 4, 5, 6].map(level => [
  `h${level}`,
  ({ children }: { children?: ReactNode }) => createElement(`h${Math.min(level + 2, 6)}`, { className: "mt-6 mb-2 text-sm font-semibold" }, children),
]));
const sectionComponents = { ...components, ...sectionHeadings };
const fileRemarkPlugins = [...Object.values(defaultRemarkPlugins), remarkChatFiles];
const fileRehypePlugins = [...Object.values(defaultRehypePlugins), rehypeChatFiles];

export const ChatMarkdown = memo(function ChatMarkdown({ content, headingOffset = 0, streaming = false }: { content: string; headingOffset?: 0 | 2; streaming?: boolean }) {
  const { t } = useI18n();
  const navigate = useChatFileNavigation();
  const imagePreview = useChatImagePreviewContext();
  const openInternalLink = useChatInternalLinkNavigation();
  // 流式消息挂载后保持 block 分块模式，避免流式结束切回 static 时卸载重挂已折叠代码块。
  const stickyStreamingRef = useRef(streaming);
  if (streaming) stickyStreamingRef.current = true;
  const mode = stickyStreamingRef.current ? "streaming" : "static";
  const resolvedComponents = useMemo(() => {
    const withLink = openInternalLink ? { ...components, a: InternalAwareLink } : components;
    return headingOffset === 2 ? { ...withLink, ...sectionHeadings } : withLink;
  }, [headingOffset, openInternalLink]);
  const hasFilePlugins = Boolean(navigate || imagePreview?.enabled);
  const imageTargets = useMemo(
    () => (imagePreview?.enabled && !streaming ? extractChatImageTargets(content) : []),
    [content, imagePreview?.enabled, streaming],
  );
  return <div data-slot="chat-markdown" className="min-w-0 break-words text-chat text-foreground [&_a]:underline [&_a]:underline-offset-4 [&_blockquote]:border-l-2 [&_blockquote]:border-border [&_blockquote]:pl-4 [&_blockquote]:text-muted-foreground [&_h1]:mt-7 [&_h1]:text-chat-h1 [&_h2]:mt-6 [&_h2]:text-chat-h2 [&_h3]:mt-5 [&_h3]:text-chat-h3 [&_li]:my-1 [&_ol]:list-decimal [&_ol]:pl-6 [&_ul]:list-disc [&_ul]:pl-6 [&_li>p]:my-0 [&_p]:my-3 [&_hr]:my-6 [&_hr]:border-border">
    <Streamdown key={headingOffset} mode={mode} isAnimating={streaming} parseIncompleteMarkdown={streaming} components={resolvedComponents} controls={false} remarkPlugins={hasFilePlugins ? fileRemarkPlugins : undefined} rehypePlugins={hasFilePlugins ? fileRehypePlugins : undefined}>{content}</Streamdown>
    {imagePreview?.enabled && !streaming && imageTargets.length > 0 && (
      <div
        data-slot="chat-markdown-image-previews"
        aria-label={t("chat.imagePreview.imageAttachments")}
        className="mt-3 flex flex-wrap gap-2 empty:hidden"
      >
        {imageTargets.map((target) => (
          <ResolvedChatImageAttachment
            key={target.path}
            target={target}
            imagePreview={imagePreview}
            fallbackMode="hide"
            onOpenInFiles={navigate ? () => { void navigate(target); } : undefined}
          />
        ))}
      </div>
    )}
  </div>;
});
