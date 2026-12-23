import { useEffect, useMemo, useRef, useState } from "react";
import { Crosshair, Minimize2, X, ZoomIn, ZoomOut } from "lucide-react";
import {
  EXECUTION_NODE_HEIGHT as MINI_NODE_HEIGHT,
  EXECUTION_NODE_WIDTH as MINI_NODE_WIDTH,
  executionDagLayout as miniDagLayout,
  executionDependencyPath,
  stageDisplayEdges,
} from "../../lib/stage-dag";
import type { StageSnapshot } from "../../lib/types";
import { cn } from "../../lib/utils";
import { executionDagCanvasClassName, ExecutionNodeContent, executionNodeVariants } from "../execution-dag-presentation";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { Popover, PopoverContent, PopoverTrigger } from "../ui/popover";
import { useI18n } from "../use-i18n";
import { stageStatusLabels } from "./worknode-stage-trace";

export type DagLayout = ReturnType<typeof miniDagLayout>;
export type DagCamera = { centerX: number; centerY: number; zoom: number };

export function centerCameraOnNode(camera: DagCamera, layout: DagLayout, workNodeId: string): DagCamera {
  const position = layout.positions.get(workNodeId);
  return position
    ? {
        ...camera,
        centerX: position.x + MINI_NODE_WIDTH / 2,
        centerY: position.y + MINI_NODE_HEIGHT / 2,
      }
    : camera;
}

export function changeCameraZoom(camera: DagCamera, delta: number) {
  return {
    ...camera,
    zoom: Math.min(1.5, Math.max(0.5, Number((camera.zoom + delta).toFixed(2)))),
  };
}

export function MiniExecutionDag({
  worknodes,
  layout,
  inspectedNodeId,
  currentNodeId,
  camera,
  onCameraChange,
  onInspect,
  expanded = false,
  replayActive = false,
}: {
  worknodes: StageSnapshot[];
  layout: DagLayout;
  inspectedNodeId: string | null;
  currentNodeId: string | null;
  camera: DagCamera;
  onCameraChange: (camera: DagCamera) => void;
  onInspect: (workNodeId: string) => void;
  expanded?: boolean;
  replayActive?: boolean;
}) {
  const { t } = useI18n();
  const [detailNodeId, setDetailNodeId] = useState<string | null>(null);
  const edges = useMemo(() => stageDisplayEdges(worknodes), [worknodes]);
  const viewportRef = useRef<HTMLDivElement>(null);
  const cameraRef = useRef(camera);
  const dragRef = useRef<{ pointerId: number; startX: number; startY: number; camera: DagCamera } | null>(null);
  const draggedRef = useRef(false);
  cameraRef.current = camera;
  useEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    const panWithWheel = (event: WheelEvent) => {
      if (!event.deltaX && !event.deltaY) return;
      event.preventDefault();
      const current = cameraRef.current;
      const lineScale = 16;
      const deltaX =
        event.deltaX *
        (event.deltaMode === WheelEvent.DOM_DELTA_LINE
          ? lineScale
          : event.deltaMode === WheelEvent.DOM_DELTA_PAGE
            ? viewport.clientWidth
            : 1);
      const deltaY =
        event.deltaY *
        (event.deltaMode === WheelEvent.DOM_DELTA_LINE
          ? lineScale
          : event.deltaMode === WheelEvent.DOM_DELTA_PAGE
            ? viewport.clientHeight
            : 1);
      const next = {
        ...current,
        centerX: current.centerX + deltaX / current.zoom,
        centerY: current.centerY + deltaY / current.zoom,
      };
      cameraRef.current = next;
      onCameraChange(next);
    };
    viewport.addEventListener("wheel", panWithWheel, { passive: false });
    return () => viewport.removeEventListener("wheel", panWithWheel);
  }, [onCameraChange]);
  return (
    <div
      ref={viewportRef}
      className={cn(
        executionDagCanvasClassName,
        "relative cursor-grab touch-none select-none overflow-hidden active:cursor-grabbing",
        expanded ? "h-full min-h-0 rounded-none border-0" : "h-36",
      )}
      data-slot="mini-execution-dag"
      data-state={expanded ? "expanded" : "compact"}
      data-replay={replayActive ? "active" : "idle"}
      data-camera-x={camera.centerX}
      data-camera-y={camera.centerY}
      data-camera-zoom={camera.zoom}
      role="region"
      aria-label={expanded ? t("workflow.worknodeInspector.fullFlowDag") : t("workflow.detail.flowDagProgress")}
      onPointerDown={(event) => {
        if ((event.target as Element).closest("[data-dag-control]")) return;
        dragRef.current = { pointerId: event.pointerId, startX: event.clientX, startY: event.clientY, camera };
        draggedRef.current = false;
      }}
      onPointerMove={(event) => {
        const drag = dragRef.current;
        if (!drag || drag.pointerId !== event.pointerId) return;
        const deltaX = event.clientX - drag.startX;
        const deltaY = event.clientY - drag.startY;
        if (Math.hypot(deltaX, deltaY) > 4 && !draggedRef.current) {
          draggedRef.current = true;
          event.currentTarget.setPointerCapture?.(event.pointerId);
        }
        if (!draggedRef.current) return;
        onCameraChange({
          ...drag.camera,
          centerX: drag.camera.centerX - deltaX / drag.camera.zoom,
          centerY: drag.camera.centerY - deltaY / drag.camera.zoom,
        });
      }}
      onPointerUp={(event) => {
        if (dragRef.current?.pointerId === event.pointerId) dragRef.current = null;
        if (event.currentTarget.hasPointerCapture?.(event.pointerId))
          event.currentTarget.releasePointerCapture?.(event.pointerId);
      }}
      onPointerCancel={() => {
        dragRef.current = null;
        draggedRef.current = false;
      }}
      onClickCapture={(event) => {
        if (!draggedRef.current) return;
        event.preventDefault();
        event.stopPropagation();
        draggedRef.current = false;
      }}
    >
      <div
        className="absolute left-1/2 top-1/2"
        data-slot="dag-track"
        style={{
          width: layout.width,
          height: layout.height,
          transformOrigin: "0 0",
          transform: `translate(${-camera.centerX * camera.zoom}px, ${-camera.centerY * camera.zoom}px) scale(${camera.zoom})`,
        }}
      >
        <svg
          className="pointer-events-none absolute inset-0 overflow-visible [&_path]:fill-none [&_path]:stroke-border-strong [&_path]:[stroke-width:1.3]"
          data-slot="mini-execution-edges"
          width={layout.width}
          height={layout.height}
          aria-hidden="true"
        >
          {edges.map((edge) => {
            const source = layout.positions.get(edge.source);
            const target = layout.positions.get(edge.target);
            if (!source || !target) return null;
            return (
              <path
                key={`${edge.source}-${edge.target}`}
                data-source={edge.source}
                data-target={edge.target}
                d={executionDependencyPath(source, target, "horizontal")}
              />
            );
          })}
        </svg>
        {worknodes.map((stage, index) => {
          const position = layout.positions.get(stage.id);
          if (!position) return null;
          const inspected = stage.id === inspectedNodeId;
          const current = stage.id === currentNodeId;
          const node = (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              key={stage.id}
              data-slot="execution-node"
              data-state={inspected ? "inspected" : current ? "current" : stage.status}
              className={cn("absolute z-[1]", executionNodeVariants({ status: stage.status, current, inspected, interactive: true }))}
              style={{ left: position.x, top: position.y }}
              aria-label={t("workflow.worknodeInspector.inspectValueNode", { value1: stage.title })}
              onClick={() => onInspect(stage.id)}
            >
              <ExecutionNodeContent stage={stage} sequence={index + 1} current={current} />
            </Button>
          );
          if (!expanded) return node;
          return (
            <Popover key={stage.id} open={detailNodeId === stage.id} onOpenChange={(open) => setDetailNodeId(open ? stage.id : null)}>
              <PopoverTrigger asChild>{node}</PopoverTrigger>
              <PopoverContent
                side="bottom"
                align="center"
                aria-label={t("workflow.worknodeInspector.valueDetails", { value1: stage.title })}
                className="w-80 max-h-[min(28rem,var(--radix-popover-content-available-height))] overflow-y-auto overscroll-contain p-4"
                data-dag-control
                onEscapeKeyDown={(event) => event.stopPropagation()}
              >
                <ExecutionNodeInfo stage={stage} worknodes={worknodes} onClose={() => setDetailNodeId(null)} />
              </PopoverContent>
            </Popover>
          );
        })}
      </div>
      {!expanded && <DagZoomControls camera={camera} onCameraChange={onCameraChange} compact />}
    </div>
  );
}

function ExecutionNodeInfo({ stage, worknodes, onClose }: { stage: StageSnapshot; worknodes: StageSnapshot[]; onClose: () => void }) {
  const { t } = useI18n();
  const fields = [
    [t("workflow.worknodeInspector.status"), stageStatusLabels(t)[stage.status]],
    [t("workflow.interface.attempt"), String(stage.attempt ?? 1)],
    ["Agent", stage.agent?.runtime.displayName || stage.agent?.runtime.id || t("workflow.worknodeInspector.notRecorded")],
    [t("observe.analytics.model"), stage.agent?.model.modelId || t("workflow.worknodeInspector.notRecorded")],
  ];
  const groups = [
    { label: t("workflow.flowDesignWorkbench.upstreamDependencies"), values: (stage.dependsOn ?? []).map((id) => worknodes.find((node) => node.id === id)?.title ?? id), empty: t("workflow.worknodeInspector.noUpstreamDependencies") },
    { label: t("workflow.flowDesignWorkbench.inputs"), values: stage.inputs ?? [], empty: t("workflow.worknodeInspector.noInputsDeclared") },
    { label: t("workflow.flowDesignWorkbench.outputs"), values: stage.outputs ?? [], empty: t("workflow.worknodeInspector.noOutputsDeclared") },
  ];
  return (
    <section className="grid min-w-0 gap-4 text-xs">
      <header className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <p className="text-3xs text-muted-foreground">WorkNode</p>
          <h3 className="mt-1 whitespace-normal break-words text-sm font-semibold">{stage.title}</h3>
          <p className="mt-1 break-all text-2xs text-muted-foreground">{stage.id}</p>
        </div>
        <Button variant="ghost" size="icon" aria-label={t("workflow.worknodeInspector.closeNodeDetails")} onClick={onClose}><X size={15} /></Button>
      </header>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2">
        {fields.map(([label, value]) => <div key={label} className="contents"><dt className="text-muted-foreground">{label}</dt><dd className="min-w-0 whitespace-normal break-words">{value}</dd></div>)}
      </dl>
      {groups.map((group) => (
        <section key={group.label} className="grid gap-1.5 border-t border-border-soft pt-3">
          <h4 className="font-medium text-muted-foreground">{group.label}</h4>
          {group.values.length ? <ul className="grid gap-1">{group.values.map((value, index) => <li key={index} className="whitespace-normal break-words">{value}</li>)}</ul> : <p className="text-muted-foreground">{group.empty}</p>}
        </section>
      ))}
      {stage.failure && <section className="grid gap-1.5 border-t border-border-soft pt-3"><h4 className="font-medium">{t("workflow.worknodeInspector.failureReason")}</h4><p className="whitespace-pre-wrap break-words">{stage.failure}</p></section>}
    </section>
  );
}

function DagZoomControls({ camera, onCameraChange, compact = false }: { camera: DagCamera; onCameraChange: (camera: DagCamera) => void; compact?: boolean }) {
  const { t } = useI18n();
  return (
    <nav
      className={cn(
        "z-10 flex overflow-hidden rounded-lg border border-border bg-surface-raised shadow-popover [&_button]:grid [&_button]:place-items-center [&_button]:border-0 [&_button]:border-r [&_button]:border-border-soft [&_button]:bg-surface-raised [&_button]:text-3xs [&_button]:text-console-secondary [&_button:hover]:bg-border-soft [&_button:last-child]:border-r-0",
        compact ? "absolute top-2 right-2 [&_button]:h-7 [&_button]:min-w-7" : "[&_button]:h-9 [&_button]:min-w-9",
      )}
      aria-label={compact ? t("workflow.worknodeInspector.compactExecutionGraphZoom") : t("workflow.worknodeInspector.executionGraphZoom")}
      data-dag-control
      onPointerDown={(event) => event.stopPropagation()}
    >
      <Button type="button" variant="ghost" size="sm" className="rounded-none" aria-label={t("workflow.worknodeInspector.zoomOutExecutionGraph")} onClick={() => onCameraChange(changeCameraZoom(camera, -0.1))}>
        <ZoomOut size={compact ? 13 : 15} />
      </Button>
      <Button type="button" variant="ghost" size="sm" className="rounded-none" aria-label={t("workflow.worknodeInspector.resetExecutionGraphZoom")} onClick={() => onCameraChange({ ...camera, zoom: 1 })}>
        {Math.round(camera.zoom * 100)}%
      </Button>
      <Button type="button" variant="ghost" size="sm" className="rounded-none" aria-label={t("workflow.worknodeInspector.zoomInExecutionGraph")} onClick={() => onCameraChange(changeCameraZoom(camera, 0.1))}>
        <ZoomIn size={compact ? 13 : 15} />
      </Button>
    </nav>
  );
}

export function ExecutionDagDialog({
  open,
  worknodes,
  layout,
  inspectedNodeId,
  currentNodeId,
  camera,
  onCameraChange,
  onInspect,
  onLocateCurrent,
  onClose,
}: {
  open: boolean;
  worknodes: StageSnapshot[];
  layout: DagLayout;
  inspectedNodeId: string | null;
  currentNodeId: string | null;
  camera: DagCamera;
  onCameraChange: (camera: DagCamera) => void;
  onInspect: (workNodeId: string) => void;
  onLocateCurrent: () => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  return (
    <Dialog open={open} title={t("workflow.worknodeInspector.completeExecutionWorkflow")} eyebrow={t("workflow.interface.executionGraph")} onClose={onClose} className="h-dvh max-h-none w-full max-w-none rounded-none border-0 max-h-none" backdropClassName="p-0" bodyClassName="relative min-w-0 overflow-hidden p-0">
      <div className="size-full min-h-0" data-slot="execution-dag-dialog-canvas">
        <MiniExecutionDag
          worknodes={worknodes}
          layout={layout}
          inspectedNodeId={inspectedNodeId}
          currentNodeId={currentNodeId}
          camera={camera}
          onCameraChange={onCameraChange}
          onInspect={onInspect}
          expanded
        />
      </div>
      <div className="absolute z-10 flex items-center gap-2 bottom-4.5 right-4.5">
        <DagZoomControls camera={camera} onCameraChange={onCameraChange} />
        <nav
          className="flex overflow-hidden rounded-lg border border-border bg-surface-raised shadow-popover [&_button]:grid [&_button]:h-9 [&_button]:min-w-9 [&_button]:place-items-center [&_button]:border-0 [&_button]:border-r [&_button]:border-border-soft [&_button]:bg-surface-raised [&_button]:text-console-secondary [&_button:hover]:bg-border-soft [&_button:last-child]:border-r-0"
          aria-label={t("workflow.worknodeInspector.executionGraphCanvasControls")}
          data-dag-control
        >
          <Button type="button" variant="ghost" size="icon" className="rounded-none" aria-label={t("workflow.worknodeInspector.locateCurrentNode")} onClick={onLocateCurrent}>
            <Crosshair size={15} />
          </Button>
          <Button type="button" variant="ghost" size="icon" className="rounded-none" aria-label={t("workflow.worknodeInspector.exitFullscreenExecutionGraph")} onClick={onClose}>
            <Minimize2 size={15} />
          </Button>
        </nav>
      </div>
    </Dialog>
  );
}
