import * as SliderPrimitive from "@radix-ui/react-slider";
import { useState } from "react";
import { cn } from "../../lib/utils";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./tooltip";

export type ContentMinimapEntry = { id: string; title: string; summary: string; kind: "user" | "assistant" };

export function ContentMinimap({ entries, activeIndex, onSeek, label }: {
  entries: ContentMinimapEntry[];
  activeIndex: number;
  onSeek: (index: number) => void;
  label: string;
}) {
  const [previewIndex, setPreviewIndex] = useState<number>();
  const [focused, setFocused] = useState(false);
  if (entries.length < 2) return null;
  const current = Math.max(0, Math.min(entries.length - 1, activeIndex));
  const preview = entries[previewIndex ?? current];
  const tickCount = Math.max(18, Math.min(48, entries.length * 2));
  return <TooltipProvider delayDuration={100}><Tooltip open={previewIndex !== undefined || focused}>
    <TooltipTrigger asChild>
      <div data-slot="content-minimap" className="relative h-64 max-h-full w-7 shrink-0"
        onFocus={() => { setFocused(true); setPreviewIndex(undefined); }} onBlur={() => setFocused(false)}
        onPointerMove={event => {
          const rect = event.currentTarget.getBoundingClientRect();
          const ratio = (event.clientY - rect.top) / Math.max(1, rect.height);
          setPreviewIndex(Math.max(0, Math.min(entries.length - 1, Math.round(ratio * (entries.length - 1)))));
        }} onPointerLeave={() => setPreviewIndex(undefined)}>
        <SliderPrimitive.Root orientation="vertical" inverted min={0} max={entries.length - 1} step={1}
          value={[current]} onValueChange={([index]) => onSeek(index)} onKeyDown={() => setPreviewIndex(undefined)}
          className="relative flex h-full w-full touch-none select-none items-center justify-center">
          <SliderPrimitive.Track className="pointer-events-none absolute inset-y-0 flex w-full flex-col items-center justify-between" aria-hidden="true">
            {Array.from({ length: tickCount }, (_, tick) => {
              const entryIndex = Math.round(tick / (tickCount - 1) * (entries.length - 1));
              return <i key={tick} className={cn("block h-px w-1.5 rounded-full bg-console-separator transition-[width,background-color] motion-reduce:transition-none", entries[entryIndex]?.kind === "user" && "h-0.5 w-2.5", tick === Math.round(current / (entries.length - 1) * (tickCount - 1)) && "w-3.5 bg-console-secondary")} />;
            })}
          </SliderPrimitive.Track>
          <SliderPrimitive.Thumb aria-label={label} aria-valuetext={`${current + 1} / ${entries.length} · ${entries[current]?.title}：${entries[current]?.summary}`}
            className="block h-1 w-4 cursor-grab rounded-full bg-foreground outline-none focus-visible:ring-3 focus-visible:ring-ring/30 active:cursor-grabbing" />
        </SliderPrimitive.Root>
      </div>
    </TooltipTrigger>
    <TooltipContent side="right" sideOffset={4} className="pointer-events-none w-52 text-xs">
      <div className="mb-1 flex items-center justify-between gap-3"><strong className="font-medium">{preview?.title}</strong><span className="text-muted-foreground">{(previewIndex ?? current) + 1} / {entries.length}</span></div>
      <p className="line-clamp-3 break-words leading-5 text-console-secondary">{preview?.summary}</p>
    </TooltipContent>
  </Tooltip></TooltipProvider>;
}
