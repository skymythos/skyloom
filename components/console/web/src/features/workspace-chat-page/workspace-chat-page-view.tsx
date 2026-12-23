import type { ComponentProps, ReactNode } from "react";
import { WorkspaceChatConversationPane } from "./workspace-chat-conversation-pane";
import { buildWorkspaceInteractionBoundary, resolveWorkspaceChatEarlyReturn, WorkspaceChatShellView } from "./workspace-chat-shell-entry";
import type { ChatProjectThread } from "../../api/chat-projects";
import type { ThreadChatHeader, ThreadChatInfo } from "../../components/project-thread-detail";
import type { ChatFileEntry, ThreadChatContext } from "../workspace-chat/workspace-chat-thread-shell";
import type { ChatSourceAnchor } from "../workspace-chat/use-workspace-chat-timeline";

type ConversationPaneProps = ComponentProps<typeof WorkspaceChatConversationPane>;
type ShellViewProps = Omit<
  ComponentProps<typeof WorkspaceChatShellView>,
  "renderWorkspace" | "renderConversationPane" | "renderThreadChat"
>;
type BoundaryInput = Omit<Parameters<typeof buildWorkspaceInteractionBoundary>[0], "content">;
type EarlyReturnInput = Omit<Parameters<typeof resolveWorkspaceChatEarlyReturn>[0], "renderConversationPane">;

export interface RenderWorkspaceChatViewInput {
  conversationPane: Omit<ConversationPaneProps, "children">;
  boundary: BoundaryInput;
  earlyReturn: EarlyReturnInput;
  shell: ShellViewProps;
  threadRender: {
    workspaceId: string;
    executionEnvironmentScope: string;
    fileEntry?: ChatFileEntry;
    sourceTargetId?: string;
    sourceAnchor?: ChatSourceAnchor;
    renderPane: (props: {
      thread: ChatProjectThread;
      header: ThreadChatHeader;
      info: ThreadChatInfo;
      workspaceView: boolean;
      onWorkspaceViewChange: (open: boolean) => void;
      onOpenWorkspace: () => void;
      fileEntry?: ChatFileEntry;
      sourceAnchor?: ChatSourceAnchor;
    }) => ReactNode;
  };
}

export function renderWorkspaceChatView(input: RenderWorkspaceChatViewInput): ReactNode {
  const renderConversationPane: ShellViewProps & { _fn?: (inspector?: ReactNode) => ReactNode } extends never
    ? never
    : (sessionInspector?: ReactNode) => ReactNode = (sessionInspector) => (
    <WorkspaceChatConversationPane {...input.conversationPane} sessionInspector={sessionInspector} />
  );
  const renderWorkspace = (content: ReactNode) => buildWorkspaceInteractionBoundary({ ...input.boundary, content });
  const early = resolveWorkspaceChatEarlyReturn({ ...input.earlyReturn, renderConversationPane });
  if (early) return early;

  const { workspaceId, executionEnvironmentScope, fileEntry, sourceTargetId, sourceAnchor, renderPane } = input.threadRender;
  return (
    <WorkspaceChatShellView
      {...input.shell}
      renderWorkspace={renderWorkspace}
      renderConversationPane={renderConversationPane}
      renderThreadChat={(target, header, info, workspace, onWorkspaceChange) =>
        renderPane({
          thread: target,
          fileEntry: fileEntry?.targetId === target.id ? fileEntry : undefined,
          sourceAnchor: sourceTargetId === target.id ? sourceAnchor : undefined,
          header,
          info,
          workspaceView: workspace,
          onWorkspaceViewChange: onWorkspaceChange,
          onOpenWorkspace: () => onWorkspaceChange(true),
        })
      }
    />
  );
}
