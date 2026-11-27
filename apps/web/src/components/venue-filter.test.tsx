import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { VenueFilter } from "./venue-filter";

describe("VenueFilter", () => {
  it("defaults to All and opens a compact venue menu", () => {
    const onChange = vi.fn();
    render(<VenueFilter value={undefined} onChange={onChange} />);

    const select = screen.getByTestId("venue-filter");
    expect(select).toHaveClass("tool-select");
    expect(select).toHaveAttribute("data-value", "all");
    expect(select).toHaveTextContent("All");

    fireEvent.click(select);
    const menu = screen.getByTestId("venue-filter-menu");
    expect(menu).toHaveClass("tool-select-menu");
    expect(screen.getAllByRole("option", { name: "JPG Store" })).toHaveLength(1);
    expect(screen.getByRole("option", { name: "Jam on Bread" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("option", { name: "Jam on Bread" }));
    expect(onChange).toHaveBeenCalledWith("jamonbread");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("lists All first, then venues alphabetically by label", () => {
    render(<VenueFilter value={undefined} onChange={() => {}} />);
    fireEvent.click(screen.getByTestId("venue-filter"));
    const labels = screen.getAllByRole("option").map((option) => option.textContent ?? "");
    expect(labels[0]).toBe("All");
    const rest = labels.slice(1);
    expect(rest).toEqual([...rest].sort((a, b) => a.localeCompare(b, "en", { sensitivity: "base" })));
  });

  it("shows the selected venue label in the trigger", () => {
    render(<VenueFilter value="aggro" onChange={() => {}} />);
    expect(screen.getByTestId("venue-filter")).toHaveAttribute("data-value", "aggro");
    expect(screen.getByTestId("venue-filter")).toHaveTextContent("Aggro");
  });

  it("clears the filter back to All", () => {
    const onChange = vi.fn();
    render(<VenueFilter value="wayup" onChange={onChange} />);
    fireEvent.click(screen.getByTestId("venue-filter"));
    fireEvent.click(screen.getByRole("option", { name: "All" }));
    expect(onChange).toHaveBeenCalledWith(undefined);
  });
});

afterEach(() => {
  cleanup();
});
