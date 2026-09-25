import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { Drawer } from "./drawer";

afterEach(cleanup);

describe("Drawer", () => {
  it("portals a right-hand panel with a scrim and Close", () => {
    render(
      <Drawer open title="Cart" kicker="Bag" testId="cart-drawer" onClose={() => {}}>
        Empty
      </Drawer>,
    );
    const panel = screen.getByTestId("cart-drawer");
    expect(panel).toHaveAttribute("role", "dialog");
    expect(panel).toHaveAttribute("aria-modal", "true");
    expect(panel.className).toMatch(/right-0/);
    expect(panel.className).toMatch(/w-\[min\(100%,28rem\)\]/);
    expect(screen.getByTestId("drawer-header")).toBeInTheDocument();
    expect(screen.getByText("Bag")).toHaveClass("uppercase", "text-muted");
    expect(screen.getByRole("heading", { name: "Cart" })).toHaveAttribute("id", "drawer-title");
    expect(screen.getByRole("button", { name: "Close drawer" })).toHaveClass("drawer-scrim");
    expect(screen.getByRole("button", { name: "Close" })).toHaveClass("btn-ghost");
  });

  it("widens and elevates when asked", () => {
    render(
      <Drawer open wide elevated title="Activity" testId="activity-drawer" onClose={() => {}}>
        Tape
      </Drawer>,
    );
    const panel = screen.getByTestId("activity-drawer");
    expect(panel.className).toMatch(/w-\[min\(100%,42rem\)\]/);
    expect(panel.className).toMatch(/z-\[92\]/);
    expect(screen.getByRole("button", { name: "Close drawer" }).className).toMatch(
      /z-\[88\]/,
    );
  });

  it("closes on Escape, scrim click, and the Close control", () => {
    const onClose = vi.fn();
    render(
      <Drawer open title="Filters" testId="filters" onClose={onClose}>
        Traits
      </Drawer>,
    );
    fireEvent.keyDown(window, { key: "Escape" });
    fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(3);
  });

  it("renders nothing when closed", () => {
    render(
      <Drawer open={false} title="Hidden" testId="hidden-drawer" onClose={() => {}}>
        Secret
      </Drawer>,
    );
    expect(screen.queryByTestId("hidden-drawer")).not.toBeInTheDocument();
  });

  it("keeps a footer on the panel and omits a missing kicker", () => {
    render(
      <Drawer
        open
        title="Filters"
        testId="filters"
        onClose={() => {}}
        footer={<button type="button">Done</button>}
      >
        Traits
      </Drawer>,
    );
    expect(screen.queryByText("Bag")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Done" }).parentElement).toHaveClass(
      "border-t",
      "border-border",
    );
  });

  it("fills the body when fill is set", () => {
    render(
      <Drawer open fill title="Feed" testId="fill-drawer" onClose={() => {}}>
        <div data-testid="feed-child">rows</div>
      </Drawer>,
    );
    expect(screen.getByTestId("feed-child").parentElement).toHaveClass("flex-1", "overflow-hidden");
  });
});
