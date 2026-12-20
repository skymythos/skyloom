import { parseExecutionEnvironment } from "./execution-environment";

export interface ChatLocation {
  mode?: "assistant" | "agent";
  environment?: string;
  conversation?: string;
  project?: string;
  thread?: string;
  message?: string;
  turn?: string;
  groupChat?: string;
  topic?: string;
  new?: "1";
  draft?: string;
  projectRole?: "discussion";
  view?: "archived";
}

/** 聊天位置只保存可直接访问的对象和锚点；输入、候选与浮卡由各自草稿管理。 */
export function readChatLocation(params: URLSearchParams): ChatLocation {
  const mode = params.get("mode");
  const location: ChatLocation = {};
  if (mode === "assistant" || mode === "agent") location.mode = mode;
  if (params.get("groupChat")) {
    location.groupChat = params.get("groupChat")!;
    if (params.get("topic")) location.topic = params.get("topic")!;
    return location;
  }
  const environment = parseExecutionEnvironment(params.get("environment"));
  if (mode !== "assistant" && environment.kind === "machine") location.environment = `machine:${environment.machineId}`;
  if (mode === "agent" && params.get("view") === "archived") {
    location.view = "archived";
    return location;
  }
  for (const key of ["conversation", "project"] as const) {
    if (params.get(key)) location[key] = params.get(key)!;
  }
  if (location.conversation) {
    for (const key of ["thread", "message", "turn"] as const) {
      if (params.get(key)) location[key] = params.get(key)!;
    }
  } else {
    if (params.get("new") === "1") location.new = "1";
    if (location.new && mode === "agent" && !location.project && params.get("draft")) location.draft = params.get("draft")!;
    if (location.project && params.get("projectRole") === "discussion") location.projectRole = "discussion";
  }
  return location;
}

export function chatLocationHref(workspaceId: string, location: ChatLocation): string {
  const params = new URLSearchParams();
  for (const key of ["mode", "view", "conversation", "new", "draft", "environment", "project", "thread", "message", "turn", "groupChat", "topic", "projectRole"] as const) {
    if (location[key]) params.set(key, location[key]);
  }
  const query = params.toString();
  return `/w/${encodeURIComponent(workspaceId)}/chat${query ? `?${query}` : ""}`;
}
