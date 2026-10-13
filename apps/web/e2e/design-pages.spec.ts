import { test, expect } from "@playwright/test";
import {
  POLICY_HERO,
  SEED_SELLER_STAKE,
  SEED_SELLER_STAKE_SHORT,
  UNIT_ALPHA,
  UNIT_BRAVO,
  UNIT_DUST,
  assetPath,
  collectionPath,
  expectCartRedirect,
  expectNotFoundPage,
  openDesign,
  openFilterDrawer,
  prepareDesign,
  waitForHomeDesks,
  waitForLiveListings,
  walletPath,
} from "./design-lock";

test.describe("page geometry", () => {
  test("home shows One feed, the venue banner, and chain badges", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    await waitForLiveListings(page);
    const hero = page.getByRole("heading", { name: /one feed/i });
    const banner = page.getByTestId("hero-venue-banner");
    await expect(hero).toBeVisible();
    await expect(banner).toBeVisible();
    await expect(banner.getByText("Aggro").first()).toBeVisible();
    await expect(banner.getByText("Midnight coming soon").first()).toBeVisible();
    const heroBox = await hero.boundingBox();
    const bannerBox = await banner.boundingBox();
    const stats = page.getByText("24h volume", { exact: true });
    const statsBox = await stats.boundingBox();
    expect(heroBox && bannerBox && statsBox).toBeTruthy();
    expect(bannerBox!.y).toBeGreaterThan(heroBox!.y);
    expect(statsBox!.y).toBeGreaterThan(bannerBox!.y);
    await expect(page.getByTestId("collection-discovery").getByTestId("chain-list-quote").first()).toBeVisible();
    await expect(page.getByTestId("collection-discovery").getByTestId("chain-list-quote").first()).toHaveAttribute(
      "data-chain",
      "cardano",
    );
    await openFilterDrawer(page, "top-sold");
    await expect(page.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    await expect(page.getByTestId("chain-filter-midnight")).toBeDisabled();
    await page.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.locator("header").getByRole("link", { name: "Market" })).toBeVisible();
    await expect(page.locator("header").getByRole("link", { name: "Collections" })).toBeVisible();
    await expect(page.locator("header").getByRole("link", { name: "Lend" })).toHaveCount(0);
    await expect(page.locator("header").getByRole("link", { name: "Inventory" })).toHaveCount(0);
    const card = page.getByTestId("listing-card").first();
    await expect(card).toHaveCSS("overflow", "hidden");
    const radius = await card.evaluate((el) => getComputedStyle(el).borderRadius);
    expect(Number.parseFloat(radius)).toBeGreaterThanOrEqual(14);
    const name = card.locator("a").nth(1);
    await expect(name).toHaveCSS("text-overflow", "ellipsis");
    const badges = card.getByTestId("listing-badges");
    await expect(badges).toHaveAttribute("data-stacked", "true");
    const cardBox = await card.boundingBox();
    const badgeBox = await badges.boundingBox();
    expect(cardBox && badgeBox).toBeTruthy();
    expect(badgeBox!.x).toBeGreaterThan(cardBox!.x + cardBox!.width / 2);
    const sale = page.getByTestId("sale-card").first();
    const rank = sale.getByText("#1");
    const saleBadges = sale.getByTestId("listing-badges");
    const rankBox = await rank.boundingBox();
    const saleBadgeBox = await saleBadges.boundingBox();
    expect(rankBox && saleBadgeBox).toBeTruthy();
    expect(rankBox!.x).toBeLessThan(saleBadgeBox!.x);
    await expect(page.getByTestId("sale-card").first().getByTestId("sale-sold-at")).toBeVisible();
  });

  test("collections catalog is a search-first desk with chain filters", async ({ page }) => {
    await openDesign(page, "/collections");
    await expect(page.getByTestId("top-collections-carousel")).toHaveClass(/sale-carousel/);
    await expect(page.getByPlaceholder("Search collections", { exact: true })).toBeVisible();
    await openFilterDrawer(page, "collection");
    await expect(page.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    await expect(page.getByTestId("chain-filter-midnight")).toBeDisabled();
    await expect(page.getByTestId("chain-badge").first()).toHaveAttribute("data-chain", "cardano");
    const quotes = page.getByTestId("virtual-grid").getByTestId("collection-quotes").first();
    const box = await quotes.boundingBox();
    expect(box?.width).toBeGreaterThan(120);
    await expect(quotes.locator("[data-quote=floor]")).toBeVisible();
    await expect(quotes.locator("[data-quote=volume]")).toBeVisible();
    await expect(quotes.locator("[data-quote=royalty]")).toHaveCount(0);
    await expect(quotes.locator("[data-quote=assets]")).toBeVisible();
  });

  test("asset page stacks media left of the title on desktop", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await openDesign(page, assetPath(UNIT_ALPHA));
    const media = page.getByTestId("asset-media");
    const title = page.getByRole("heading", { level: 1 });
    const mediaBox = await media.boundingBox();
    const titleBox = await title.boundingBox();
    expect(mediaBox && titleBox).toBeTruthy();
    expect(mediaBox!.x).toBeLessThan(titleBox!.x);
    await expect(page.getByTestId("asset-owner")).toHaveCSS("font-family", /mono/);
    await expect(page.getByTestId("asset-ask")).toContainText("₳88");
    await expect(page.getByTestId("asset-ask").getByTestId("usd-hint")).toHaveText("($44.00)");
    const identity = page.getByTestId("asset-identity-badges");
    const listing = page.getByTestId("asset-listing");
    await expect(identity.getByTestId("chain-badge")).toHaveText("Cardano");
    await expect(identity.getByTestId("asset-kind-badge")).toHaveCount(0);
    await expect(listing.getByTestId("venue-badge")).toBeVisible();
    await expect(listing.getByTestId("chain-badge")).toHaveCount(0);
    await expect(listing.getByTestId("asset-kind-badge")).toHaveCount(0);
    const ownerBox = await page.getByTestId("asset-owner").boundingBox();
    const identityBox = await identity.boundingBox();
    const traitsBox = await page.getByTestId("asset-traits").boundingBox();
    expect(ownerBox && identityBox && traitsBox).toBeTruthy();
    expect(identityBox!.y).toBeGreaterThan(ownerBox!.y);
    expect(traitsBox!.y).toBeGreaterThan(identityBox!.y);
  });

  test("JPG listings still let you offer on Aggro", async ({ page }) => {
    await openDesign(page, assetPath(UNIT_BRAVO));
    await expect(page.getByTestId("asset-listing").getByTestId("venue-badge")).toHaveText("JPG Store");
    await page.getByLabel("Amount", { exact: true }).fill("10");
    await expect(page.getByRole("button", { name: "Offer" })).toBeEnabled();
    await expect(page.getByTestId("offer-disabled-reason")).toHaveCount(0);
    await page.getByRole("button", { name: "Offer" }).click();
    await expect(page.getByTestId("tx-confirm-drawer")).toBeVisible();
    await expect(page.getByTestId("tx-confirm-notes")).toContainText("Only this NFT can fill the bid");
  });

  test("token assets badge Token on listings and 404 on asset pages", async ({ page }) => {
    await openDesign(page, "/");
    await waitForLiveListings(page);
    const dust = page.getByTestId("listing-card").filter({ hasText: "Ion Dust" });
    await expect(dust.getByTestId("asset-kind-badge")).toContainText("Token");
    await openDesign(page, assetPath(UNIT_DUST));
    await expectNotFoundPage(page);
  });

  test("collection header quotes do not wrap lock or CIP-68 hints", async ({ page }) => {
    await openDesign(page, collectionPath(POLICY_HERO));
    const quotes = page.getByTestId("collection-quotes");
    await expect(quotes.locator("[data-quote=assets]")).toBeVisible();
    await expect(quotes.locator("[data-quote=policy]")).toBeVisible();
    const lock = page.getByTestId("policy-lock");
    await expect(lock).toHaveCSS("white-space", "nowrap");
    const assets = quotes.locator("[data-quote=assets]");
    await expect(assets).toHaveCSS("overflow", "hidden");
    await expect(page.getByRole("tab", { name: /^assets$/i })).toBeVisible();
    await expect(page.getByRole("tab", { name: /^offers$/i })).toBeVisible();
  });

  test("public wallet pages use truncated addresses in the intro", async ({ page }) => {
    await openDesign(page, walletPath(SEED_SELLER_STAKE));
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(SEED_SELLER_STAKE_SHORT);
    await expect(page.getByTestId("chain-filter")).toHaveCount(0);
    await expect(page.getByTestId("chain-badge")).toHaveCount(1);
    await expect(page.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    await expect(page.getByTestId("wallet-asset").first()).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId("wallet-asset").first().getByTestId("chain-badge")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Unlist", exact: true })).toHaveCount(0);
  });

  test("inventory idle state is a connect desk, not a header item", async ({ page }) => {
    await openDesign(page, "/inventory");
    await expect(page.getByRole("heading", { name: "Inventory" })).toBeVisible();
    await expect(page.getByTestId("chain-filter")).toHaveCount(0);
    await expect(page.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    await expect(page.locator("main").getByRole("button", { name: "Connect" })).toHaveClass(/btn-primary/);
    await expect(page.locator("header").getByRole("link", { name: "Inventory" })).toHaveCount(0);
  });

  test("404 uses the down kicker and does not grow past the column", async ({ page }) => {
    await openDesign(page, "/lend");
    const kicker = page.getByText("404");
    await expect(kicker).toHaveCSS("text-transform", "uppercase");
    await expect(kicker).toHaveClass(/text-down/);
    await expect(page.getByRole("heading", { name: "Not found" })).toBeVisible();
  });

  test("missing collection 404s", async ({ page }) => {
    await openDesign(page, collectionPath("f".repeat(56)));
    await expect(page.getByRole("heading", { name: "Not found" })).toBeVisible();
  });

  test("junk wallet addresses 404", async ({ page }) => {
    await openDesign(page, "/wallet/@@@");
    await expect(page.getByRole("heading", { name: "Not found" })).toBeVisible();
  });

  test("missing assets 404", async ({ page }) => {
    await openDesign(page, assetPath("0".repeat(58)));
    await expect(page.getByRole("heading", { name: "Not found" })).toBeVisible();
  });

  test("/cart bounces to the live desk", async ({ page }) => {
    await prepareDesign(page);
    await page.goto("/cart", { waitUntil: "domcontentloaded" });
    await expectCartRedirect(page);
  });

  test("footer stays a single row of Market + Collections on desktop", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await openDesign(page, "/");
    const nav = page.locator("footer nav");
    await expect(nav.getByRole("link")).toHaveCount(2);
    await expect(nav.getByRole("link", { name: "Market" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Collections" })).toBeVisible();
  });
});
