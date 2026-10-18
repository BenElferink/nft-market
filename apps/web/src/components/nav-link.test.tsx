import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { NavDrawerLink, NavLink } from "./nav-link";

vi.mock("next/link", () => ({
  default: ({
    href,
    children,
    className,
    "aria-current": ariaCurrent,
  }: {
    href: string;
    children: React.ReactNode;
    className?: string;
    "aria-current"?: React.AriaAttributes["aria-current"];
  }) => (
    <a href={href} className={className} aria-current={ariaCurrent}>
      {children}
    </a>
  ),
  useLinkStatus: () => ({ pending: true }),
}));

afterEach(cleanup);

describe("NavLink", () => {
  it("prefetches and marks pending navigation", () => {
    render(
      <NavLink href="/collections" active={false}>
        Collections
      </NavLink>,
    );
    const link = screen.getByRole("link", { name: "Collections" });
    expect(link).toHaveAttribute("href", "/collections");
    expect(link).toHaveClass("nav-link");
    expect(screen.getByText("Collections")).toHaveAttribute("data-pending", "true");
  });

  it("exposes only the current destination as active", () => {
    render(<><NavLink href="/" active>Market</NavLink><NavLink href="/collections" active={false}>Collections</NavLink></>);
    expect(screen.getByRole("link", { name: "Market" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Collections" })).not.toHaveAttribute("aria-current");
  });
});


it("aligns icons with their labels inside the pending wrapper on both navigation surfaces", () => {
  render(<><NavLink href="/" active><svg aria-hidden="true" />Market</NavLink><NavDrawerLink href="/collections" active={false}><svg aria-hidden="true" />Collections</NavDrawerLink></>);
  for (const label of ["Market", "Collections"]) {
    const link = screen.getByRole("link", { name: label });
    expect(link).toHaveClass("min-h-11", "rounded-[var(--radius-control)]");
    expect(link.firstElementChild).toHaveClass("inline-flex", "items-center", "gap-2");
    expect(link.firstElementChild?.querySelector("svg")).toBeTruthy();
  }
});
