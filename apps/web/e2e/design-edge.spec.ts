import { test, expect } from "@playwright/test";
import {
  POLICY_HERO,
  POLICY_ION,
  POLICY_RELIC,
  UNIT_DUST,
  UNIT_FOXTROT,
  UNIT_ION04,
  assetPath,
  collectionPath,
  collectionSettingsPath,
  expectNotFoundPage,
  openDesign,
  prepareDesign,
  waitForLiveListings,
} from "./design-lock";

test.describe("rare desks and overflow", () => {
  test("Heroes price-asc starts at Foxtrot on CNFT.io", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    const first = page.getByTestId("listing-card").first();
    await expect(first).toContainText("Foxtrot");
    await expect(first.getByTestId("venue-badge")).toContainText("CNFT.io");
    await expect(first).toContainText("₳39");
    await expect(page.locator(".collection-profile").getByTestId("policy-lock")).toHaveAttribute("data-locked", "true");
    await expect(page.locator(".collection-profile").getByTestId("policy-lock")).toHaveCSS("white-space", "nowrap");
  });

  test("Ion Vault shows CIP-68 assets and an open policy", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_ION));
    await expect(page.getByRole("heading", { name: "Ion Vault" })).toBeVisible();
    const quotes = page.getByTestId("collection-quotes");
    await expect(quotes.locator("[data-quote=assets]")).toContainText("CIP-68");
    await expect(page.locator(".collection-profile").getByTestId("policy-lock")).toHaveAttribute("data-locked", "false");
    await expect(page.locator(".collection-profile").getByTestId("policy-lock")).toHaveClass(/text-down/);
    await expect(quotes.getByText(/CIP-68/)).toHaveCSS("text-overflow", "ellipsis");
  });

  test("fungible Ion Dust stays excluded and Genesis House badges Ion 04", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_ION));
    await waitForLiveListings(page);
    await expect(
      page.getByTestId("listing-card").filter({ hasText: "Ion Dust" }),
    ).toHaveCount(0);
    await openDesign(page, assetPath(UNIT_DUST));
    await expectNotFoundPage(page);
    await openDesign(page, assetPath(UNIT_ION04));
    await expect(page.getByTestId("asset-listing").getByTestId("venue-badge")).toContainText(
      "Genesis House",
    );
  });

  test("Foxtrot asset keeps CNFT.io with a Cardano chain badge", async ({ page }) => {
    await openDesign(page, assetPath(UNIT_FOXTROT));
    await expect(page.getByRole("heading", { name: "Foxtrot" })).toBeVisible();
    await expect(page.getByTestId("asset-listing").getByTestId("venue-badge")).toContainText("CNFT.io");
    await expect(page.getByTestId("asset-identity-badges").getByTestId("chain-badge")).toContainText(
      "Cardano",
    );
    await expect(page.getByTestId("asset-identity-badges").getByTestId("chain-badge")).toHaveAttribute(
      "data-chain",
      "cardano",
    );
    await expect(page.getByTestId("asset-listing").getByTestId("chain-badge")).toHaveCount(0);
  });

  test("Relic Archive cheapest ask is Flipr", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_RELIC));
    const first = page.getByTestId("listing-card").first();
    await expect(first).toContainText("Relic #3");
    await expect(first.getByTestId("venue-badge")).toContainText("Flipr");
  });

  test("320px cart drawer fills the viewport width", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, "/");
    await page.locator("header").getByRole("button", { name: /^cart$/i }).click();
    const drawer = page.getByTestId("cart-drawer");
    await expect(drawer).toBeVisible();
    const box = await drawer.boundingBox();
    expect(box?.width).toBeGreaterThan(280);
    expect(box?.width).toBeLessThanOrEqual(320);
    expect(box?.x).toBeLessThanOrEqual(8);
  });

  test("320px collection quotes clip instead of wrapping the lock", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, collectionPath(POLICY_HERO));
    const quotes = page.getByTestId("collection-quotes");
    const box = await quotes.boundingBox();
    expect(box?.width).toBeLessThanOrEqual(320);
    await expect(page.locator(".collection-profile").getByTestId("policy-lock")).toHaveCSS("overflow", "hidden");
    const title = page.getByRole("heading", { name: "Aggro Heroes" });
    const titleBox = await title.boundingBox();
    expect(titleBox?.width).toBeLessThan(320);
  });

  test("320px header keeps Aggro and the burger on one line", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, "/");
    const header = page.locator("header");
    const box = await header.boundingBox();
    expect(box?.width).toBeLessThanOrEqual(320);
    expect(box?.height).toBeLessThan(72);
    await expect(header.getByText("Aggro", { exact: true })).toBeVisible();
    await expect(header.getByRole("button", { name: "Menu" })).toBeVisible();
    await expect(header.getByRole("radiogroup", { name: "Color mode" })).not.toBeVisible();
    await expect(header.getByTestId("global-search")).not.toBeVisible();
  });

  test("empty collection and asset searches stay muted", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    await page.getByPlaceholder("Search assets").fill("zzzz-no-hit");
    await expect(page.getByText("No assets match.")).toBeVisible();
    await openDesign(page, "/collections");
    await page.getByPlaceholder("Search collections", { exact: true }).fill("zzzz-no-hit");
    await expect(page.getByText("No collections match.")).toBeVisible();
  });

  test("script-like search stays text and does not open a hit", async ({ page }) => {
    await openDesign(page, "/");
    await page.getByTestId("global-search").fill("<script>alert(1)</script>");
    await expect(page.getByTestId("global-search-results")).toContainText("No matches.");
    await expect(page.getByTestId("global-search-results").locator("script")).toHaveCount(0);
  });

  test("CJK miss in search does not grow the overlay", async ({ page }) => {
    await openDesign(page, "/");
    const field = page.getByTestId("global-search");
    await field.fill("ヒーロー存在しない");
    const results = page.getByTestId("global-search-results");
    await expect(results).toContainText("No matches.");
    const fieldBox = await field.boundingBox();
    const resultsBox = await results.boundingBox();
    expect(resultsBox && fieldBox).toBeTruthy();
    expect(resultsBox!.width).toBeLessThanOrEqual(fieldBox!.width + 8);
  });

  test("offers tab keeps an empty state beside a compact depth well", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_RELIC));
    await page.getByRole("tab", { name: /^offers$/i }).click();
    await expect(page.getByRole("tab", { name: /^offers$/i })).toHaveAttribute("aria-selected", "true");
    await expect(page.getByTestId("offer-form")).toBeVisible();
    await expect(page.getByText("No collection offers yet.")).toBeVisible();
    const chart = page.getByTestId("offer-depth-chart");
    const min = await chart.evaluate((el) => getComputedStyle(el).minHeight);
    expect(Number.parseFloat(min)).toBeGreaterThanOrEqual(256);
    await expect(chart).toContainText("No collection offers to chart.");
  });

  test("collection activity drawer retains collection identity in its title", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    await page.getByTestId("collection-activity-open").click();
    await expect(page.getByTestId("collection-activity-open")).toHaveAttribute("aria-expanded", "true");
    const drawer = page.getByTestId("collection-activity-drawer");
    await expect(drawer).toBeVisible();
    await expect(page.getByTestId("drawer-header")).toContainText("Aggro Heroes");
    const box = await drawer.boundingBox();
    expect(box?.width).toBeLessThanOrEqual(672);
  });

  test("settings redirect stays on the collection desk", async ({ page }) => {
    await prepareDesign(page);
    await page.goto(collectionSettingsPath(POLICY_HERO), { waitUntil: "domcontentloaded" });
    await expect(page).toHaveURL(new RegExp(`${collectionPath(POLICY_HERO)}$`), { timeout: 30_000 });
    await expect(page.getByRole("heading", { name: "Aggro Heroes" })).toBeVisible();
  });

  test("2560px collection market stays centered in the reading column", async ({ page }) => {
    await page.setViewportSize({ width: 2560, height: 1080 });
    await openDesign(page, "/");
    const market = page.getByTestId("home-market");
    const box = await market.boundingBox();
    expect(box).toBeTruthy();
    expect(box!.width).toBeLessThanOrEqual(1280);
    expect(box!.x).toBeGreaterThan(500);
    await expect(page.getByTestId("market-intro").getByRole("heading", { level: 1 })).toBeVisible();
    await expect(market.getByRole("region", { name: "Top sold assets carousel", exact: true })).toBeVisible();
    await expect(market.getByRole("heading", { name: "Top 10 collections", exact: true })).toBeVisible();
    await expect(market.getByTestId("home-collections-list")).toBeVisible();
  });

  test("footer stacks under the blurb on a 320px market", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, "/");
    await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
    const nav = page.getByRole("contentinfo").getByRole("navigation", { name: "Footer" });
    const brand = page.getByRole("contentinfo").getByRole("link", { name: "Aggro PRO home" });
    // Both tops come from one layout read: the feed above the footer is still measuring rows, so two
    // separate boundingBox calls can straddle a resize and compare positions from different layouts.
    const [navHandle, brandHandle] = [await nav.elementHandle(), await brand.elementHandle()];
    expect(navHandle && brandHandle).toBeTruthy();
    const [navTop, brandTop] = await page.evaluate(
      ([navEl, brandEl]) => [navEl.getBoundingClientRect().top, brandEl.getBoundingClientRect().top],
      [navHandle!, brandHandle!],
    );
    expect(navTop).toBeGreaterThan(brandTop);
    await expect(nav.getByRole("link")).toHaveCount(5);
    for (const [label, href] of [["Market", "/"], ["Collections", "/collections"], ["Protocol", "/protocol"], ["Favorites", "/favorites"], ["Fee benefits", "/discounts"]]) {
      await expect(nav.getByRole("link", { name: label, exact: true })).toHaveAttribute("href", href);
    }
  });

  test("toast stays above an open cart drawer", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    await waitForLiveListings(page);
    await page.locator("header").getByRole("button", { name: /^cart$/i }).click();
    await expect(page.getByTestId("cart-drawer")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("cart-drawer")).toHaveCount(0);
    await page
      .getByTestId("listing-card")
      .filter({ hasText: "Alpha" })
      .getByTestId("add-to-cart")
      .click();
    await page.locator("header").getByRole("button", { name: /cart, 1 item/i }).click();
    const drawerZ = await page
      .getByTestId("cart-drawer")
      .evaluate((el) => Number(getComputedStyle(el).zIndex));
    const toastZ = await page
      .getByTestId("toast")
      .evaluate((el) => Number(getComputedStyle(el.parentElement!).zIndex));
    expect(toastZ).toBeGreaterThan(drawerZ);
  });

  test("filter drawer Clear stays disabled until a trait is picked", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    await page.getByTestId("asset-filters-open").click();
    const drawer = page.getByTestId("asset-filters-drawer");
    await expect(drawer.getByRole("button", { name: "Clear" })).toBeDisabled();
    await expect(drawer.getByRole("button", { name: "Done" })).toHaveClass(/btn-primary/);
    await expect(drawer.getByRole("heading", { name: "Filters", exact: true })).toBeVisible();
  });

  test("USD hints never wrap next to ADA", async ({ page }) => {
    await openDesign(page, assetPath(UNIT_FOXTROT));
    const hint = page.getByTestId("usd-hint").first();
    await expect(hint).toHaveCSS("white-space", "nowrap");
    const ask = page.getByTestId("asset-ask");
    const askBox = await ask.boundingBox();
    const hintBox = await hint.boundingBox();
    expect(hintBox!.y).toBeLessThan(askBox!.y + askBox!.height);
  });

  test("owner row stays a single line of muted mono", async ({ page }) => {
    await openDesign(page, assetPath(UNIT_FOXTROT));
    const owner = page.getByTestId("asset-owner");
    await expect(owner).toHaveCSS("text-overflow", /clip|ellipsis/);
    const row = owner.locator("xpath=..");
    await expect(row).toHaveClass(/min-w-0/);
  });

  test("Jam on Bread, Tokhun, and Token Riot still badge their seed asks", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    await expect(
      page.getByTestId("listing-card").filter({ hasText: "Echo" }).getByTestId("venue-badge"),
    ).toContainText("Jam on Bread");
    await openDesign(page, collectionPath(POLICY_RELIC));
    await expect(
      page.getByTestId("listing-card").filter({ hasText: "Relic #4" }).getByTestId("venue-badge"),
    ).toContainText("Tokhun");
    await expect(
      page.getByTestId("listing-card").filter({ hasText: "Relic #5" }).getByTestId("venue-badge"),
    ).toContainText("Token Riot");
  });
});
