import { test, expect } from "@playwright/test";
import {
  semanticColors,
  POLICY_HERO,
  collectionPath,
  openDesign,
  waitForHomeDesks,
  waitForLiveListings,
} from "./design-lock";

test.describe("chrome geometry", () => {
  test("ambient field sits behind the desk and ignores pointer hits", async ({
    page,
  }) => {
    await openDesign(page, "/");
    const orbs = page.locator(".brand-orbs");
    await expect(orbs).toHaveCount(1);
    await expect(orbs).toHaveAttribute("data-desk", "guest");
    await expect(orbs).toHaveCSS("z-index", "0");
    await expect(orbs).toHaveCSS("pointer-events", "none");
    await expect(orbs.getByTestId("ambient-canvas")).toHaveCount(1);
    await expect(orbs.locator(".brand-orb-mark")).toHaveCount(0);
    const content = page.locator(".site-content");
    await expect(content).toHaveCSS("z-index", "1");
    const tracking = await page
      .locator("body")
      .evaluate((el) => getComputedStyle(el).letterSpacing);
    expect(Number.parseFloat(tracking)).toBeCloseTo(-0.176, 2);
  });

  test("search, theme, and connect use consistent rounded chrome", async ({
    page,
  }) => {
    await openDesign(page, "/");
    const colors = await semanticColors(page);
    const search = page.getByTestId("global-search");
    await expect(search).toHaveCSS("border-radius", "12px");
    // The color mode control lives in the Menu drawer.
    await page.getByRole("button", { name: "Menu", exact: true }).click();
    const menu = page.getByTestId("site-menu");
    const theme = menu.getByRole("radiogroup", { name: "Color mode" });
    await expect(theme).toHaveCSS("border-radius", "12px");
    const themeRadius = await theme.evaluate((el) =>
      Number.parseFloat(getComputedStyle(el).borderRadius),
    );
    expect(themeRadius).toBe(12);
    await expect(menu.getByRole("radio", { name: "Dark" })).toHaveCSS(
      "background-color",
      colors.accent,
    );
    await page.keyboard.press("Escape");
    await expect(menu).toBeHidden();
    const connect = page.getByTestId("wallet-button");
    await expect(connect).toHaveClass(/btn-primary/);
    // Labeled desktop actions need breathing room; icon-only mobile controls
    // intentionally remove horizontal padding.
    expect(await connect.evaluate((el) => Number.parseFloat(getComputedStyle(el).paddingInlineStart))).toBeGreaterThanOrEqual(12);
    await page.setViewportSize({ width: 390, height: 900 });
    await expect(connect).toHaveCSS("padding-inline-start", "0px");
    await expect(connect.locator(".header-wallet-label")).toBeHidden();
    await page.setViewportSize({ width: 1440, height: 900 });
    const cart = page.locator("header").getByRole("button", { name: "Cart" });
    await expect(cart).toHaveClass(/btn-ghost/);
    expect(
      Number.parseFloat(
        await connect.evaluate((el) => getComputedStyle(el).borderRadius),
      ),
    ).toBeGreaterThanOrEqual(12);
    expect(
      Number.parseFloat(
        await cart.evaluate((el) => getComputedStyle(el).borderRadius),
      ),
    ).toBeGreaterThanOrEqual(12);
    await expect(page.locator("header .header-actions")).toHaveCount(1);
  });

  test("connected chain keeps the shared purple connect, theme, and cart accents", async ({
    page,
  }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    const colors = await semanticColors(page);
    await page
      .locator(".brand-orbs")
      .evaluate((el) => el.setAttribute("data-desk", "cardano"));
    const cardano = colors.accent;
    await expect(page.getByTestId("wallet-button")).toHaveCSS(
      "background-color",
      cardano,
    );
    await expect(page.getByTestId("wallet-button")).toHaveClass(/btn-primary/);
    await page.getByRole("button", { name: "Menu", exact: true }).click();
    await expect(page.getByTestId("site-menu").getByRole("radio", { name: "Dark" })).toHaveCSS(
      "background-color",
      cardano,
    );
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("site-menu")).toBeHidden();
    await waitForLiveListings(page);
    await page
      .getByTestId("listing-card")
      .filter({ hasText: "Alpha" })
      .getByTestId("add-to-cart")
      .click();
    const count = page.locator("header").getByRole("button", { name: /cart, 1 items/i }).locator("span").last();
    await expect(count).toHaveCSS("color", colors.foreground);
    expect(await count.evaluate(el => getComputedStyle(el, "::before").backgroundColor)).toBe(cardano);
  });

  test("listing Buy is accent and add-to-cart is ghost", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    const colors = await semanticColors(page);
    await waitForLiveListings(page);
    const card = page.getByTestId("listing-card").filter({ hasText: "Alpha" });
    await expect(card.getByRole("button", { name: "Buy" })).toHaveCSS(
      "background-image",
      "none",
    );
    const cartBtn = card.getByTestId("add-to-cart");
    await expect(cartBtn).toHaveClass(/btn-ghost/);
    await expect(cartBtn).not.toHaveClass(/btn-ghost-invert/);
    await expect(cartBtn).toHaveCSS("color", colors.foreground);
    await expect(cartBtn).not.toHaveCSS("background-color", colors.foreground);
    await expect(
      page.locator("header").getByRole("button", { name: /^cart$/i }),
    ).toHaveAttribute("aria-label", "Cart");
  });

  test("adding to cart paints a compact Signal count and a top toast", async ({
    page,
  }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    const colors = await semanticColors(page);
    await waitForLiveListings(page);
    const add = page
      .getByTestId("listing-card")
      .filter({ hasText: "Alpha" })
      .getByTestId("add-to-cart");
    await expect(add).toBeEnabled();
    await add.click();
    await expect(page.getByTestId("toast")).toBeVisible();
    const remove = page
      .getByTestId("listing-card")
      .filter({ hasText: "Alpha" })
      .getByTestId("add-to-cart");
    await expect(remove).toHaveClass(/btn-ghost-invert/);
    await expect(remove).toHaveCSS("background-color", colors.foreground);
    await expect(remove).toHaveCSS("color", colors.background);
    const cart = page
      .locator("header")
      .getByRole("button", { name: /cart, 1 items/i });
    await expect(cart).toBeVisible();
    const badge = cart.locator("span").last();
    await expect(badge).toHaveCSS("font-size", "10px");
    await expect(badge).toHaveCSS("border-radius", "4px");
    await expect(badge).toHaveCSS("color", colors.foreground);
    expect(await badge.evaluate(el => getComputedStyle(el, "::before").backgroundColor)).toBe(colors.accent);
    const toast = page.getByTestId("toast");
    const toastZ = await toast.evaluate(
      (el) => getComputedStyle(el.parentElement!).zIndex,
    );
    expect(Number(toastZ)).toBeGreaterThanOrEqual(95);
  });

  test("shared ranking ranges support keyboard selection on both compact desks", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const market = page.getByTestId("home-ranking-timeframe");
    await market.getByRole("radio", { name: "24h", exact: true }).focus();
    await page.keyboard.press("ArrowRight");
    await expect(market.getByRole("radio", { name: "7d", exact: true })).toBeChecked();
    await expect(page.getByTestId("collection-discovery")).toContainText("last 7 days");
    await expect(page.getByTestId("top-sold")).toContainText("last 7 days");
  });

  test("catalog leaderboard ranks stay muted", async ({ page }) => {
    await openDesign(page, "/collections");
    const colors = await semanticColors(page);
    const rank = page.getByTestId("collection-row").first().locator("span").first();
    await expect(rank).toHaveCSS("color", colors.muted);
  });

  test("ranking rows retain canonical keyboard navigation and compact artwork", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const list = page.getByTestId("home-collections-list");
    await expect(list).toBeVisible();
    await expect(list).not.toHaveClass(/glass|market-card/);
    const rows = list.getByTestId("collection-row");
    await expect(rows.first()).toHaveAttribute("href", /\/collections\/cardano\/[a-f0-9]{56}$/);
    await rows.nth(1).focus();
    await expect(rows.nth(1)).toBeFocused();
    const art = rows.nth(1).getByRole("img");
    const box = (await art.boundingBox())!;
    expect(box.width).toBeLessThanOrEqual(48);
    expect(box.height).toBeLessThanOrEqual(48);
    const href = await rows.nth(1).getAttribute("href");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(new RegExp(`${href}$`));
  });

  test("inline market controls identify their chain", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const chip = page.getByTestId("home-market").getByTestId("home-chain-filter-cardano");
    await expect(chip).toBeVisible();
    await expect(chip).toHaveText("Cardano");
  });

  test("activity badges use compact Signal geometry in the drawer", async ({
    page,
  }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    await page.locator("header").getByTestId("activity-toggle").click();
    const drawer = page.getByTestId("activity-drawer");
    await expect(drawer).toBeVisible();
    const chip = drawer.locator(".chip").first();
    await expect(chip).toHaveCSS("font-size", "12px");
    await expect(chip).toHaveCSS("text-transform", "none");
    await expect(chip).toHaveCSS("border-radius", "5px");
    await expect(chip).toHaveCSS("min-height", "28px");
    const padding = await chip.evaluate((el) => {
      const style = getComputedStyle(el);
      return {
        top: style.paddingTop,
        bottom: style.paddingBottom,
        align: style.alignItems,
      };
    });
    expect(
      Number.parseFloat(padding.top) - Number.parseFloat(padding.bottom),
    ).toBeCloseTo(0);
    expect(padding.align).toBe("center");
    await expect(drawer.getByTestId("activity-thumb").first()).toHaveCSS(
      "width",
      "40px",
    );
    await expect(drawer.getByTestId("activity-thumb").first()).toHaveCSS(
      "height",
      "40px",
    );
  });

  test("market links to the catalog and keeps global activity in the header", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const market = page.getByTestId("home-market");
    await expect(market.getByTestId("collection-discovery").getByRole("link", { name: "All", exact: true })).toHaveCount(0);
    await expect(page.locator("main").getByTestId("activity-toggle")).toHaveCount(0);
    await expect(page.locator("header").getByTestId("activity-toggle")).toBeVisible();
  });

  test("light theme paints primary with the semantic accent", async ({
    page,
  }) => {
    await openDesign(page, collectionPath(POLICY_HERO), "light");
    const colors = await semanticColors(page);
    await waitForLiveListings(page);
    await expect(page.locator(".btn-primary").first()).toHaveCSS(
      "background-image",
      "none",
    );
    await expect(page.locator(".btn-primary").first()).toHaveCSS(
      "color",
      colors.accentInk,
    );
    await expect(page.getByTestId("listing-card").filter({ hasText: "Alpha" }).getByRole("button", { name: "Buy", exact: true })).toHaveCSS("color", colors.accentInk);
    const pro = page.getByRole("contentinfo").getByTestId("pro-tag");
    await expect(pro).toHaveCSS("color", colors.foreground);
    expect(await pro.evaluate(element => getComputedStyle(element, "::before").backgroundColor)).toBe(colors.accent);
  });

  test("reduced motion keeps the ambient field static", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const field = page.getByTestId("ambient-canvas");
    await expect(field).toHaveAttribute("data-motion", "static");
  });

  test("home chain filters remain inline beside the shared range", async ({
    page,
  }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    await expect(page.getByTestId("home-chain-filter-all")).toHaveAttribute(
      "aria-checked",
      "true",
    );
    await expect(page.getByTestId("home-chain-filter-midnight")).toBeDisabled();
  });

  test("main column is 80rem and the wordmark is 17px", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesign(page, "/");
    const width = await page
      .locator("main")
      .evaluate((el) => getComputedStyle(el).maxWidth);
    expect(width).toBe("1280px");
    await expect(
      page.locator("header").getByText("Aggro", { exact: true }),
    ).toHaveCSS("font-size", "17px");
    const mark = page.getByTestId("aggro-mark").first();
    await expect(mark).toHaveAttribute("viewBox", "0 0 32 32");
  });

  test("connect drawer identifies the wallet action and stacks above the scrim", async ({
    page,
  }) => {
    await openDesign(page, "/");
    await page.getByTestId("wallet-button").click();
    const modal = page.getByTestId("wallet-modal");
    await expect(modal).toBeVisible();
    await expect(
      modal.getByRole("heading", { name: "Connect wallet" }),
    ).toBeVisible();
    const z = await modal.evaluate((el) => Number(getComputedStyle(el).zIndex));
    const scrim = await page
      .locator(".drawer-scrim")
      .last()
      .evaluate((el) => Number(getComputedStyle(el).zIndex));
    expect(z).toBeGreaterThan(scrim);
    expect(z).toBeGreaterThanOrEqual(92);
  });
});
