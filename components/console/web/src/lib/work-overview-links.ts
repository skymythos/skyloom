/** Task 详情保留原工作区及编号。 */
export function sourceWorkHref(workspaceId: string, item: { source: "task"; id: string }) {
  return `/w/${encodeURIComponent(workspaceId)}/tasks/${encodeURIComponent(item.id)}`;
}
