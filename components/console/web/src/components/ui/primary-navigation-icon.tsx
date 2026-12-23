import { useSyncExternalStore, type ComponentType, type ReactNode } from "react";
import { AgentAvatar } from "../agent-avatar";

export type PrimaryNavigationMotion =
  | "skybot"
  | "inbox"
  | "employees"
  | "managedAgents"
  | "automations"
  | "automation"
  | "knowledge"
  | "marketplace"
  | "machines"
  | "environments"
  | "connectors"
  | "observability"
  | "team"
  | "platform";

const motionQuery = "(prefers-reduced-motion: reduce)";
function subscribeMotion(listener: () => void) {
  const media = window.matchMedia(motionQuery);
  media.addEventListener("change", listener);
  return () => media.removeEventListener("change", listener);
}

function SkybotIcon({ active }: { active: boolean }) {
  const reduced = useSyncExternalStore(subscribeMotion, () => window.matchMedia(motionQuery).matches, () => true);
  return <AgentAvatar state={active ? "searching" : "idle"} animated={active && !reduced} size="100%" className="size-full" />;
}

function Scene({ kind, children }: { kind: PrimaryNavigationMotion; children: ReactNode }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.65"
      strokeLinecap="round"
      strokeLinejoin="round"
      className="size-full"
      data-motion-scene={kind}
    >
      {children}
    </svg>
  );
}

function InboxIcon({ active }: { active: boolean }) {
  const opacity = active ? 0.16 : 0.08;
  return (
    <Scene kind="inbox">
      <path d="M3 13l2.2-6.6A2 2 0 0 1 7.1 5h9.8a2 2 0 0 1 1.9 1.4L21 13v4.5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V13Z" fill="currentColor" fillOpacity={opacity} />
      <path d="M3 13h5.2l1.6 2.2h4.4L15.8 13H21" />
    </Scene>
  );
}

function EmployeesIcon({ active }: { active: boolean }) {
  const opacity = active ? 0.16 : 0.08;
  return (
    <Scene kind="employees">
      <path d="M16 20v-1.8a3.8 3.8 0 0 0-3.8-3.8H6.8A3.8 3.8 0 0 0 3 18.2V20" fill="currentColor" fillOpacity={opacity} />
      <circle cx="9.5" cy="8.5" r="3.5" fill="currentColor" fillOpacity={opacity} />
      <path d="M18.5 3.5l.65 1.85L21 6l-1.85.65L18.5 8.5l-.65-1.85L16 6l1.85-.65L18.5 3.5Z" fill="currentColor" fillOpacity={0.35} />
    </Scene>
  );
}

function ManagedAgentsIcon({ active }: { active: boolean }) {
  const opacity = active ? 0.18 : 0.08;
  return (
    <Scene kind="managedAgents">
      <rect x="6" y="6" width="12" height="12" rx="3" fill="currentColor" fillOpacity={opacity} />
      <circle cx="12" cy="12" r="2.2" fill="currentColor" fillOpacity={active ? 0.9 : 0.45} />
      <path d="M9 3v3M15 3v3M9 18v3M15 18v3M3 9h3M3 15h3M18 9h3M18 15h3" />
    </Scene>
  );
}

function AutomationsIcon({ active }: { active: boolean }) {
  return (
    <Scene kind="automations">
      <path d="M13 2.5L4.5 13.5h6.5L10 21.5l8.5-11H12L13 2.5Z" fill="currentColor" fillOpacity={active ? 0.18 : 0.09} />
    </Scene>
  );
}

function KnowledgeIcon({ active }: { active: boolean }) {
  return (
    <Scene kind="knowledge">
      <path
        d="M12 6.5c-1.8-1.4-4.5-2-7.5-1.5A1.5 1.5 0 0 0 3 6.5v11.3a1.2 1.2 0 0 0 1.4 1.2c2.8-.4 5.4.1 7.6 1.5 2.2-1.4 4.8-1.9 7.6-1.5a1.2 1.2 0 0 0 1.4-1.2V6.5a1.5 1.5 0 0 0-1.5-1.5c-3-.5-5.7.1-7.5 1.5Z"
        fill="currentColor"
        fillOpacity={active ? 0.16 : 0.08}
      />
      <path d="M12 6.5v14" />
    </Scene>
  );
}

function MarketplaceIcon({ active }: { active: boolean }) {
  const opacity = active ? 0.18 : 0.08;
  return (
    <Scene kind="marketplace">
      <rect x="3.5" y="3.5" width="7" height="7" rx="1.8" fill="currentColor" fillOpacity={opacity} />
      <rect x="3.5" y="13.5" width="7" height="7" rx="1.8" fill="currentColor" fillOpacity={opacity} />
      <rect x="13.5" y="13.5" width="7" height="7" rx="1.8" fill="currentColor" fillOpacity={opacity} />
      <rect x="14.2" y="4.2" width="6" height="6" rx="1.5" transform="rotate(14 17.2 7.2)" fill="currentColor" fillOpacity={0.28} />
    </Scene>
  );
}

function MachinesIcon({ active }: { active: boolean }) {
  return (
    <Scene kind="machines">
      <rect x="3" y="4.5" width="18" height="12.5" rx="2.2" fill="currentColor" fillOpacity={active ? 0.16 : 0.08} />
      <path d="M8.5 9.5l2.5 2-2.5 2M13 13.5h2.8M8 20h8" />
    </Scene>
  );
}

function EnvironmentsIcon({ active }: { active: boolean }) {
  return (
    <Scene kind="environments">
      <path d="M12 2.8l8 4.4v9.6l-8 4.4-8-4.4V7.2l8-4.4Z" fill="currentColor" fillOpacity={active ? 0.16 : 0.08} />
      <path d="M4 7.2l8 4.4 8-4.4M12 11.6v9.6" />
    </Scene>
  );
}

function ConnectorsIcon({ active }: { active: boolean }) {
  return (
    <Scene kind="connectors">
      <path d="M12 22v-5" />
      <path d="M7.5 8.5l2.2-2.2a2 2 0 0 1 2.8 0l5.2 5.2a2 2 0 0 1 0 2.8l-2.2 2.2a4.5 4.5 0 0 1-6.4 0l-1.6-1.6a4.5 4.5 0 0 1 0-6.4Z" fill="currentColor" fillOpacity={active ? 0.16 : 0.08} />
      <path d="M14 5.5l2.2-2.2M18.5 10l2.2-2.2M6.2 17.8L4 20" />
    </Scene>
  );
}

function ObservabilityIcon({ active }: { active: boolean }) {
  return (
    <Scene kind="observability">
      <rect x="3" y="4" width="18" height="16" rx="2.5" fill="currentColor" fillOpacity={active ? 0.16 : 0.07} />
      <path d="M6.5 12.5h2.8l1.9-4.5 2.4 8 1.8-3.5h2.1" />
    </Scene>
  );
}

function TeamIcon({ active }: { active: boolean }) {
  const opacity = active ? 0.16 : 0.08;
  return (
    <Scene kind="team">
      <path d="M16 20v-1.8a3.8 3.8 0 0 0-3.8-3.8H6.8A3.8 3.8 0 0 0 3 18.2V20" fill="currentColor" fillOpacity={opacity} />
      <circle cx="9.5" cy="8.5" r="3.3" fill="currentColor" fillOpacity={opacity} />
      <path d="M21 20v-1.5a3.5 3.5 0 0 0-2.6-3.4M16 5.4a3.3 3.3 0 0 1 0 6.2" />
    </Scene>
  );
}

function PlatformIcon({ active }: { active: boolean }) {
  const opacity = active ? 0.16 : 0.08;
  return (
    <Scene kind="platform">
      <rect x="3" y="4" width="18" height="6.8" rx="2" fill="currentColor" fillOpacity={opacity} />
      <rect x="3" y="13.2" width="18" height="6.8" rx="2" fill="currentColor" fillOpacity={opacity} />
      <circle cx="7" cy="7.4" r="0.9" fill="currentColor" />
      <circle cx="7" cy="16.6" r="0.9" fill="currentColor" />
      <path d="M11 7.4h6M11 16.6h6" />
    </Scene>
  );
}

/** 左侧主导航栏统一轻双色线性图标集，零重复且保持一致光学重量。 */
export function PrimaryNavigationIcon({ motion, active, icon: Icon }: {
  motion?: PrimaryNavigationMotion;
  active: boolean;
  icon: ComponentType<{ className?: string; size?: number }>;
}) {
  switch (motion) {
    case "skybot": return <SkybotIcon active={active} />;
    case "inbox": return <InboxIcon active={active} />;
    case "employees": return <EmployeesIcon active={active} />;
    case "managedAgents": return <ManagedAgentsIcon active={active} />;
    case "automations":
    case "automation": return <AutomationsIcon active={active} />;
    case "knowledge": return <KnowledgeIcon active={active} />;
    case "marketplace": return <MarketplaceIcon active={active} />;
    case "machines": return <MachinesIcon active={active} />;
    case "environments": return <EnvironmentsIcon active={active} />;
    case "connectors": return <ConnectorsIcon active={active} />;
    case "observability": return <ObservabilityIcon active={active} />;
    case "team": return <TeamIcon active={active} />;
    case "platform": return <PlatformIcon active={active} />;
    default: return <Icon className="size-full" />;
  }
}
