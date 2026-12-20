// 浮层与选择器交互矩阵探针：渲染**真实共享控件**（components/ui 的 Dialog / Drawer / SelectControl），
// 不是 TDesign 原始组件。用于 browser 脚本验证 TD-OVERLAY-01 的滚轮、Escape 分层、回焦、
// 受控拒绝、Portal 容器与桌面几何。
// 构建：node fixtures/tdesign-migration/build-probes.mjs
// 样式由 overlay-matrix-browser.mjs 注入 production CSS，保证与真实页面同一套层序与 token。
import { StrictMode, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { ConsolePreferencesProvider } from "../../src/components/console-preferences";
import { Dialog } from "../../src/components/ui/dialog";
import { Drawer, DrawerContent, DrawerTitle } from "../../src/components/ui/drawer";
import { SelectControl } from "../../src/components/ui/select";
import { Input } from "../../src/components/ui/input";
import { Button } from "../../src/components/ui/button";

const params = new URLSearchParams(window.location.search);
const initialTheme = params.get("theme") === "dark" ? "dark" : "light";
const initialDensity = params.get("density") === "comfortable" ? "comfortable" : "compact";
// narrow=1 用 360px 宽内容列模拟窄 Sidecar 容器。
const narrow = params.get("narrow") === "1";

document.documentElement.dataset.theme = initialTheme;
document.documentElement.setAttribute("theme-mode", initialTheme);
document.documentElement.dataset.density = initialDensity;

const CANDIDATES = Array.from({ length: 40 }, (_, index) => ({
  value: `option-${index + 1}`,
  label: `候选 ${String(index + 1).padStart(2, "0")}`,
  description: index % 3 === 0 ? "带说明的候选" : undefined,
}));

function Probe() {
  const [selected, setSelected] = useState("option-1");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [innerDialogOpen, setInnerDialogOpen] = useState(false);
  const [lockedDialogOpen, setLockedDialogOpen] = useState(false);
  const drawerTriggerRef = useRef<HTMLButtonElement>(null);
  const dialogTriggerRef = useRef<HTMLButtonElement>(null);

  return (
    <main className="min-h-dvh bg-background p-6 text-foreground" data-probe="overlay-matrix">
      {/* 探针注入的是 production CSS，任意值类（w-[360px]）不在其中，因此用内联宽度。 */}
      <div className="min-w-0" style={{ width: narrow ? 360 : undefined }} data-probe="column">
      <h1 className="text-xl font-semibold" id="probe-title">浮层交互矩阵</h1>
      <p className="mt-1 text-xs text-muted-foreground" id="probe-root-state">{initialTheme} / {initialDensity}</p>

      <section aria-label="页面内选择器" className="mt-6 w-80">
        <SelectControl ariaLabel="页面内候选" value={selected} placeholder="请选择" options={CANDIDATES} onChange={setSelected} />
        <Input className="mt-2" aria-label="对照输入框" placeholder="对照输入框" />
        <p className="mt-2 text-xs text-muted-foreground" id="page-selected">已选：{selected}</p>
      </section>

      {/* 高占位：让页面本身可滚动，用于验证候选列表滚轮不会带动背景滚动。 */}
      <div aria-hidden="true" style={{ height: "3000px" }} data-probe="page-spacer" />

      <div className="mt-6 flex items-center gap-2">
        <Button id="open-drawer" ref={drawerTriggerRef} onClick={() => setDrawerOpen(true)}>打开 Drawer</Button>
        <Button id="open-dialog" ref={dialogTriggerRef} variant="outline" onClick={() => setDialogOpen(true)}>单独打开 Dialog</Button>
        <Button id="open-locked-dialog" variant="outline" onClick={() => setLockedDialogOpen(true)}>打开不可关闭 Dialog</Button>
      </div>

      <Dialog open={dialogOpen} title="外层 Dialog" onClose={() => setDialogOpen(false)} fallbackFocusRef={dialogTriggerRef}>
        <div className="flex flex-col gap-3">
          <p className="text-sm">Dialog 内放一个长候选选择器。</p>
          <SelectControl ariaLabel="Dialog 内候选" value={selected} placeholder="请选择" options={CANDIDATES} onChange={setSelected} />
          <p className="text-xs text-muted-foreground" id="dialog-selected">已选：{selected}</p>
        </div>
      </Dialog>

      <Dialog open={lockedDialogOpen} title="不可关闭 Dialog" closeDisabled onClose={() => setLockedDialogOpen(false)}>
        <p className="text-sm" id="locked-dialog-body">Escape 与遮罩点击都应被拒绝。</p>
      </Dialog>

      <Drawer open={drawerOpen} onOpenChange={setDrawerOpen}>
        <DrawerContent side="right" fallbackFocusRef={drawerTriggerRef}>
          <div className="flex h-full flex-col gap-3 p-5">
            <DrawerTitle className="text-lg font-semibold">外层 Drawer</DrawerTitle>
            <p className="text-sm">Drawer 内打开 Dialog，再在 Dialog 内放选择器。</p>
            <SelectControl ariaLabel="Drawer 内候选" value={selected} placeholder="请选择" options={CANDIDATES} onChange={setSelected} />
            <button id="open-inner-dialog" type="button" className="mt-auto h-9 rounded-md border border-[var(--border)]" onClick={() => setInnerDialogOpen(true)}>在 Drawer 内打开 Dialog</button>
          </div>
        </DrawerContent>
      </Drawer>

      <Dialog open={innerDialogOpen} title="内层 Dialog" layer="nested" onClose={() => setInnerDialogOpen(false)} fallbackFocusRef={drawerTriggerRef}>
        <div className="flex flex-col gap-3">
          <p className="text-sm">内层 Dialog 内再放选择器。</p>
          <SelectControl ariaLabel="内层候选" value={selected} placeholder="请选择" options={CANDIDATES} onChange={setSelected} />
          <p className="text-xs text-muted-foreground" id="inner-selected">已选：{selected}</p>
        </div>
      </Dialog>
      </div>
    </main>
  );
}

declare global {
  interface Window {
    __overlayProbe?: Record<string, unknown>;
  }
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ConsolePreferencesProvider>
      <Probe />
    </ConsolePreferencesProvider>
  </StrictMode>,
);
