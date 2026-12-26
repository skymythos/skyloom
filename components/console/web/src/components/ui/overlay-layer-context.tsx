import { createContext, useContext, type ReactNode } from "react";

export type OverlayLayer = "default" | "nested";

const OverlayLayerContext = createContext<OverlayLayer>("default");
const ModalOverlayContext = createContext(false);

export function OverlayLayerProvider({ layer, modal, children }: { layer: OverlayLayer; modal?: boolean; children: ReactNode }) {
  const parentModal = useModalOverlay();
  return <OverlayLayerContext.Provider value={layer}><ModalOverlayContext.Provider value={modal ?? parentModal}>{children}</ModalOverlayContext.Provider></OverlayLayerContext.Provider>;
}

export function useOverlayLayer() {
  return useContext(OverlayLayerContext);
}

export function useModalOverlay() {
  return useContext(ModalOverlayContext);
}

export const ComposerToolbarDismissContext = createContext(0);

export function useComposerToolbarDismissSignal(): number {
  return useContext(ComposerToolbarDismissContext);
}
