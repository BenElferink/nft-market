import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { ThemeProvider } from "next-themes";
import { SiteHeader } from "./site-header";
import { CartProvider } from "@/lib/cart";
import { CatalogViewProvider } from "@/lib/catalog-view";
import { ToastProvider } from "@/components/toast";
import { THEME_STORAGE_KEY } from "@aggro/types";

vi.mock("next/navigation", () => ({
  usePathname: () => "/",
}));

afterEach(() => {
  cleanup();
  localStorage.clear();
});

function renderHeader() {
  return render(
    <ThemeProvider attribute="class" defaultTheme="dark" storageKey={THEME_STORAGE_KEY}>
      <ToastProvider>
        <CartProvider>
          <CatalogViewProvider>
            <SiteHeader />
          </CatalogViewProvider>
        </CartProvider>
      </ToastProvider>
    </ThemeProvider>,
  );
}

describe("SiteHeader", () => {
  it("is sticky glass with only Market and Collections plus a Menu for small screens", () => {
    renderHeader();
    const header = screen.getByRole("banner");
    expect(header).toHaveClass("site-header");
    expect(screen.getByTestId("pro-tag")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Market" })).toHaveAttribute("href", "/");
    expect(screen.getByRole("link", { name: "Collections" })).toHaveAttribute("href", "/collections");
    expect(screen.queryByRole("link", { name: "Lend" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Inventory" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Menu" })).toHaveClass("md:hidden");
    expect(screen.getByRole("button", { name: "Menu" })).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(screen.getByRole("button", { name: "Menu" }));
    expect(screen.getByRole("button", { name: "Menu" })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getAllByRole("link", { name: "Market" })).toHaveLength(2);
  });

  it("paints the active Market pill on glass-strong", () => {
    renderHeader();
    expect(screen.getByRole("link", { name: "Market" })).toHaveClass("bg-[var(--glass-strong)]");
    expect(screen.getByRole("link", { name: "Collections" })).toHaveClass("text-muted");
  });
});
