import { activeEdition } from "../edition";
import type { PlatformResourceFormProps } from "../lib/platform-resource-draft";
import { PlatformResourceEmployee } from "./platform-resource-employee";
import { PlatformResourceSkill } from "./platform-resource-skill";
import { PlatformResourceTaskFlow } from "./platform-resource-task-flow";
import { PlatformResourceWorknode } from "./platform-resource-worknode";

export function PlatformResourceForm(props: PlatformResourceFormProps) {
  if (props.kind === "employee") return <PlatformResourceEmployee {...props} />;
  if (props.kind === "managed_agent") return activeEdition().renderPlatformManagedAgentForm(props);
  if (props.kind === "skill") return <PlatformResourceSkill {...props} />;
  if (props.kind === "flow") return <PlatformResourceTaskFlow {...props} />;
  return <PlatformResourceWorknode {...props} />;
}
