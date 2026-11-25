import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { NavProgress } from "./nav-progress";

const pathname = vi.hoisted(() => ({ current: "/" }));

vi.mock("next/navigation", () => ({
  usePathname: () => pathname.current,
}));

afterEach(() => {
  cleanup();
  pathname.current = "/";
  document.body.innerHTML = "";
});

describe("NavProgress", () => {
  it("shows a progress bar on internal link mousedown", async () => {
    document.body.innerHTML = '<a href="/collections">Collections</a>';
    render(<NavProgress />);
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
    fireEvent.mouseDown(document.querySelector("a")!, { button: 0 });
    await waitFor(() => expect(screen.getByRole("progressbar")).toBeInTheDocument());
  });

  it("shows the bar for keyboard activation, which fires click without mousedown", async () => {
    document.body.innerHTML = '<a href="/collections/cardano/abc">Collection</a>';
    render(<NavProgress />);
    fireEvent.click(document.querySelector("a")!, { button: 0 });
    await waitFor(() => expect(screen.getByRole("progressbar")).toBeInTheDocument());
  });

  it("ignores modified clicks and same-route links", async () => {
    document.body.innerHTML = '<a href="/">Market</a><a href="/collections">Collections</a>';
    render(<NavProgress />);
    fireEvent.mouseDown(document.querySelectorAll("a")[0]!, { button: 0 });
    await waitFor(() => expect(screen.queryByRole("progressbar")).not.toBeInTheDocument());
    fireEvent.mouseDown(document.querySelectorAll("a")[1]!, { button: 0, metaKey: true });
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  });
});
