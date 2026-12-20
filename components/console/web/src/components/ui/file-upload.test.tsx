// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { FilePicker } from "./file-upload";

afterEach(cleanup);

describe("FilePicker", () => {
  it("允许重复选择同一个文件，并将文件数组交给调用方", async () => {
    const onFiles = vi.fn();
    const user = userEvent.setup();
    render(<FilePicker onFiles={onFiles} />);
    const input = screen.getByLabelText("选择上传文件") as HTMLInputElement;
    const click = vi.spyOn(input, "click");
    await user.click(screen.getByRole("button", { name: "上传文件" }));
    expect(click).toHaveBeenCalledTimes(1);
    const file = new File(["same"], "same.txt");
    fireEvent.change(input, { target: { files: [file] } });
    fireEvent.change(input, { target: { files: [file] } });
    expect(onFiles).toHaveBeenNthCalledWith(1, [file]);
    expect(onFiles).toHaveBeenNthCalledWith(2, [file]);
    expect(input.value).toBe("");
  });

  it("目录选择器标记目录属性，禁用时不可点击或选择", async () => {
    const onFiles = vi.fn();
    const user = userEvent.setup();
    const view = render(<FilePicker directory onFiles={onFiles} />);
    const directory = screen.getByLabelText("选择文件夹") as HTMLInputElement;
    expect(directory.hasAttribute("webkitdirectory")).toBe(true);

    view.rerender(<FilePicker disabled onFiles={onFiles} />);
    const input = screen.getByLabelText("选择上传文件") as HTMLInputElement;
    const click = vi.spyOn(input, "click");
    await user.click(screen.getByRole("button", { name: "上传文件" }));
    expect(click).not.toHaveBeenCalled();
    expect(input.disabled).toBe(true);
  });
});
