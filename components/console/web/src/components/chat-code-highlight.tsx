import { Fragment, memo, useEffect, useRef, useState } from "react";
import { createCodePlugin, type HighlightOptions, type HighlightResult, type ThemeInput } from "@streamdown/code";

// 固定的词法类别映射到 Tailwind 语义令牌；不注入 Shiki 的行内视觉样式。
const tokenStyles = [
  { scope: ["comment"], color: "#6A737D", className: "text-syntax-comment" },
  { scope: ["keyword", "storage"], color: "#D73A49", className: "text-syntax-keyword" },
  { scope: ["string"], color: "#032F62", className: "text-syntax-string" },
  { scope: ["constant", "variable.language"], color: "#005CC5", className: "text-syntax-constant" },
  { scope: ["entity.name.function", "support.function"], color: "#6F42C1", className: "text-syntax-function" },
  { scope: ["entity.name.type", "entity.name.tag", "support.type"], color: "#22863A", className: "text-syntax-type" },
];
const theme: ThemeInput = {
  name: "fusion-chat-tokens",
  type: "light",
  colors: { "editor.foreground": "#171717", "editor.background": "#FFFFFF" },
  tokenColors: tokenStyles.map(({ scope, color }) => ({ scope, settings: { foreground: color } })),
};
const highlighter = createCodePlugin({ themes: [theme, theme] });
const tokenClassNames = new Map(tokenStyles.map(({ color, className }) => [color, className]));

const STREAM_HIGHLIGHT_INTERVAL_MS = 120;

export const ChatCodeHighlight = memo(function ChatCodeHighlight({ text, language }: { text: string; language: string }) {
  const [highlight, setHighlight] = useState<{ text: string; language: string; result: HighlightResult }>();
  const lastHighlightAtRef = useRef(0);
  useEffect(() => {
    let active = true;
    const lang = language as HighlightOptions["language"];
    // 大块源码保持可读和可复制，避免同步分词阻塞聊天交互。
    if (text.length > 100_000 || !highlighter.supportsLanguage(lang)) return;
    const accept = (result: HighlightResult) => {
      // 上游按源码首尾片段缓存；验证完整文本，防止等长编辑命中旧 token。
      if (active && result.tokens.map(line => line.map(token => token.content).join("")).join("\n") === text) {
        lastHighlightAtRef.current = Date.now();
        setHighlight({ text, language, result });
      }
    };
    const run = () => {
      if (!active) return;
      lastHighlightAtRef.current = Date.now();
      const result = highlighter.highlight({ code: text, language: lang, themes: highlighter.getThemes() }, accept);
      if (result) accept(result);
    };
    const elapsed = Date.now() - lastHighlightAtRef.current;
    if (elapsed >= STREAM_HIGHLIGHT_INTERVAL_MS) {
      run();
      return () => { active = false; };
    }
    const timer = window.setTimeout(run, STREAM_HIGHLIGHT_INTERVAL_MS - elapsed);
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [text, language]);
  const canReusePrefix =
    highlight !== undefined &&
    highlight.language === language &&
    highlight.text.length > 0 &&
    text.startsWith(highlight.text);
  if (!canReusePrefix) return <>{text}</>;
  const unhighlightedTail = highlight.text === text ? null : text.slice(highlight.text.length);
  return <>
    {highlight.result.tokens.map((line, index) => <Fragment key={index}>
      {index > 0 && "\n"}{line.map((token, tokenIndex) => <span key={tokenIndex} className={tokenClassNames.get(String(token.htmlStyle?.color ?? token.color ?? "").toUpperCase())}>{token.content}</span>)}
    </Fragment>)}
    {unhighlightedTail}
  </>;
});
