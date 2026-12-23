import { lazy, Suspense, type ComponentProps } from "react";

const ChatMarkdown = lazy(() => import("./chat-markdown").then((module) => ({ default: module.ChatMarkdown })));
const KnowledgeRichMarkdown = lazy(() => import("./knowledge-rich-markdown").then((module) => ({ default: module.KnowledgeRichMarkdown })));

// 等待渲染器时保留可读正文；静态引用此轻量外壳不会将 Markdown 插件带入入口脚本。
export function LazyChatMarkdown(props: ComponentProps<typeof ChatMarkdown>) {
  return <Suspense fallback={<p className="whitespace-pre-wrap break-words" aria-busy="true">{props.content}</p>}><ChatMarkdown {...props} /></Suspense>;
}

export function LazyKnowledgeRichMarkdown(props: ComponentProps<typeof KnowledgeRichMarkdown>) {
  return <Suspense fallback={<p className="whitespace-pre-wrap break-words" aria-busy="true">{props.content}</p>}><KnowledgeRichMarkdown {...props} /></Suspense>;
}
