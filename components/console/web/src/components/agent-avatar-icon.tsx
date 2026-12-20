import { cn } from "../lib/utils";

/** 静态导航图标直接输出纯平原创 SVG，避免冗余动画绑定。 */
export function AgentAvatarIcon({ size = 14, className }: { size?: number; className?: string }) {
  return (
    <span
      className={cn("inline-flex shrink-0 items-center justify-center leading-none [&>.fusion-avatar]:block", className)}
      data-animation="idle"
      data-state="idle"
      data-avatar-identity="agent"
      aria-hidden="true"
    >
      <span className="fusion-avatar">
        <svg className="fusion-avatar-svg block" width={size} height={size} viewBox="-120 -120 240 240" aria-hidden="true">
          <circle cx={0} cy={0} r={102} fill="#000000" data-part="head" />
          <g fill="#ffffff" data-part="eyes">
            <rect x={-34} y={-32} width={22} height={56} rx={11} />
            <rect x={12} y={-32} width={22} height={56} rx={11} />
          </g>
        </svg>
      </span>
    </span>
  );
}
