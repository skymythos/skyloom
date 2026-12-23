import { AgentAvatar, type AvatarIdentity } from "./agent-avatar";
import { Button } from "./ui/button";

export function ChatConversationState({
  avatarIdentity = "agent",
  title,
  description,
  actionLabel: buttonLabel,
  onAction,
}: {
  avatarIdentity?: AvatarIdentity;
  title: string;
  description: string;
  actionLabel?: string;
  onAction?: () => void;
}) {
  return (
    <section
      className="grid min-h-0 flex-1 place-items-center px-6 py-12 text-center"
      aria-live="polite"
    >
      <div className="max-w-sm">
        <AgentAvatar
          identity={avatarIdentity}
          className="mx-auto mb-4"
          state={onAction ? "error" : "connecting"}
          size={36}
          label={title}
        />
        <h1 className="text-base font-semibold text-foreground">{title}</h1>
        <p className="mt-1.5 text-sm leading-6 text-muted-foreground">
          {description}
        </p>
        {buttonLabel && onAction && (
          <Button className="mt-4" size="sm" onClick={onAction}>
            {buttonLabel}
          </Button>
        )}
      </div>
    </section>
  );
}
