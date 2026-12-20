import { MonacoFileViewer } from "./monaco-file-viewer";
import { useConsolePreferences } from "./console-preferences";

// Monaco is only needed for source and version-diff views, not normal document
// reading. The workspace loads this component lazily.
export function KnowledgeMonacoPreview({ path, value }: { path: string; value: string }) {
  const { resolvedTheme } = useConsolePreferences();
  return <MonacoFileViewer path={path} language="markdown" value={value} theme={resolvedTheme} />;
}
