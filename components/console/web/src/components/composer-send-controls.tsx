import { ArrowUp, LoaderCircle, Square } from "lucide-react";
import { Button } from "./ui/button";

export interface ComposerSendControlsProps {
  running: boolean;
  canSend: boolean;
  sending: boolean;
  stopping?: boolean;
  sendLabel: string;
  sendTitle?: string;
  stopLabel?: string;
  stopTitle?: string;
  onStop?: () => void;
}

export function ComposerSendControls({ running, canSend, sending, stopping, sendLabel, sendTitle, stopLabel, stopTitle, onStop }: ComposerSendControlsProps) {
  return <div data-slot="composer-submit-controls" className="flex shrink-0 items-center gap-1">
    {running && onStop && <Button type="button" variant="outline" size="icon" className="size-9 min-h-9" aria-label={stopLabel} title={stopTitle} disabled={stopping} aria-busy={stopping} onClick={onStop}>
      {stopping ? <LoaderCircle className="size-3.5 motion-safe:animate-spin" /> : <Square className="size-3.5 fill-current" />}
    </Button>}
    {(!running || canSend || sending) && <Button type="submit" size="icon" className="size-9 min-h-9" disabled={!canSend || sending} aria-label={sendLabel} title={sendTitle} aria-busy={sending}>
      {sending ? <LoaderCircle className="size-4 motion-safe:animate-spin" /> : <ArrowUp className="size-4" />}
    </Button>}
  </div>;
}
