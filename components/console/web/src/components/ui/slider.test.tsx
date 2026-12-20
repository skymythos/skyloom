// @vitest-environment jsdom
import { createRef, useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Slider } from "./slider";

afterEach(cleanup);

function ControlledSlider() {
  const [value, setValue] = useState([1]);
  return <><p id="effort-help">选择 CLI 支持的档位。</p><Slider value={value} onValueChange={setValue} min={0} max={3} step={1}
    aria-label="Reasoning effort" aria-describedby="effort-help" aria-valuetext={["Low", "Medium", "High", "Extra high"][value[0]]} variant="pill" marks /></>;
}

describe("共享 Slider 合同", () => {
  it("用离散键盘操作更新受控值、原生名称与可访问说明", async () => {
    const user = userEvent.setup();
    const { container } = render(<ControlledSlider />);
    const thumb = screen.getByRole("slider", { name: "Reasoning effort" });
    expect(thumb.getAttribute("aria-valuetext")).toBe("Medium");
    expect(thumb.getAttribute("aria-describedby")).toBe("effort-help");
    expect(container.querySelectorAll('[data-slot="slider-mark"]')).toHaveLength(4);
    thumb.focus();
    await user.keyboard("{Home}{ArrowRight}{ArrowRight}");
    expect(thumb.getAttribute("aria-valuenow")).toBe("2");
    expect(thumb.getAttribute("aria-valuetext")).toBe("High");
    await user.keyboard("{End}{ArrowRight}");
    expect(thumb.getAttribute("aria-valuenow")).toBe("3");
    await user.keyboard("{Home}{ArrowLeft}");
    expect(thumb.getAttribute("aria-valuenow")).toBe("0");
  });

  it("受控值由调用方更新，回调不能直接改写它", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const { rerender } = render(<Slider aria-label="档位" value={[1]} min={0} max={3} onValueChange={onChange} />);
    const thumb = screen.getByRole("slider", { name: "档位" });
    thumb.focus();
    await user.keyboard("{ArrowRight}");
    expect(onChange).toHaveBeenCalledWith([2]);
    expect(thumb.getAttribute("aria-valuenow")).toBe("1");
    rerender(<Slider aria-label="档位" value={[2]} min={0} max={3} onValueChange={onChange} />);
    expect(thumb.getAttribute("aria-valuenow")).toBe("2");
  });

  it("禁用后不可通过键盘更改，根 ref 保持可用", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const ref = createRef<HTMLSpanElement>();
    render(<Slider ref={ref} aria-label="档位" defaultValue={[1]} min={0} max={3} onValueChange={onChange} disabled />);
    expect(ref.current?.getAttribute("data-slot")).toBe("slider");
    const thumb = screen.getByRole("slider", { name: "档位" });
    expect(thumb.getAttribute("tabindex")).toBeNull();
    thumb.focus();
    await user.keyboard("{End}");
    expect(onChange).not.toHaveBeenCalled();
    expect(thumb.getAttribute("aria-valuenow")).toBe("1");
  });
});
