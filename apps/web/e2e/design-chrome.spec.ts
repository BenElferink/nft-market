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
    await expect(theme).toHaveClass(/rounded-full/);
    const themeRadius = await theme.evaluate((el) => Number.parseFloat(getComputedStyle(el).borderRadius));
    expect(themeRadius).toBeGreaterThan(1000);
    await expect(page.getByRole("radio", { name: "Dark" })).toHaveCSS(
      "background-color",
      DARK.accent,
    );
    const connect = page.getByTestId("wallet-button");
    await expect(connect).toHaveClass(/btn-primary/);
    const cart = page.locator("header").getByRole("button", { name: "Cart" });
    await expect(cart).toHaveClass(/btn-ghost/);
    const themeRadiusValue = await page
      .getByRole("radiogroup", { name: "Color mode" })
      .evaluate((el) => getComputedStyle(el).borderRadius);
    await expect(connect).toHaveCSS("border-radius", themeRadiusValue);
    await expect(cart).toHaveCSS("border-radius", themeRadiusValue);
    await expect(page.locator("header .header-actions")).toHaveCount(0);
  });

  test("connected chain color is shared by connect, theme, and cart accents", async ({ page }) => {
    await openDesign(page, "/");
    await page.locator(".brand-orbs").evaluate((el) => el.setAttribute("data-desk", "cardano"));
    const cardano = DARK.cardano;
    await expect(page.getByTestId("wallet-button")).toHaveCSS("background-color", cardano);
    const themeRadius = await page
      .getByRole("radiogroup", { name: "Color mode" })
      .evaluate((el) => getComputedStyle(el).borderRadius);
    await expect(page.getByTestId("wallet-button")).toHaveCSS("border-radius", themeRadius);
    await expect(page.getByRole("radio", { name: "Dark" })).toHaveCSS("background-color", cardano);
    await waitForLiveListings(page);
    await page.getByTestId("listing-card").filter({ hasText: "Alpha" }).getByTestId("add-to-cart").click();
    await expect(page.locator("header").getByRole("button", { name: /cart, 1 items/i }).locator("span").last())
      .toHaveCSS("background-color", cardano);
  });

  test("listing Buy is accent and add-to-cart is ghost", async ({ page }) => {
    await openDesign(page, "/");
    await waitForLiveListings(page);
    const card = page.getByTestId("listing-card").filter({ hasText: "Alpha" });
    await expect(card.getByRole("link", { name: "Buy" })).toHaveCSS("background-image", "none");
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

  test("ranked list view keeps the feed unboxed and uses row dividers only", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    await page.getByTestId("top-sold").getByRole("radio", { name: "List" }).click();
    const list = page.getByTestId("top-sold-list");
    await expect(list).toBeVisible();
    await expect(list).not.toHaveClass(/glass|market-card/);
    await expect(list).toHaveCSS("border-radius", "0px");
    await expect(list).toHaveCSS("border-top-width", "0px");
    await expect(list).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    await expect(list.locator(":scope > li").first()).toHaveCSS("border-bottom-width", "1px");
    await expect(list.locator(":scope > li").last()).toHaveCSS("border-bottom-width", "0px");
  });

  test("landing chain chips center their logos with balanced padding", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const chip = page.locator(".hero-venue-banner .chip").first();
    await expect(chip).toBeVisible();
    await expect(chip).toHaveCSS("font-size", "12px");
    const metrics = await chip.evaluate((el) => {
      const style = getComputedStyle(el);
      const chipRect = el.getBoundingClientRect();
      const logoRect = el.querySelector(".chain-mark")?.getBoundingClientRect();
      return {
        paddingTop: style.paddingTop,
        paddingBottom: style.paddingBottom,
        centerOffset: logoRect
          ? Math.abs((logoRect.top + logoRect.bottom) / 2 - (chipRect.top + chipRect.bottom) / 2)
          : Infinity,
      };
    });
    expect(metrics.paddingTop).toBe(metrics.paddingBottom);
    expect(metrics.centerOffset).toBeLessThan(1);
  });

  test("activity chips are readable, vertically balanced pills in the drawer", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    await page.locator("header").getByTestId("activity-toggle").click();
    const drawer = page.getByTestId("activity-drawer");
    await expect(drawer).toBeVisible();
    const chip = drawer.locator(".chip").first();
    await expect(chip).toHaveCSS("font-size", "12px");
    await expect(chip).toHaveCSS("text-transform", "none");
    const padding = await chip.evaluate((el) => {
      const style = getComputedStyle(el);
      return { top: style.paddingTop, bottom: style.paddingBottom, align: style.alignItems };
    });
    expect(Number.parseFloat(padding.top) - Number.parseFloat(padding.bottom)).toBeCloseTo(1.6);
    expect(padding.align).toBe("center");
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
    await expect(page.locator(".btn-primary").first()).toHaveCSS("background-image", "none");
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
