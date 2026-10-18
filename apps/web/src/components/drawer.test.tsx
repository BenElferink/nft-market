import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useRef, useState } from "react";
import { PointerActionFocus } from "@/components/ui/pointer-action-focus";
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
    expect(panel).toHaveAttribute("aria-labelledby", screen.getByRole("heading", { name: "Cart" }).id);
    expect(screen.getByRole("button", { name: "Close drawer" })).toHaveClass("btn-ghost", "rounded-full");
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
    expect(document.querySelector(".drawer-scrim")?.className).toMatch(/z-\[88\]/);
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
    fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
    expect(onClose).toHaveBeenCalledTimes(2);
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
    expect(screen.getByTestId("drawer-footer")).toHaveClass("border-t", "border-border");
    expect(screen.getByRole("button", { name: "Done" })).toBeInTheDocument();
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

function ControlledDrawers({ explicit = false, nested = false }: { explicit?: boolean; nested?: boolean }) {
  const [open, setOpen] = useState(false);
  const [childOpen, setChildOpen] = useState(false);
  const alternate = useRef<HTMLButtonElement>(null);
  return <>
    <button type="button" onClick={() => setOpen(true)}>Open parent</button>
    <button type="button" ref={alternate}>Return here</button>
    <Drawer open={open} onClose={() => setOpen(false)} title="Parent" testId="parent" returnFocusRef={explicit ? alternate : undefined}>
      {nested ? <button type="button" onClick={() => setChildOpen(true)}>Open child</button> : "Parent content"}
      <Drawer open={childOpen} onClose={() => setChildOpen(false)} title="Child" testId="child">Child content</Drawer>
    </Drawer>
  </>;
}

it("restores the focused launcher for a controlled drawer without Dialog.Trigger", async () => {
  render(<ControlledDrawers />);
  const launcher = screen.getByRole("button", { name: "Open parent" });
  launcher.focus();
  fireEvent.click(launcher);
  expect(screen.getByRole("dialog")).toBeInTheDocument();
  fireEvent.keyDown(document, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  await waitFor(() => expect(launcher).toHaveFocus());
});

it("prefers an explicit return target over the launcher", async () => {
  render(<ControlledDrawers explicit />);
  const launcher = screen.getByRole("button", { name: "Open parent" });
  launcher.focus();
  fireEvent.click(launcher);
  fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "Return here" })).toHaveFocus());
});

it("restores nested drawer focus inside the parent before returning to the page", async () => {
  render(<ControlledDrawers nested />);
  const launcher = screen.getByRole("button", { name: "Open parent" });
  launcher.focus();
  fireEvent.click(launcher);
  const childLauncher = screen.getByRole("button", { name: "Open child" });
  childLauncher.focus();
  fireEvent.click(childLauncher);
  fireEvent.click(within(screen.getByTestId("child")).getByRole("button", { name: "Close drawer" }));
  await waitFor(() => expect(childLauncher).toHaveFocus());
  expect(screen.getByTestId("parent")).toBeInTheDocument();
  fireEvent.click(within(screen.getByTestId("parent")).getByRole("button", { name: "Close drawer" }));
  await waitFor(() => expect(launcher).toHaveFocus());
});


it("restores Safari pointer-invoked drawers without requiring native button focus", async () => {
  render(<><PointerActionFocus /><ControlledDrawers nested /></>);
  const launcher = screen.getByRole("button", { name: "Open parent" });
  expect(launcher).not.toHaveFocus();
  fireEvent.click(launcher, { button: 0, detail: 1 });
  const childLauncher = screen.getByRole("button", { name: "Open child" });
  fireEvent.click(childLauncher, { button: 0, detail: 1 });
  fireEvent.click(within(screen.getByTestId("child")).getByRole("button", { name: "Close drawer" }), { button: 0, detail: 1 });
  await waitFor(() => expect(childLauncher).toHaveFocus());
  fireEvent.click(within(screen.getByTestId("parent")).getByRole("button", { name: "Close drawer" }), { button: 0, detail: 1 });
  await waitFor(() => expect(launcher).toHaveFocus());
});
