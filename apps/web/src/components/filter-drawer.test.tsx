import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { FilterButton, FilterDrawer } from "./filter-drawer";

afterEach(cleanup);

describe("FilterButton", () => {
  it("opens the drawer and shows an active count badge", async () => {
    const onClose = vi.fn();
    const onClear = vi.fn();
    const onOpen = vi.fn();
    render(
      <>
        <FilterButton onClick={onOpen} activeCount={2} testId="test-filters-open" />
        <FilterDrawer open onClose={onClose} onClear={onClear} clearDisabled={false} testId="test-filters-drawer">
          <p>Filter body</p>
        </FilterDrawer>
      </>,
    );
    const button = screen.getByTestId("test-filters-open");
    expect(button).toHaveAttribute("aria-haspopup", "dialog");
    expect(button).toHaveAttribute("aria-label", "Filters, 2 active");
    fireEvent.click(button);
    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("test-filters-drawer")).toBeInTheDocument();
    expect(screen.getByText("Filter body")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Clear" })).toHaveClass("btn-ghost", "rounded-[var(--radius-control)]");
    expect(screen.getByRole("button", { name: "Done" })).toHaveClass("btn-primary", "rounded-[var(--radius-control)]");
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(onClear).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("hides the badge when no filters are active", () => {
    render(<FilterButton onClick={() => {}} testId="test-filters-open" />);
    expect(screen.getByTestId("test-filters-open")).toHaveAttribute("aria-label", "Filters");
    expect(screen.queryByText("1")).not.toBeInTheDocument();
  });
});

describe("FilterDrawer", () => {
  it("shows only Done when clear is not provided", async () => {
    const onClose = vi.fn();
    render(
      <FilterDrawer open onClose={onClose} testId="simple-filters-drawer">
        <p>Body</p>
      </FilterDrawer>,
    );
    expect(screen.queryByRole("button", { name: "Clear" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Done" })).toHaveClass("btn-primary", "rounded-[var(--radius-control)]");
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
  });
});
