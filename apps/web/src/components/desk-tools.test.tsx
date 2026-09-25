import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { CopyButton } from "./copy-button";
import { SearchField, SortDirToggle, ToolSelect } from "./desk-tools";

afterEach(cleanup);

describe("CopyButton", () => {
  it("copies and flashes Copied", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });
    render(<CopyButton value="policy" testId="copy-policy-id" ariaLabel="Copy policy id" />);
    const btn = screen.getByTestId("copy-policy-id");
    expect(btn).toHaveClass("btn-ghost", "text-[11px]");
    fireEvent.click(btn);
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("policy"));
    expect(btn).toHaveTextContent("Copied");
  });

  it("stays on Copy when the clipboard API rejects", async () => {
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: vi.fn().mockRejectedValue(new Error("denied")) },
    });
    render(<CopyButton value="x" />);
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Copy" })).toBeInTheDocument());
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

  it("renders a glass select", () => {
    render(
      <ToolSelect
        label="Sort"
        value="price"
        onChange={() => {}}
        testId="asset-sort"
        options={[
          { value: "price", label: "Price" },
          { value: "name", label: "Name" },
        ]}
      />,
    );
    expect(screen.getByTestId("asset-sort")).toHaveClass("tool-select");
    expect(screen.getByTestId("asset-sort")).toHaveValue("price");
  });
});
