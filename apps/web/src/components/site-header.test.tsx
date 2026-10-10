import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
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
  it("keeps the wordmark in the bar and puts the rest in a Menu drawer", () => {
    renderHeader();
    const header = screen.getByRole("banner");
    expect(header).toHaveClass("site-header");
    expect(screen.getByTestId("pro-tag")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Market" })).toHaveAttribute("href", "/");
    expect(screen.getByRole("link", { name: "Collections" })).toHaveAttribute("href", "/collections");
    expect(screen.queryByRole("link", { name: "Lend" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Inventory" })).not.toBeInTheDocument();
    const menu = screen.getByRole("button", { name: "Menu" });
    expect(menu).toHaveClass("lg:hidden");
    expect(menu).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByTestId("site-menu")).not.toBeInTheDocument();
    fireEvent.click(menu);
    expect(menu).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByTestId("site-menu")).toBeInTheDocument();
    const drawer = within(screen.getByTestId("site-menu"));
    expect(drawer.getByRole("link", { name: "Market" })).toBeInTheDocument();
    expect(drawer.getByTestId("global-search")).toBeInTheDocument();
    expect(drawer.getByTestId("wallet-button")).toBeInTheDocument();
    expect(drawer.getByRole("button", { name: "Cart" })).toBeInTheDocument();
    expect(drawer.getByTestId("wallet-button")).toHaveClass("header-control", "rounded-full");
    expect(drawer.getByRole("button", { name: "Cart" })).toHaveClass("header-control", "rounded-full");
    expect(drawer.getByRole("radiogroup", { name: "Color mode" })).toHaveClass("rounded-full");
  });

  it("paints the active Market pill on glass-strong", () => {
    renderHeader();
    expect(screen.getByRole("link", { name: "Market" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Collections" })).toHaveClass("text-muted");
  });
});
