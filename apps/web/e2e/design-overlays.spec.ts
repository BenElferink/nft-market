import { test, expect } from "@playwright/test";
import {
  UNIT_ALPHA,
  assetPath,
  collectionPath,
  POLICY_HERO,
  openDesign,
  waitForLiveListings,
} from "./design-lock";

test.describe("overlays", () => {
  test("connect drawer targets Cardano and disables reserved UTXO chains", async ({
    page,
  }) => {
    await openDesign(page, "/");
    await page
      .locator("header")
      .getByTestId("wallet-button")
      .filter({ visible: true })
      .click();
    const modal = page.getByTestId("wallet-modal");
    await expect(modal).toBeVisible();
    const box = await modal.boundingBox();
    expect(box?.width).toBeGreaterThan(240);
    await expect(page.getByTestId("wallet-chain-picker")).toHaveClass(/seg/);
    await expect(
      page
        .getByTestId("wallet-chain-picker")
        .getByRole("radio", { name: "All" }),
    ).toHaveCount(0);
    await expect(page.getByTestId("wallet-chain-cardano")).toBeVisible();
    await expect(page.getByTestId("wallet-chain-cardano")).toHaveAttribute(
      "aria-checked",
      "true",
    );
    await expect(page.getByTestId("wallet-chain-cardano")).toHaveAttribute(
      "data-active",
      "true",
    );
    await expect(page.getByTestId("wallet-chain-midnight")).toBeDisabled();
    await expect(page.getByTestId("wallet-chain-midnight")).toBeDisabled();
    await expect(page.getByTestId("wallet-native-needed")).toHaveCount(0);
    await expect(page.getByTestId("wallet-detected")).toHaveCount(0);
  });

  test("empty cart drawer copy sits in a 28rem panel", async ({ page }) => {
    await openDesign(page, "/");
    await page
      .locator("header")
      .getByRole("button", { name: /^cart$/i })
      .click();
    const drawer = page.getByTestId("cart-drawer");
    await expect(drawer).toBeVisible();
    await expect(drawer).toHaveCSS("position", "fixed");
    const box = await drawer.boundingBox();
    expect(box?.width).toBeLessThanOrEqual(448);
    expect(box?.x).toBeGreaterThan(200);
    await expect(drawer.getByText(/nothing here yet/i)).toBeVisible();
    await expect(page.getByTestId("fee-breakdown")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveCount(0);
  });

  test("activity drawer fills the panel with thumbs", async ({ page }) => {
    await openDesign(page, "/");
    await page.locator("header").getByTestId("activity-toggle").click();
    const drawer = page.getByTestId("activity-drawer");
    await expect(drawer).toBeVisible();
    const drawerBox = await drawer.boundingBox();
    const feedBox = await drawer.getByTestId("activity-feed").boundingBox();
    expect(drawerBox && feedBox).toBeTruthy();
    expect(feedBox!.height).toBeGreaterThan(drawerBox!.height * 0.75);
    await expect(drawer.getByTestId("activity-thumb").first()).toBeVisible();
    await expect(drawer.getByTestId("event-ago").first()).toBeVisible();
  });

  test("search results float under the field and close on outside click", async ({
    page,
  }) => {
    await openDesign(page, "/");
    const field = page.getByTestId("global-search");
    await field.fill("zzzz-no-hit");
    const results = page.getByTestId("global-search-results");
    await expect(results).toContainText(
      "No matches. Try a collection name or asset ID.",
    );
    const fieldBox = await field.boundingBox();
    const resultsBox = await results.boundingBox();
    expect(fieldBox && resultsBox).toBeTruthy();
    expect(resultsBox!.y).toBeGreaterThan(fieldBox!.y);
    expect(Math.abs(resultsBox!.x - fieldBox!.x)).toBeLessThan(24);
    await page.locator("main").click({ position: { x: 8, y: 8 } });
    await expect(results).toHaveCount(0);
  });

  test("toasts pin to the top right and do not open the cart", async ({
    page,
  }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    await waitForLiveListings(page);
    await page
      .getByTestId("listing-card")
      .filter({ hasText: "Alpha" })
      .getByRole("button", { name: /add to cart/i })
      .click();
    const toast = page
      .getByTestId("toast")
      .filter({ hasText: /added alpha to cart/i });
    await expect(toast).toBeVisible();
    await expect(toast).toHaveAttribute("data-tone", "ok");
    await expect(toast).toHaveClass(/toast-card/);
    const box = await toast.boundingBox();
    const viewport = page.viewportSize();
    expect(box && viewport).toBeTruthy();
    expect(box!.y).toBeGreaterThan(48);
    expect(box!.y).toBeLessThan(140);
    expect(box!.x).toBeGreaterThan(viewport!.width / 2);
    expect(box!.x + box!.width).toBeGreaterThan(viewport!.width - 40);
    await expect(page.getByTestId("cart-drawer")).toHaveCount(0);
  });

  test("buy confirm drawer lists seller then royalties then Aggro", async ({
    page,
  }) => {
    await openDesign(page, assetPath(UNIT_ALPHA));
    await page
      .getByTestId("listing-actions")
      .getByRole("button", { name: "Buy" })
      .click();
    const drawer = page.getByTestId("tx-confirm-drawer");
    await expect(drawer).toBeVisible();
    const text = (await page.getByTestId("fee-breakdown").textContent()) ?? "";
    expect(text.indexOf("Seller")).toBeLessThan(
      text.indexOf("Collection royalties"),
    );
    expect(text.indexOf("Collection royalties")).toBeLessThan(
      text.indexOf("Aggro service fee"),
    );
    await expect(
      page.getByTestId("tx-breakdown-total").getByTestId("usd-hint"),
    ).toBeVisible();
    await page
      .getByTestId("tx-confirm-drawer")
      .getByRole("button", { name: "Close" })
      .click();
    await expect(drawer).toHaveCount(0);
  });

  test("collection filters and settings stack as drawers over the desk", async ({
    page,
  }) => {
    await openDesign(page, collectionPath("a".repeat(56)));
    await page.getByTestId("asset-filters-open").click();
    const filters = page.getByTestId("asset-filters-drawer");
    await expect(filters).toBeVisible();
    const z = await filters.evaluate((el) => getComputedStyle(el).zIndex);
    expect(Number(z)).toBeGreaterThanOrEqual(90);
    await page.getByRole("button", { name: "Done" }).click();
    await expect(filters).toHaveCount(0);
    await page.getByTestId("collection-settings-open").click();
    const settings = page.getByTestId("collection-settings-drawer");
    await expect(settings).toBeVisible();
    await expect(page.getByTestId("owner-gate")).toBeVisible();
    await expect(page.getByTestId("owner-x-link")).toHaveAttribute(
      "href",
      "https://x.com/aggro_pro",
    );
  });

  test("header search hit titles truncate instead of expanding the menu", async ({
    page,
  }) => {
    await openDesign(page, "/");
    await page.getByTestId("global-search").fill("Aggro Heroes");
    const results = page.getByTestId("global-search-results");
    const title = results.locator("a span").first();
    await expect(title).toHaveCSS("text-overflow", "ellipsis");
    const resultsBox = await results.boundingBox();
    const fieldBox = await page.getByTestId("global-search").boundingBox();
    expect(resultsBox && fieldBox).toBeTruthy();
    expect(resultsBox!.width).toBeLessThanOrEqual(fieldBox!.width + 8);
  });
});
