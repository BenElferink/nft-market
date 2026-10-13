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
    await expect(first.getByTestId("venue-badge")).toHaveText("CNFT.io");
    await expect(first).toContainText("₳39");
    await expect(page.getByTestId("policy-lock")).toHaveAttribute("data-locked", "true");
    await expect(page.getByTestId("policy-lock")).toHaveCSS("white-space", "nowrap");
  });

  test("Ion Vault shows CIP-68 assets and an open policy", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_ION));
    await expect(page.getByRole("heading", { name: "Ion Vault" })).toBeVisible();
    const quotes = page.getByTestId("collection-quotes");
    await expect(quotes.locator("[data-quote=assets]")).toContainText("CIP-68");
    await expect(page.getByTestId("policy-lock")).toHaveAttribute("data-locked", "false");
    await expect(page.getByTestId("policy-lock")).toHaveClass(/text-down/);
    await expect(quotes.getByText(/CIP-68/)).toHaveCSS("text-overflow", "ellipsis");
  });

  test("Ion Dust badges Token and Genesis House badges Ion 04", async ({ page }) => {
    await openDesign(page, "/");
    await waitForLiveListings(page);
    await expect(
      page.getByTestId("listing-card").filter({ hasText: "Ion Dust" }).getByTestId("asset-kind-badge"),
    ).toContainText("Token");
    await openDesign(page, assetPath(UNIT_DUST));
    await expectNotFoundPage(page);
    await openDesign(page, assetPath(UNIT_ION04));
    await expect(page.getByTestId("asset-listing").getByTestId("venue-badge")).toHaveText(
      "Genesis House",
    );
  });

  test("Foxtrot asset keeps CNFT.io with a Cardano chain badge", async ({ page }) => {
    await openDesign(page, assetPath(UNIT_FOXTROT));
    await expect(page.getByRole("heading", { name: "Foxtrot" })).toBeVisible();
    await expect(page.getByTestId("asset-listing").getByTestId("venue-badge")).toHaveText("CNFT.io");
    await expect(page.getByTestId("asset-identity-badges").getByTestId("chain-badge")).toHaveText(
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
    await expect(first.getByTestId("venue-badge")).toHaveText("Flipr");
  });

  test("320px cart drawer fills the viewport width", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, "/");
    await page.locator("header").getByRole("button", { name: "Menu" }).click();
    await page.getByTestId("site-menu").getByRole("button", { name: /^cart$/i }).click();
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
    await expect(page.getByTestId("policy-lock")).toHaveCSS("overflow", "hidden");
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
    await expect(header.getByRole("radiogroup", { name: "Color mode" })).toHaveCount(0);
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

  test("offers tab empty copy sits beside a 20rem depth well", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_RELIC));
    await page.getByRole("tab", { name: /^offers$/i }).click();
    await expect(page.getByRole("tab", { name: /^offers$/i })).toHaveAttribute("aria-selected", "true");
    await expect(page.getByTestId("offer-form")).toBeVisible();
    await expect(page.getByText("No collection offers yet.")).toBeVisible();
    const chart = page.getByTestId("offer-depth-chart");
    const min = await chart.evaluate((el) => getComputedStyle(el).minHeight);
    expect(Number.parseFloat(min)).toBeGreaterThanOrEqual(320);
    await expect(chart).toContainText("No collection offers to chart.");
  });

  test("collection activity drawer uses the collection title as kicker", async ({ page }) => {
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

  test("2560px keeps the venue banner under One feed", async ({ page }) => {
    await page.setViewportSize({ width: 2560, height: 1080 });
    await openDesign(page, "/");
    const copy = page.getByRole("heading", { name: /one feed/i });
    const banner = page.getByTestId("hero-venue-banner");
    const copyBox = await copy.boundingBox();
    const bannerBox = await banner.boundingBox();
    expect(copyBox && bannerBox).toBeTruthy();
    expect(bannerBox!.y).toBeGreaterThan(copyBox!.y);
    expect(bannerBox!.width).toBeGreaterThan(900);
  });

  test("footer stacks under the blurb on a 320px market", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await openDesign(page, "/");
    await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
    const nav = page.locator("footer nav");
    const brand = page.locator("footer p").first();
    const navBox = await nav.boundingBox();
    const brandBox = await brand.boundingBox();
    expect(navBox && brandBox).toBeTruthy();
    expect(navBox!.y).toBeGreaterThan(brandBox!.y);
    await expect(nav.getByRole("link")).toHaveCount(2);
  });

  test("toast stays above an open cart drawer", async ({ page }) => {
    await openDesign(page, "/");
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
    await expect(drawer.getByText("Attributes")).toHaveCSS("text-transform", "uppercase");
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
    ).toHaveText("Jam on Bread");
    await openDesign(page, collectionPath(POLICY_RELIC));
    await expect(
      page.getByTestId("listing-card").filter({ hasText: "Relic #4" }).getByTestId("venue-badge"),
    ).toHaveText("Tokhun");
    await expect(
      page.getByTestId("listing-card").filter({ hasText: "Relic #5" }).getByTestId("venue-badge"),
    ).toHaveText("Token Riot");
  });
});
