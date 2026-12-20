import github from "../assets/connectors/github.svg";
import githubDark from "../assets/connectors/github-dark.svg";
import gitlab from "../assets/connectors/gitlab.svg";
import { useConsolePreferences } from "./console-preferences";
import type { OrdinaryConnector } from "../pages/connector-types";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./ui/select";

export type GitConnectorEntry = Extract<OrdinaryConnector, { kind: "git" }>;

/** 标识按真实 provider 选择，不能从自托管站点名称猜测。 */
export function GitConnectorSelect({ ariaLabel, value, placeholder, entries, disabled, onChange }: { ariaLabel: string; value: string; placeholder: string; entries: GitConnectorEntry[]; disabled?: boolean; onChange: (value: string) => void }) {
  const { resolvedTheme } = useConsolePreferences();
  return <Select value={value} disabled={disabled} onValueChange={onChange}>
    <SelectTrigger aria-label={ariaLabel}><SelectValue placeholder={placeholder} /></SelectTrigger>
    <SelectContent>{entries.map(entry => <SelectItem key={entry.site.id} value={entry.site.id} textValue={entry.name}>
      <span className="flex min-w-0 items-center gap-2"><img src={entry.site.provider === "gitlab" ? gitlab : resolvedTheme === "dark" ? githubDark : github} alt="" className="size-4 shrink-0 object-contain" data-provider={entry.site.provider} /><span className="truncate">{entry.name}</span></span>
    </SelectItem>)}</SelectContent>
  </Select>;
}
