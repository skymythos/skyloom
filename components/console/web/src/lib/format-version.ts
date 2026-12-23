/** 截断超长的 `0.0.0-saved.<sha256>` 快照版本号以便界面展示。 */
export function formatDisplayVersion(version?: string): string {
  if (!version) return "";
  const match = /^(0\.0\.0-(?:saved|save))\.([0-9a-f]{12})[0-9a-f]+$/i.exec(version.trim());
  if (match) return `${match[1]}.${match[2]}`;
  return version;
}
