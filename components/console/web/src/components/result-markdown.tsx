import { Streamdown } from "streamdown";
import { CodeFence } from "./chat-markdown";

export function ResultMarkdown({ content }: { content: string }) {
  return <div data-slot="result-markdown" className="[&_a]:text-accent [&_blockquote]:border-l-2 [&_blockquote]:border-border [&_blockquote]:pl-3 [&_code]:rounded [&_code]:bg-surface-subtle [&_code]:px-1 [&_code]:py-0.5 [&_pre]:max-w-full [&_pre]:overflow-x-auto [&_pre]:rounded-lg [&_pre]:border [&_pre]:border-border [&_pre]:bg-surface-subtle [&_pre]:p-3 [&_ul]:list-disc [&_ul]:pl-5"><Streamdown controls={false} components={{ pre: CodeFence }}>{content}</Streamdown></div>;
}
