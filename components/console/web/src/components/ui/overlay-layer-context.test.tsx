// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { OverlayLayerProvider, useModalOverlay, useOverlayLayer } from "./overlay-layer-context";

afterEach(cleanup);

function ContextProbe() {
  return <output data-testid="context">{`${useOverlayLayer()}:${useModalOverlay()}`}</output>;
}

it("未显式传入 modal 时继承祖先值，显式值覆盖继承值", () => {
  const { rerender } = render(<OverlayLayerProvider layer="default" modal><OverlayLayerProvider layer="nested"><ContextProbe /></OverlayLayerProvider></OverlayLayerProvider>);
  expect(screen.getByTestId("context").textContent).toBe("nested:true");

  rerender(<OverlayLayerProvider layer="nested" modal><OverlayLayerProvider layer="default" modal={false}><ContextProbe /></OverlayLayerProvider></OverlayLayerProvider>);
  expect(screen.getByTestId("context").textContent).toBe("default:false");
});
