import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within, waitFor } from "@testing-library/react";
import { ThemeProvider } from "next-themes";
import { ActivityDrawer } from "./activity-drawer";
import { SiteHeader } from "./site-header";
import { CartProvider } from "@/lib/cart";
import { CatalogViewProvider } from "@/lib/catalog-view";
import { ToastProvider } from "@/components/toast";
import { THEME_STORAGE_KEY } from "@aggro/types";

vi.mock("next/navigation", () => ({
  usePathname: () => "/",
  useRouter: () => ({ push: vi.fn() }),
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
            <ActivityDrawer />
          </CatalogViewProvider>
        </CartProvider>
      </ToastProvider>
    </ThemeProvider>,
  );
}

describe("SiteHeader", () => {
  it("keeps essential actions in the bar and appearance preferences in the menu", () => {
    renderHeader();
    const header = screen.getByRole("banner");
    expect(header).toHaveClass("site-header");
    expect(screen.getByTestId("pro-tag")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Market" })).toHaveAttribute("href", "/");
    expect(screen.getByRole("link", { name: "Collections" })).toHaveAttribute("href", "/collections");
    expect(within(screen.getByRole("navigation", { name: "Main navigation" })).queryByRole("link", { name: "Protocol" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Redemptions" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Lend" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Inventory" })).not.toBeInTheDocument();
    const menu = screen.getByRole("button", { name: "Menu" });
    expect(screen.getByRole("button", { name: "Search", exact: true })).toHaveAttribute("aria-haspopup", "dialog");
    expect(screen.getByTestId("wallet-button")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Cart", exact: true })).toBeInTheDocument();
    expect(menu).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByTestId("site-menu")).not.toBeInTheDocument();
    fireEvent.click(menu);
    expect(menu).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByTestId("site-menu")).toBeInTheDocument();
    const drawer = within(screen.getByTestId("site-menu"));
    expect(drawer.getByRole("link", { name: "Market" })).toBeInTheDocument();
    expect(drawer.getByRole("link", { name: "Protocol" })).toHaveAttribute("href", "/protocol");
    const menuItems = within(drawer.getByRole("navigation", { name: "Menu navigation" })).getAllByRole("link").map(el => el.textContent?.trim());
    expect(menuItems).toEqual(["Market", "Collections", "Favorites", "Fee benefits", "Protocol"]);
    const nav = drawer.getByRole("navigation", { name: "Menu navigation" });
    const order = [...nav.children].map(el => el.textContent?.trim());
    expect(order.slice(0, 2)).toEqual(["Market", "Collections"]);
    expect(order[2]).toMatch(/Activity/);
    expect(order.slice(3)).toEqual(["Favorites", "Fee benefits", "Protocol"]);
    expect(within(nav).getByRole("button", { name: /Activity/ })).toHaveClass("text-muted", "hover:text-foreground");
    expect(drawer.queryByRole("link", { name: "Redemptions" })).not.toBeInTheDocument();
    expect(drawer.getByRole("link", { name: "Market" })).toHaveClass("nav-tab");
    const appearance = drawer.getByRole("region", { name: "Appearance" });
    const navigation = drawer.getByRole("navigation", { name: "Menu navigation" });
    expect(appearance.compareDocumentPosition(navigation) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(drawer.queryByRole("tooltip")).not.toBeInTheDocument();
    fireEvent.click(drawer.getByRole("button", { name: "About ambience" }));
    expect(drawer.getByRole("tooltip")).toHaveTextContent("Reduced-motion preferences always take priority.");
    fireEvent.keyDown(window, { key: "Escape" });
    expect(drawer.queryByRole("tooltip")).not.toBeInTheDocument();
    expect(screen.getByTestId("site-menu")).toBeInTheDocument();
    expect(drawer.getByRole("button", { name: /interactive ambience/i })).toBeInTheDocument();
    expect(drawer.getByRole("radiogroup", { name: "Color mode" })).toHaveClass("rounded-[var(--radius-control)]");
  });

  it("carries the footer's X link and chain coverage in a trailing About block", () => {
    renderHeader();
    fireEvent.click(screen.getByRole("button", { name: "Menu" }));
    const drawer = within(screen.getByTestId("site-menu"));
    const about = drawer.getByRole("region", { name: "About" });
    const x = within(about).getByRole("link", { name: "Aggro on X (@aggro_pro)" });
    expect(x).toHaveAttribute("href", "https://x.com/aggro_pro");
    expect(x).toHaveAttribute("target", "_blank");
    expect(x).toHaveAttribute("rel", "noopener noreferrer");
    expect(about).toHaveTextContent("Cardano");
    expect(about).toHaveTextContent("Midnight");
    expect(about).toHaveTextContent("Coming soon");
    const legal = within(within(about).getByRole("navigation", { name: "About links" }));
    expect(legal.getByRole("link", { name: "Privacy policy" })).toHaveAttribute("href", "/privacy");
    expect(legal.getByRole("link", { name: "Terms of service" })).toHaveAttribute("href", "/terms");
    expect(within(about).getAllByRole("link")).toHaveLength(3);
    const nav = drawer.getByRole("navigation", { name: "Menu navigation" });
    expect(nav.compareDocumentPosition(about) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(nav).queryByRole("link", { name: /Aggro on X/ })).not.toBeInTheDocument();
  });

  it("keeps the theme toggle in the menu drawer only", () => {
    renderHeader();
    expect(screen.queryByRole("radiogroup", { name: "Color mode" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Menu" }));
    expect(within(screen.getByTestId("site-menu")).getByRole("radiogroup", { name: "Color mode" })).toBeInTheDocument();
  });

  it("renders every drawer link row with the same component classes", () => {
    renderHeader();
    fireEvent.click(screen.getByRole("button", { name: "Menu" }));
    const drawer = within(screen.getByTestId("site-menu"));
    const about = within(drawer.getByRole("navigation", { name: "About links" })).getAllByRole("link");
    // Aggro on X is listed with the legal links in one list, not in a separate group.
    expect(about.map((link) => link.textContent)).toEqual(["Aggro on X", "Privacy policy", "Terms of service"]);
    const classes = (link: HTMLElement) => [...link.classList].sort().join(" ");
    for (const link of about) expect(classes(link)).toBe(classes(about[0]!));
    // Rows of the main menu list share that recipe apart from the active-state colour.
    const strip = (value: string) => value.split(" ").filter((name) => name !== "text-foreground" && name !== "text-muted" && !name.startsWith("hover:text")).join(" ");
    const main = within(drawer.getByRole("navigation", { name: "Menu navigation" })).getAllByRole("link");
    for (const link of main) expect(strip(classes(link))).toBe(strip(classes(about[0]!)));
    // Every row in the group has its icon in the same leading slot, sized and spaced like the main menu rows.
    const iconClass = (link: HTMLElement) => {
      const icons = link.querySelectorAll("svg");
      expect(icons).toHaveLength(1);
      expect(link.firstElementChild?.firstElementChild).toBe(icons[0]);
      return icons[0]!.getAttribute("class")?.split(" ").filter((name) => !name.startsWith("lucide")).sort().join(" ");
    };
    const expected = iconClass(main[0]!);
    for (const link of [...main, ...about]) expect(iconClass(link)).toBe(expected);
  });

  it("marks the active Market destination", () => {
    renderHeader();
    expect(screen.getByRole("link", { name: "Market" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Collections" })).toHaveClass("text-muted");
  });
});


it("returns Activity to the persistent Menu trigger after its transient launcher unmounts", async () => {
  renderHeader();
  const menu = screen.getByRole("button", { name: "Menu" });
  fireEvent.click(menu, { button: 0, detail: 1 });
  const transient = within(screen.getByTestId("site-menu")).getByTestId("activity-toggle");
  fireEvent.click(transient, { button: 0, detail: 1 });
  await waitFor(() => expect(screen.queryByTestId("site-menu")).not.toBeInTheDocument());
  expect(transient.isConnected).toBe(false);
  expect(screen.getByTestId("activity-drawer")).toBeInTheDocument();
  fireEvent.keyDown(document, { key: "Escape" });
  await waitFor(() => expect(screen.queryByTestId("activity-drawer")).not.toBeInTheDocument());
  await waitFor(() => expect(menu).toHaveFocus());
});

it("returns desktop Activity to its own actual invoker without native pointer focus", async () => {
  renderHeader();
  const activity = screen.getByTestId("activity-toggle");
  expect(activity).not.toHaveFocus();
  fireEvent.click(activity, { button: 0, detail: 1 });
  fireEvent.keyDown(document, { key: "Escape" });
  await waitFor(() => expect(activity).toHaveFocus());
});


it("shares destination glyphs between desktop and menu navigation", () => {
  renderHeader();
  const desktop = within(screen.getByRole("navigation", { name: "Main navigation" }));
  const market = desktop.getByRole("link", { name: "Market" });
  const collections = desktop.getByRole("link", { name: "Collections" });
  expect(market.querySelector("svg")).toHaveClass("lucide-compass");
  expect(collections.querySelector("svg")).toHaveClass("lucide-grid-2x2");
  expect(market.firstElementChild).toHaveClass("items-center", "gap-2");
  const menu = screen.getByRole("button", { name: "Menu" });
  expect(menu).toHaveClass("size-11", "rounded-[var(--radius-control)]");
  expect(screen.getByRole("button", { name: "Search", exact: true })).toHaveClass("size-11");
  fireEvent.click(menu);
  const drawer = within(screen.getByRole("navigation", { name: "Menu navigation" }));
  expect(drawer.getByRole("link", { name: "Market" }).querySelector("svg")).toHaveClass("lucide-compass");
  expect(drawer.getByRole("link", { name: "Collections" }).querySelector("svg")).toHaveClass("lucide-grid-2x2");
});


it("opens compact search and returns keyboard focus to its persistent trigger", async () => {
  renderHeader();
  const search = screen.getByRole("button", { name: "Search", exact: true });
  fireEvent.click(search, { button: 0, detail: 1 });
  expect(search).toHaveAttribute("aria-expanded", "true");
  const dialog = screen.getByTestId("site-search");
  await waitFor(() => expect(within(dialog).getByRole("combobox")).toHaveFocus());
  fireEvent.keyDown(document, { key: "Escape" });
  await waitFor(() => expect(screen.queryByTestId("site-search")).not.toBeInTheDocument());
  await waitFor(() => expect(search).toHaveFocus());
  expect(search).toHaveAttribute("aria-expanded", "false");
});
