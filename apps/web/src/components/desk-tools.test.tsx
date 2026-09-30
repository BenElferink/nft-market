import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { CopyButton } from "./copy-button";
import { SearchField, SortDirToggle, ToolSelect } from "./desk-tools";

afterEach(cleanup);

describe("CopyButton", () => {
  function stubExecCommand(ok: boolean): void {
    Object.defineProperty(document, "execCommand", {
      configurable: true,
      writable: true,
      value: vi.fn().mockReturnValue(ok),
    });
  }

  it("copies synchronously and flashes Copied", async () => {
    const execCommand = vi.fn().mockReturnValue(true);
    Object.defineProperty(document, "execCommand", {
      configurable: true,
      writable: true,
      value: execCommand,
    });
    const writeText = vi.fn();
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });
    render(<CopyButton value="policy" testId="copy-policy-id" ariaLabel="Copy policy id" />);
    const btn = screen.getByTestId("copy-policy-id");
    expect(btn).toHaveClass("btn-ghost", "text-[11px]");
    fireEvent.click(btn);
    expect(execCommand).toHaveBeenCalledWith("copy");
    expect(writeText).not.toHaveBeenCalled();
    await waitFor(() => expect(btn).toHaveTextContent("Copied"));
  });

  it("stays on Copy when the clipboard API rejects", async () => {
    stubExecCommand(false);
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: vi.fn().mockRejectedValue(new Error("denied")) },
    });
    render(<CopyButton value="x" />);
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Copy" })).toBeInTheDocument());
  });

  it("ignores extra clicks while a copy is in flight", async () => {
    let resolveWrite: (() => void) | undefined;
    const writeText = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          resolveWrite = resolve;
        }),
    );
    stubExecCommand(false);
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });
    render(<CopyButton value="policy" testId="copy-policy-id" />);
    const btn = screen.getByTestId("copy-policy-id");
    fireEvent.click(btn);
    fireEvent.click(btn);
    fireEvent.click(btn);
    expect(writeText).toHaveBeenCalledTimes(1);
    resolveWrite?.();
    await waitFor(() => expect(btn).toHaveTextContent("Copied"));
  });
});

describe("desk tools", () => {
  it("uses the search-field chrome", () => {
    const onChange = vi.fn();
    render(<SearchField value="" onChange={onChange} placeholder="Search collections" />);
    const input = screen.getByPlaceholderText("Search collections");
    expect(input).toHaveClass("search-field");
    fireEvent.change(input, { target: { value: "hero" } });
    expect(onChange).toHaveBeenCalledWith("hero");
  });

  it("marks the active sort direction on the seg control", () => {
    const onChange = vi.fn();
    render(<SortDirToggle value="asc" onChange={onChange} testId="asset-sort-dir" />);
    expect(screen.getByTestId("asset-sort-dir")).toHaveAttribute("data-dir", "asc");
    expect(screen.getByRole("radio", { name: "Asc" })).toHaveAttribute("data-active", "true");
    expect(screen.getByRole("radio", { name: "Desc" })).toHaveAttribute("data-active", "false");
    fireEvent.click(screen.getByRole("radio", { name: "Desc" }));
    expect(onChange).toHaveBeenCalledWith("desc");
  });

  it("renders a glass select and chooses from its menu", () => {
    const onChange = vi.fn();
    render(
      <ToolSelect
        label="Sort"
        value="price"
        onChange={onChange}
        testId="asset-sort"
        options={[
          { value: "price", label: "Price" },
          { value: "name", label: "Name" },
        ]}
      />,
    );
    const select = screen.getByTestId("asset-sort");
    expect(select).toHaveClass("tool-select");
    expect(select).toHaveAttribute("data-value", "price");
    expect(select).toHaveAttribute("aria-haspopup", "listbox");
    fireEvent.click(select);
    const menu = screen.getByTestId("asset-sort-menu");
    expect(menu).toHaveClass("glass-strong", "tool-select-menu");
    expect(menu.parentElement).toBe(document.body);
    fireEvent.click(screen.getByRole("option", { name: "Name" }));
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith("name");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });
});
