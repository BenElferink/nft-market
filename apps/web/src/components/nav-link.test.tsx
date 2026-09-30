import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { NavLink } from "./nav-link";

vi.mock("next/link", () => ({
  default: ({
    href,
    children,
    className,
  }: {
    href: string;
    children: React.ReactNode;
    className?: string;
  }) => (
    <a href={href} className={className}>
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
});
