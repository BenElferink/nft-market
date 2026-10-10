import { test, expect } from "@playwright/test";
import {
  DARK,
  LIGHT,
  openDesign,
  openFilterDrawer,
  waitForHomeDesks,
  waitForLiveListings,
} from "./design-lock";

test.describe("chrome geometry", () => {
  test("brand orbs sit behind the desk and ignore pointer hits", async ({ page }) => {
    await openDesign(page, "/");
    const orbs = page.locator(".brand-orbs");
    await expect(orbs).toHaveCount(1);
    await expect(orbs).toHaveAttribute("data-desk", "guest");
    await expect(orbs).toHaveCSS("z-index", "0");
    await expect(orbs).toHaveCSS("pointer-events", "none");
    await expect(orbs.locator(".brand-orb")).toHaveCount(4);
    await expect(orbs.locator(".brand-orb-mark")).toHaveCount(0);
    const content = page.locator(".site-content");
    await expect(content).toHaveCSS("z-index", "1");
    const tracking = await page.locator("body").evaluate((el) => getComputedStyle(el).letterSpacing);
    expect(Number.parseFloat(tracking)).toBeCloseTo(-0.176, 2);
  });

  test("search, theme, and connect use consistent rounded chrome", async ({ page }) => {
    await openDesign(page, "/");
    const search = page.getByTestId("global-search");
    await expect(search).toHaveCSS("border-radius", "999px");
    const theme = page.getByRole("radiogroup", { name: "Color mode" });
    await expect(theme).toHaveClass(/rounded-xl/);
    const radius = await theme.evaluate((el) => getComputedStyle(el).borderRadius);
    expect(Number.parseFloat(radius)).toBeLessThan(20);
    await expect(page.getByRole("radio", { name: "Dark" })).toHaveCSS(
      "background-color",
      DARK.accent,
    );
    const connect = page.getByTestId("wallet-button");
    await expect(connect).toHaveClass(/btn-primary/);
    await expect(connect).toHaveCSS("border-radius", "12.8px");
    await expect(page.locator("header").getByRole("button", { name: "Cart" })).toHaveClass(
      /btn-ghost/,
    );
  });

  test("listing Buy is accent and add-to-cart is ghost", async ({ page }) => {
    await openDesign(page, "/");
    await waitForLiveListings(page);
    const card = page.getByTestId("listing-card").filter({ hasText: "Alpha" });
    await expect(card.getByRole("link", { name: "Buy" })).toHaveCSS("background-image", /linear-gradient/);
    const cartBtn = card.getByTestId("add-to-cart");
    await expect(cartBtn).toHaveClass(/btn-ghost/);
    await expect(cartBtn).not.toHaveClass(/btn-ghost-invert/);
    await expect(cartBtn).toHaveCSS("color", DARK.foreground);
    await expect(cartBtn).not.toHaveCSS("background-color", DARK.foreground);
    await expect(page.locator("header").getByRole("button", { name: /^cart$/i })).toHaveAttribute(
      "aria-label",
      "Cart",
    );
  });

  test("adding to cart paints a 10px accent count and a top toast", async ({ page }) => {
    await openDesign(page, "/");
    await waitForLiveListings(page);
    const add = page.getByTestId("listing-card").filter({ hasText: "Alpha" }).getByTestId("add-to-cart");
    await expect(add).toBeEnabled();
    await add.click();
    await expect(page.getByTestId("toast")).toBeVisible();
    const remove = page.getByTestId("listing-card").filter({ hasText: "Alpha" }).getByTestId("add-to-cart");
    await expect(remove).toHaveClass(/btn-ghost-invert/);
    await expect(remove).toHaveCSS("background-color", DARK.foreground);
    await expect(remove).toHaveCSS("color", DARK.background);
    const cart = page.locator("header").getByRole("button", { name: /cart, 1 items/i });
    await expect(cart).toBeVisible();
    const badge = cart.locator("span").last();
    await expect(badge).toHaveCSS("font-size", "10px");
    await expect(badge).toHaveCSS("background-color", DARK.accent);
    await expect(badge).toHaveCSS("color", DARK.accentInk);
    const toast = page.getByTestId("toast");
    const toastZ = await toast.evaluate((el) => getComputedStyle(el.parentElement!).zIndex);
    expect(Number(toastZ)).toBeGreaterThanOrEqual(95);
  });

  test("top sold snaps and ranks #1 in accent", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const carousel = page.getByTestId("top-sold-carousel");
    await expect(carousel).toHaveCSS("scroll-snap-type", "x mandatory");
    await expect(page.getByTestId("sale-card").first().getByText("#1")).toHaveClass(/chip-accent/);
    await expect(page.getByTestId("sale-sold-at").first()).toHaveCSS("text-transform", "uppercase");
    await expect(page.getByTestId("sale-sold-at").first()).toHaveCSS("font-size", "16px");
  });

  test("home collection ranks stay muted in list view", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const rank = page.getByTestId("collection-row").first().locator("span").first();
    await expect(rank).toHaveCSS("color", DARK.muted);
  });

  test("activity chips stay 10px on the activity drawer tape", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    await page.locator("header").getByTestId("activity-toggle").click();
    const drawer = page.getByTestId("activity-drawer");
    await expect(drawer).toBeVisible();
    const chip = drawer.locator(".chip").first();
    await expect(chip).toHaveCSS("font-size", "10px");
    await expect(chip).toHaveCSS("text-transform", "none");
    await expect(drawer.getByTestId("activity-thumb").first()).toHaveCSS("width", "40px");
    await expect(drawer.getByTestId("activity-thumb").first()).toHaveCSS("height", "40px");
  });

  test("offline hero chip has no pulse animation", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const status = page.getByTestId("live-badge");
    await expect(status).toHaveText(/offline/i);
    await expect(status).toHaveAttribute("data-live", "false");
    await expect(status.locator(".pulse-dot")).toHaveCount(0);
    await expect(page.locator("main").getByRole("link", { name: "Collections" })).toHaveCount(0);
    await expect(page.locator("main").getByTestId("activity-toggle")).toHaveCount(0);
  });

  test("light theme paints primary with the locked accent", async ({ page }) => {
    await openDesign(page, "/", "light");
    await waitForLiveListings(page);
    await expect(page.locator(".btn-primary").first()).toHaveCSS("background-image", /linear-gradient/);
    await expect(page.locator(".btn-primary").first()).toHaveCSS("color", LIGHT.accentInk);
    await expect(page.locator("main").getByText("Buy", { exact: true }).first()).toHaveCSS(
      "color",
      LIGHT.up,
    );
    await expect(page.getByTestId("footer-pro")).toHaveCSS("color", LIGHT.accent);
  });

  test("reduced motion freezes orbs into circles", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const orb = page.locator('.brand-orb[data-orb="1"]');
    await expect(orb).toHaveCSS("border-radius", "50%");
  });

  test("home chain filters live in the shared desk drawer", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    await openFilterDrawer(page, "top-sold");
    await expect(page.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    await expect(page.getByTestId("chain-filter-midnight")).toBeDisabled();
  });

  test("main column is 80rem and the wordmark is 17px", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesign(page, "/");
    const width = await page.locator("main").evaluate((el) => getComputedStyle(el).maxWidth);
    expect(width).toBe("1280px");
    await expect(page.locator("header").getByText("Aggro", { exact: true })).toHaveCSS(
      "font-size",
      "17px",
    );
    const mark = page.getByTestId("aggro-mark").first();
    await expect(mark).toHaveAttribute("viewBox", "0 0 32 32");
  });

  test("connect drawer kicker is Cardano and stacks above the scrim", async ({ page }) => {
    await openDesign(page, "/");
    await page.getByTestId("wallet-button").click();
    const modal = page.getByTestId("wallet-modal");
    await expect(modal).toBeVisible();
    await expect(page.getByTestId("drawer-header").getByText("Cardano")).toHaveCSS(
      "text-transform",
      "uppercase",
    );
    const z = await modal.evaluate((el) => Number(getComputedStyle(el).zIndex));
    const scrim = await page.locator(".drawer-scrim").last().evaluate((el) =>
      Number(getComputedStyle(el).zIndex),
    );
    expect(z).toBeGreaterThan(scrim);
    expect(z).toBeGreaterThanOrEqual(92);
  });
});
