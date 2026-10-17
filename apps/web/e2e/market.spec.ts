import { test, expect, type Locator, type Page } from "@playwright/test";
import {
  LISTING_SELLER,
  POLICY_HERO,
  SEED_SELLER_STAKE,
  SEED_SELLER_STAKE_SHORT,
  UNIT_ALPHA,
  UNIT_BRAVO,
  UNIT_DUST,
  assetPath,
  collectionPath,
  expectNotFoundPage,
  openFilterDrawer,
  waitForHomeDesks,
  waitForLiveListings,
  walletPath,
} from "./design-lock";

// DOM readiness avoids waiting on untrusted gallery media, while hydration
// readiness prevents clicking server-rendered controls before their handlers exist.
async function openMarket(page: Page, path: string) {
  await page.goto(path, { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
}

// These disconnected-wallet previews use the initial single-operation rate.
// Seller amounts, royalties and refundable NFT ADA remain separate.
async function expectBaseSingleFee(page: Page) {
  await expect(page.getByTestId("fee-breakdown").locator("li").filter({ hasText: "Aggro service fee" }))
    .toHaveText("Aggro service fee₳5");
}

async function expectFeedFillsDrawer(host: Locator) {
  const feed = host.getByTestId("activity-feed");
  const drawerBox = await host.boundingBox();
  const feedBox = await feed.boundingBox();
  expect(drawerBox).toBeTruthy();
  expect(feedBox).toBeTruthy();
  expect(feedBox!.height).toBeGreaterThan(drawerBox!.height * 0.75);
  expect(feedBox!.y + feedBox!.height).toBeLessThanOrEqual(
    drawerBox!.y + drawerBox!.height + 2,
  );
}

test.beforeEach(async ({ page }) => {
  await page.route("**/api/rates/ada-usd", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ usdPerAda: 0.5 }),
    });
  });
});

test("aggregated home lists venues", async ({ page }) => {
  await openMarket(page, "/");
  await waitForHomeDesks(page);
  await waitForLiveListings(page);
  await expect(page.getByRole("heading", { name: /one feed/i })).toBeVisible();
  await expect(page.locator("header").getByText("PRO")).toBeVisible();
  await expect(page.getByText("Buy • Sell • Offer • only on Aggro").first()).toBeVisible();
  await expect(
    page
      .getByText(
        "From every venue on Cardano - and Midnight coming soon.",
      )
      .first(),
  ).toBeVisible();
  await expect(page).toHaveTitle(/one feed/i);
  await expect(page.locator('meta[name="description"]')).toHaveAttribute(
    "content",
    "One feed. Buy • Sell • Offer • only on Aggro From every venue on Cardano - and Midnight coming soon.",
  );
  await expect(page.getByTestId("listing-card").first()).toBeVisible();
  await expect(page.getByTestId("listing-card").first()).toContainText(
    "Relic #4",
  );
  await expect(
    page.getByTestId("listing-card").first().getByRole("img"),
  ).toBeVisible();
  await expect(page.getByTestId("collection-discovery")).toBeVisible();
  await expect(page.getByTestId("venue-badge").first()).toBeVisible();
  await expect(page.getByTestId("collection-discovery").getByTestId("chain-list-quote").first()).toBeVisible();
  await expect(page.getByTestId("collection-discovery").getByTestId("chain-list-quote").first()).toHaveAttribute(
    "data-chain",
    "cardano",
  );
  await openFilterDrawer(page, "top-sold");
  await expect(page.getByTestId("chain-filter-all")).toHaveAttribute(
    "aria-checked",
    "true",
  );
  await expect(page.getByTestId("chain-filter-midnight")).toBeDisabled();
  await page.getByTestId("top-sold-filters-drawer").getByRole("button", { name: "Close" }).click();
  await expect(
    page.getByTestId("collection-discovery").getByTestId("collection-quotes").first(),
  ).toBeVisible();
  await expect(
    page.getByTestId("collection-discovery").getByTestId("collection-quotes").first(),
  ).not.toContainText(/bid/i);
  await expect(
    page.getByTestId("collection-discovery").getByTestId("collection-quotes").first(),
  ).not.toContainText(/assets/i);
  await expect(
    page.getByTestId("collection-discovery").getByTestId("collection-quotes").first(),
  ).toContainText(/volume/i);
  await expect(page.getByTestId("hero-venue-banner")).toBeVisible();
  await expect(page.getByTestId("hero-venue-banner").getByText("Aggro").first()).toBeVisible();
  await expect(
    page.getByTestId("hero-venue-banner").getByText("Midnight coming soon").first(),
  ).toBeVisible();
  await expect(page.getByTestId("top-sold")).toBeVisible();
  await expect(page.getByTestId("top-sold-carousel")).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Top collections" }),
  ).toBeVisible();
  await expect(
    page.getByText(/top 10 by volume in the last 24 hours/i),
  ).toBeVisible();
  await expect(page.getByRole("heading", { name: "Top sold" })).toBeVisible();
  await expect(
    page.getByText(/top 10 unique sales by price in the last 24 hours/i),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Live listings" }),
  ).toBeVisible();
  await expect(
    page.getByText(/open asks on aggro and third-party contracts/i),
  ).toHaveCount(0);
  await expect(page.getByTestId("top-sold").getByText("Delta")).toBeVisible();
  await openFilterDrawer(page, "top-sold");
  await expect(page.getByTestId("time-range").getByRole("radio", { name: "24h" })).toBeChecked();
  await page.getByTestId("time-range").getByRole("radio", { name: "7d" }).click();
  await page.getByTestId("top-sold-filters-drawer").getByRole("button", { name: "Close" }).click();
  await expect(page.getByTestId("top-sold").getByText("Charlie")).toBeVisible();
  await expect(
    page.getByText(/top 10 unique sales by price in the last 7 days/i),
  ).toBeVisible();
  await expect(page.getByTestId("top-sold-list")).toHaveCount(0);
  await expect(page.getByTestId("home-collections-list")).toBeVisible();
  await openFilterDrawer(page, "home-collections");
  await expect(page.getByTestId("time-range").getByRole("radio", { name: "7d" })).toBeChecked();
  await page.getByTestId("home-collections-filters-drawer").getByRole("button", { name: "Close" }).click();
  await expect(page.getByText("Featured")).toHaveCount(0);
  await expect(
    page.getByPlaceholder("Search listings", { exact: true }),
  ).toHaveCount(0);
  await expect(page.getByTestId("global-search")).toBeVisible();
});

test("listing opens on the asset route", async ({ page }) => {
  await openMarket(page, "/");
  await waitForLiveListings(page);
  const alpha = page.getByTestId("listing-card").filter({ hasText: "Alpha" });
  await expect(alpha.getByRole("link", { name: "Buy" })).toBeVisible();
  await alpha.getByRole("link", { name: "Buy" }).click();
  await expect(page).toHaveURL(/\/asset\//);
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(page.getByTestId("asset-media")).toBeVisible();
  await expect(page.getByTestId("asset-traits")).toBeVisible();
  await expect(
    page.getByTestId("asset-traits").getByText("Collection"),
  ).toBeVisible();
  await expect(page.getByText(/royalty notes/i)).toHaveCount(0);
  const title = await page.getByRole("heading", { level: 1 }).boundingBox();
  const traits = await page.getByTestId("asset-traits").boundingBox();
  const media = await page.getByTestId("asset-media").boundingBox();
  const actions = await page.getByTestId("listing-actions").boundingBox();
  expect(title && traits && media && actions).toBeTruthy();
  expect(title!.y).toBeLessThan(traits!.y);
  expect(media!.x).toBeLessThan(title!.x);
  expect(actions!.y).toBeGreaterThan(title!.y);
  expect(actions!.y).toBeGreaterThan(media!.y + media!.height - 16);
  const ask = await page.getByTestId("asset-ask").boundingBox();
  expect(ask).toBeTruthy();
  expect(Math.abs(ask!.y - actions!.y)).toBeLessThan(48);
  await expect(page.getByTestId("asset-ask")).toContainText("₳");
  await expect(
    page.getByTestId("asset-ask").getByTestId("usd-hint"),
  ).toBeVisible();
  await expect(page.getByTestId("asset-market")).toBeVisible();
  await expect(page.getByTestId("asset-media-gallery")).toBeVisible();
  await openMarket(page, assetPath(UNIT_ALPHA));
  await expect(page.getByRole("heading", { name: "Alpha" })).toBeVisible();
  await expect(page.getByTestId("asset-owner")).toHaveText(SEED_SELLER_STAKE_SHORT);
  await expect(page.getByTestId("market-activity")).toBeVisible();
  await expect(page.getByTestId("market-activity")).toContainText(/last sold/i);
  await expect(
    page.getByTestId("market-activity").getByTestId("chain-filter"),
  ).toHaveCount(0);
  await expect(
    page.getByTestId("market-activity").getByTestId("chain-badge"),
  ).toHaveCount(0);
  await expect(page.getByTestId("asset-media-thumb")).toHaveCount(4);
  await page.getByRole("button", { name: "Interactive" }).click();
  await expect(page.locator("iframe[title='Interactive']")).toBeVisible();
  await page.getByRole("button", { name: "Audio" }).click();
  await expect(page.locator("audio")).toBeVisible();
  await expect(
    page.getByTestId("listing-actions").getByRole("button", { name: "Buy" }),
  ).toBeVisible();
  await expect(
    page
      .getByTestId("listing-actions")
      .getByRole("button", { name: /add to cart/i }),
  ).toBeVisible();
  await page
    .getByTestId("listing-actions")
    .getByRole("button", { name: "Buy" })
    .click();
  await expect(page.getByTestId("tx-confirm-drawer")).toBeVisible();
  await expect(page.getByTestId("fee-breakdown")).toBeVisible();
  await expect(page.getByTestId("fee-breakdown")).toContainText(
    "Transaction breakdown",
  );
  await expect(page.getByTestId("fee-breakdown")).not.toContainText(
    "Seller 1% tax",
  );
  await expect(page.getByTestId("fee-breakdown")).not.toContainText("Aggro 1%");
  const breakdown =
    (await page.getByTestId("fee-breakdown").textContent()) ?? "";
  expect(breakdown.indexOf("Seller")).toBeLessThan(
    breakdown.indexOf("Collection royalties"),
  );
  expect(breakdown.indexOf("Collection royalties")).toBeLessThan(
    breakdown.indexOf("Aggro service fee"),
  );
  await expect(page.getByTestId("tx-breakdown-total")).toBeVisible();
  await expectBaseSingleFee(page);
  await expect(page.getByTestId("tx-breakdown-total")).toContainText("₳95");
  await expect(
    page.getByTestId("tx-breakdown-total").getByTestId("usd-hint"),
  ).toHaveText("($47.50)");
  await expect(page.getByTestId("fee-breakdown")).toContainText("₳4.4");
  await expect(page.getByTestId("fee-breakdown")).toContainText("₳83.6");
  await expect(page.getByTestId("fee-breakdown")).toContainText("₳2");
  await expect(page.getByTestId("tx-confirm")).toBeVisible();
  await expect(page.getByTestId("tx-confirm")).toBeDisabled();
  await expect(page.getByTestId("tx-confirm-error")).toContainText("contract release is being prepared");
  await openMarket(page, assetPath(UNIT_BRAVO));
  await expect(page.getByRole("heading", { name: "Bravo" })).toBeVisible();
  const bravoVenue = page.getByTestId("asset-listing").getByTestId("venue-badge");
  await expect(bravoVenue).toHaveCount(1);
  await expect(bravoVenue).toHaveText("JPG Store");
  await expect(page.getByTestId("asset-kind-badge")).toHaveCount(0);
  await expect(page.getByTestId("asset-owner")).toHaveText(SEED_SELLER_STAKE_SHORT);
  await page.getByLabel("Amount", { exact: true }).fill("10");
  await expect(page.getByRole("button", { name: "Offer" })).toBeEnabled();
  await expect(page.getByTestId("offer-disabled-reason")).toHaveCount(0);
  await page.getByRole("button", { name: "Offer" }).click();
  await expect(page.getByTestId("tx-confirm-drawer")).toBeVisible();
  await expect(page.getByTestId("tx-confirm-drawer")).toContainText(
    "Offer on Bravo",
  );
  await expect(page.getByTestId("tx-confirm-notes")).toContainText(
    "Only this NFT can fill the bid",
  );
  await page
    .getByTestId("tx-confirm-drawer")
    .getByRole("button", { name: "Close" })
    .click();
  await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
  await openMarket(page, assetPath(UNIT_DUST));
  await expectNotFoundPage(page);
});

test("wallet drawer targets Cardano and disables Bitcoin and Dogecoin", async ({
  page,
}) => {
  await openMarket(page, "/");
  await page.getByRole("button", { name: /^connect$/i }).click();
  await expect(page.getByTestId("wallet-modal")).toBeVisible();
  await expect(page.getByTestId("wallet-chain-cardano")).toBeVisible();
  await expect(page.getByTestId("wallet-chain-cardano")).toHaveAttribute(
    "aria-checked",
    "true",
  );
  await expect(page.getByTestId("wallet-chain-midnight")).toBeDisabled();
  await expect(page.getByTestId("wallet-chain-midnight")).toBeDisabled();
  await expect(page.getByTestId("wallet-native-needed")).toHaveCount(0);
  await expect(page.getByTestId("wallet-detected")).toHaveCount(0);
});

test("collection page shows assets first, offers on demand", async ({
  page,
}) => {
  await openMarket(page, collectionPath(POLICY_HERO));
  await expect(page.getByTestId("listing-card").first()).toBeVisible();
  await expect(page.getByTestId("chain-filter")).toHaveCount(0);
  await expect(
    page.getByTestId("listing-card").getByTestId("chain-badge"),
  ).toHaveCount(0);
  await expect(page.getByTestId("chain-badge")).toHaveCount(1);
  await expect(page.getByTestId("chain-badge")).toHaveAttribute(
    "data-chain",
    "cardano",
  );
  await expect(page.getByRole("tab", { name: /^assets$/i })).toBeVisible();
  await expect(page.getByRole("tab", { name: /assets \d/i })).toHaveCount(0);
  await page.getByTestId("asset-filters-open").click();
  await expect(page.getByTestId("asset-filters-drawer")).toBeVisible();
  await expect(page.getByTestId("asset-sort")).toHaveAttribute(
    "data-value",
    "price",
  );
  await expect(page.getByTestId("asset-sort-dir")).toHaveAttribute(
    "data-dir",
    "asc",
  );
  await page.getByTestId("asset-filters-drawer").getByRole("button", { name: "Close" }).click();
  await expect(page.getByTestId("listing-card").first()).toContainText(
    "Foxtrot",
  );
  await expect(page.getByTestId("listing-card").first().getByRole("button", { name: "Buy" })).toBeDisabled();
  await page
    .getByTestId("listing-card")
    .filter({ hasText: "Alpha" })
    .getByRole("button", { name: "Buy" })
    .click();
  await expect(page).toHaveURL(/\/collections\//);
  await expect(page.getByTestId("tx-confirm-drawer")).toBeVisible();
  await expect(page.getByTestId("tx-confirm")).toContainText("Confirm buy");
  await expect(page.getByTestId("fee-breakdown")).toContainText("Seller");
  await expect(page.getByTestId("fee-breakdown")).toContainText(
    "Collection royalties",
  );
  await page
    .getByTestId("tx-confirm-drawer")
    .getByRole("button", { name: "Close" })
    .click();
  await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
  await expect(page.getByTestId("asset-trait-Class")).toHaveCount(0);
  await page.getByTestId("asset-filters-open").click();
  await expect(page.getByTestId("asset-filters-drawer")).toBeVisible();
  await expect(page.getByTestId("asset-trait-Class")).toBeVisible();
  await expect(page.getByTestId("asset-trait-Palette")).toBeVisible();
  await page.getByRole("button", { name: "Done" }).click();
  await expect(page.getByTestId("asset-filters-drawer")).toHaveCount(0);
  await expect(page.getByRole("tab", { name: /about/i })).toHaveCount(0);
  await expect(page.getByText(/flagship drop/i)).toBeVisible();
  await expect(page.getByText(/^policy id$/i)).toBeVisible();
  await expect(page.getByTestId("copy-policy-id")).toBeVisible();
  await expect(page.getByTestId("collection-x")).toHaveCount(0);
  await expect(page.getByRole("link", { name: /^owner on x$/i })).toHaveCount(
    0,
  );
  await expect(page.getByTestId("collection-quotes")).toContainText(/assets/i);
  await expect(page.getByTestId("collection-quotes")).toContainText(/volume/i);
  await expect(page.getByTestId("collection-quotes")).not.toContainText(
    /first mint/i,
  );
  await expect(page.getByTestId("collection-quotes")).not.toContainText(
    /last mint/i,
  );
  await expect(page.getByTestId("collection-quotes")).toContainText(/locked/i);
  await expect(page.getByTestId("policy-lock")).toHaveAttribute(
    "data-locked",
    "true",
  );
  await expect(page.getByTestId("collection-quotes")).not.toContainText(/bid/i);
  await expect(
    page
      .getByTestId("collection-quotes")
      .locator("[data-quote=floor]")
      .getByTestId("usd-hint"),
  ).toBeVisible();
  await expect(
    page
      .getByTestId("collection-quotes")
      .locator("[data-quote=volume]")
      .getByTestId("usd-hint"),
  ).toBeVisible();
  await page.getByRole("tab", { name: /^offers$/i }).click();
  await expect(
    page.getByRole("heading", { name: /make an offer/i }),
  ).toBeVisible();
  await expect(page.getByTestId("offer-form").locator(".chip")).toHaveCount(0);
  await expect(
    page.getByTestId("offer-row").filter({ hasText: "Asset" }),
  ).toHaveCount(0);
  await expect(page.getByTestId("offer-row").first()).toContainText("₳35");
  await expect(
    page.getByTestId("offer-row").first().getByTestId("offer-address"),
  ).toBeVisible();
  await expect(
    page
      .getByTestId("offer-row")
      .filter({ hasText: "₳18" })
      .getByTestId("venue-badge"),
  ).toHaveText("JPG Store");
  await expect(
    page.getByTestId("offer-row").getByText(/third-party/i),
  ).toHaveCount(0);
  await expect(page.getByTestId("offer-depth-chart")).toBeVisible();
  await page.getByTestId("offer-form").getByLabel("Amount", { exact: true }).fill("35");
  await page
    .getByTestId("offer-form")
    .getByRole("button", { name: "Offer" })
    .click();
  await expect(page.getByTestId("tx-confirm-drawer")).toBeVisible();
  await expect(page.getByTestId("tx-confirm-drawer")).toContainText(
    "Collection offer",
  );
  await expect(page.getByTestId("tx-confirm-notes")).toContainText(
    "Any NFT under this policy can fill the bid",
  );
  await expect(page.getByTestId("fee-breakdown")).toContainText("Seller");
  await expect(page.getByTestId("fee-breakdown")).toContainText(
    "Collection royalties",
  );
  await expectBaseSingleFee(page);
  await expect(page.getByTestId("tx-breakdown-total")).toContainText("₳40");
  await page
    .getByTestId("tx-confirm-drawer")
    .getByRole("button", { name: "Close" })
    .click();
  await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
  await page.getByTestId("collection-activity-open").click();
  await expect(page.getByTestId("collection-activity-drawer")).toBeVisible();
  await expect(
    page.getByTestId("collection-activity-drawer").getByTestId("chain-filter"),
  ).toHaveCount(0);
  await expect(
    page.getByTestId("collection-activity-drawer").getByTestId("chain-badge"),
  ).toHaveCount(0);
  await expect(page.getByTestId("activity-row").first()).toBeVisible();
  await expect(
    page
      .getByTestId("collection-activity-drawer")
      .getByTestId("activity-thumb")
      .first(),
  ).toBeVisible();
  await expectFeedFillsDrawer(page.getByTestId("collection-activity-drawer"));
  await expect(page.getByTestId("market-activity")).toHaveCount(0);
});

test("asset page lets anyone except the holder place a per-asset offer", async ({
  page,
}) => {
  await openMarket(page, assetPath(UNIT_ALPHA));
  await expect(page.getByTestId("asset-owner")).toHaveText(SEED_SELLER_STAKE_SHORT);
  await expect(page.getByTestId("asset-offers")).toBeVisible();
  await expect(page.getByTestId("offer-form")).toBeVisible();
  await page.getByTestId("offer-form").getByLabel("Amount", { exact: true }).fill("10");
  await expect(page.getByTestId("offer-form").locator(".chip")).toHaveCount(0);
  await expect(page.getByTestId("asset-offer")).toContainText("₳70");
  await expect(
    page.getByTestId("asset-offer").getByTestId("offer-address"),
  ).toBeVisible();
  await expect(
    page.getByTestId("asset-offer").getByTestId("venue-badge"),
  ).toHaveText("Aggro");
  await expect(
    page.getByTestId("asset-offers").getByText(/third-party/i),
  ).toHaveCount(0);
  await expect(
    page.getByTestId("market-activity").getByTestId("activity-thumb"),
  ).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Accept" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Reject" })).toHaveCount(0);
  await page
    .getByTestId("offer-form")
    .getByRole("button", { name: "Offer" })
    .click();
  await expect(page.getByTestId("tx-confirm-drawer")).toBeVisible();
  await expect(page.getByTestId("tx-confirm")).toContainText("Confirm offer");
  await expect(page.getByTestId("tx-confirm-drawer")).toContainText(
    "Offer on Alpha",
  );
  await expect(page.getByTestId("fee-breakdown")).toContainText("Seller");
  await expect(page.getByTestId("fee-breakdown")).toContainText(
    "Collection royalties",
  );
  await expectBaseSingleFee(page);
  await expect(page.getByTestId("tx-breakdown-total")).toContainText("₳15");
  await expect(page.getByTestId("tx-confirm-notes")).toContainText(
    "Lock ₳10 until accepted",
  );
});

test("lending is gone from the product", async ({ page }) => {
  await openMarket(page, "/");
  await expect(
    page.locator("header").getByRole("link", { name: "Lend" }),
  ).toHaveCount(0);
  await openMarket(page, "/lend");
  await expectNotFoundPage(page);
});

test("collection settings open in a drawer and point non-owners at X", async ({
  page,
}) => {
  await openMarket(page, collectionPath(POLICY_HERO));
  await page.getByTestId("collection-settings-open").click();
  await expect(page.getByTestId("collection-settings-drawer")).toBeVisible();
  await expect(page.getByTestId("owner-gate")).toBeVisible();
  await expect(page.getByTestId("owner-x-link")).toHaveAttribute(
    "href",
    "https://x.com/aggro_pro",
  );
});

test("cart opens as a drawer from the header", async ({ page }) => {
  await openMarket(page, "/");
  await page
    .locator("header")
    .getByRole("button", { name: /^cart$/i })
    .click();
  await expect(page.getByTestId("cart-drawer")).toBeVisible();
  await expect(page).toHaveURL(/\/$/);
});

test("cart listings survive a refresh", async ({ page }) => {
  await openMarket(page, "/");
  await waitForLiveListings(page);
  const add = page
    .getByTestId("listing-card")
    .filter({ hasText: "Alpha" })
    .getByTestId("add-to-cart");
  await expect(add).toBeEnabled();
  await add.click();
  await expect(
    page.locator("header").getByRole("button", { name: /cart, 1 items/i }),
  ).toBeVisible();
  await page.reload();
  await expect(
    page.locator("header").getByRole("button", { name: /cart, 1 items/i }),
  ).toBeVisible();
  await expect(
    page
      .getByTestId("listing-card")
      .filter({ hasText: "Alpha" })
      .getByTestId("add-to-cart"),
  ).toHaveText(/remove from cart/i);
  await openMarket(page, assetPath(UNIT_ALPHA));
  await expect(
    page.locator("header").getByRole("button", { name: /cart, 1 items/i }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: /remove from cart/i }),
  ).toBeVisible();
});

test("cart listings are shared across tabs", async ({ page, context }) => {
  await openMarket(page, "/");
  await waitForLiveListings(page);
  const add = page
    .getByTestId("listing-card")
    .filter({ hasText: "Alpha" })
    .getByTestId("add-to-cart");
  await expect(add).toBeEnabled();
  await add.click();
  await expect(
    page.locator("header").getByRole("button", { name: /cart, 1 items/i }),
  ).toBeVisible();
  const other = await context.newPage();
  await openMarket(other, "/");
  await expect(
    other.locator("header").getByRole("button", { name: /cart, 1 items/i }),
  ).toBeVisible();
  await expect(
    other
      .getByTestId("listing-card")
      .filter({ hasText: "Alpha" })
      .getByTestId("add-to-cart"),
  ).toHaveText(/remove from cart/i);
  await other
    .getByTestId("listing-card")
    .filter({ hasText: "Alpha" })
    .getByTestId("add-to-cart")
    .click();
  await expect(
    other.locator("header").getByRole("button", { name: /^cart$/i }),
  ).toBeVisible();
  await expect(
    page.locator("header").getByRole("button", { name: /^cart$/i }),
  ).toBeVisible();
  await other.close();
});

test("activity opens as a drawer without leaving the page", async ({
  page,
}) => {
  await openMarket(page, "/");
  await page.locator("header").getByTestId("activity-toggle").click();
  await expect(page.getByTestId("activity-drawer")).toBeVisible();
  await expect(
    page.getByTestId("activity-drawer").getByTestId("activity-thumb").first(),
  ).toBeVisible();
  await expectFeedFillsDrawer(page.getByTestId("activity-drawer"));
  await expect(page).toHaveURL(/\/$/);
  await page
    .getByTestId("activity-drawer")
    .getByRole("button", { name: "Close" })
    .click();
  await expect(page.getByTestId("activity-drawer")).toHaveCount(0);
  await openMarket(page, "/activity");
  await expectNotFoundPage(page);
});

test("inventory lives on the wallet menu, not the header nav", async ({
  page,
}) => {
  await openMarket(page, "/");
  await expect(
    page.locator("header").getByRole("link", { name: "Inventory" }),
  ).toHaveCount(0);
  await openMarket(page, "/inventory");
  await expect(page.getByRole("heading", { name: "Inventory" })).toBeVisible();
  await page.locator("main").getByRole("button", { name: "Connect" }).click();
  await expect(page.getByTestId("wallet-modal")).toBeVisible();
});

test("truncated addresses open a public wallet page", async ({ page }) => {
  await openMarket(page, assetPath(UNIT_ALPHA));
  await expect(page.getByTestId("asset-owner")).toHaveAttribute(
    "href",
    walletPath(SEED_SELLER_STAKE),
  );
  await page.getByTestId("asset-owner").click();
  await expect(page).toHaveURL(new RegExp(`${walletPath(SEED_SELLER_STAKE)}$`));
  await expect(page.getByTestId("chain-filter")).toHaveCount(0);
  await expect(page.getByTestId("chain-badge")).toHaveCount(1);
  await expect(page.getByTestId("chain-badge")).toHaveAttribute(
    "data-chain",
    "cardano",
  );
  await expect(page.getByTestId("wallet-asset").first()).toBeVisible({ timeout: 15_000 });
  await expect(
    page.getByTestId("wallet-asset").first().getByTestId("chain-badge"),
  ).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Buy" }).first()).toBeVisible();
  await expect(
    page.getByRole("button", { name: /add to cart/i }).first(),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Unlist", exact: true }),
  ).toHaveCount(0);
  await openMarket(page, collectionPath(POLICY_HERO));
  await page.getByRole("tab", { name: /^offers$/i }).click();
  await expect(page.getByTestId("offer-address").first()).toHaveAttribute(
    "href",
    /\/wallet\//,
  );
  await openMarket(page, assetPath(UNIT_ALPHA));
  await expect(page.getByTestId("offer-address")).toHaveAttribute(
    "href",
    /\/wallet\//,
  );
});

test("cart breakdown includes collection royalties", async ({ page }) => {
  await openMarket(page, "/");
  await waitForLiveListings(page);
  await page
    .getByTestId("listing-card")
    .filter({ hasText: "Alpha" })
    .getByRole("button", { name: /add to cart/i })
    .click();
  await expect(
    page.getByTestId("toast").filter({ hasText: /added alpha to cart/i }),
  ).toBeVisible();
  await expect(
    page.getByTestId("toast").filter({ hasText: /added alpha to cart/i }),
  ).toHaveAttribute("data-tone", "ok");
  await expect(page.getByTestId("toast-dismiss").first()).toBeVisible();
  await expect(page.getByTestId("cart-drawer")).toHaveCount(0);
  await page
    .getByTestId("listing-card")
    .filter({ hasText: "Alpha" })
    .getByRole("button", { name: /remove from cart/i })
    .click();
  await expect(
    page.getByTestId("toast").filter({ hasText: /removed alpha from cart/i }),
  ).toBeVisible();
  await expect(page.getByTestId("cart-drawer")).toHaveCount(0);
  await page
    .getByTestId("listing-card")
    .filter({ hasText: "Alpha" })
    .getByRole("button", { name: /add to cart/i })
    .click();
  await page.locator("header").getByRole("button", { name: /^cart/i }).click();
  await expect(page.getByTestId("cart-drawer")).toBeVisible();
  await expect(page.getByTestId("fee-breakdown")).toContainText(
    "Collections royalties",
  );
  await expect(page.getByTestId("fee-breakdown")).toContainText("₳4.4");
  await expectBaseSingleFee(page);
  await expect(page.getByTestId("tx-breakdown-total")).toContainText("₳95");
  await expect(
    page.getByTestId("tx-breakdown-total").getByTestId("usd-hint"),
  ).toHaveText("($47.50)");
});

test("desks keep venue badges and chain badges", async ({ page }) => {
  await openMarket(page, "/collections");
  await openFilterDrawer(page, "collection");
  await expect(page.getByTestId("chain-filter-all")).toHaveAttribute(
    "aria-checked",
    "true",
  );
  await expect(page.getByTestId("chain-filter-cardano")).toBeEnabled();
  await expect(page.getByTestId("chain-filter-midnight")).toBeDisabled();
  await expect(page.getByTestId("chain-badge").first()).toHaveAttribute(
    "data-chain",
    "cardano",
  );
  await page.getByTestId("chain-filter-cardano").click();
  await expect(page.getByTestId("chain-filter-cardano")).toHaveAttribute(
    "aria-checked",
    "true",
  );
  await page.getByTestId("collection-filters-drawer").getByRole("button", { name: "Close" }).click();
  await expect(
    page
      .getByTestId("all-collections")
      .getByRole("link", { name: /aggro heroes/i })
      .getByTestId("chain-badge"),
  ).toHaveCount(0);
  await openFilterDrawer(page, "collection");
  await page.getByTestId("chain-filter-all").click();
  await page.getByTestId("collection-filters-drawer").getByRole("button", { name: "Close" }).click();
  await expect(page.getByTestId("chain-badge").first()).toHaveAttribute(
    "data-chain",
    "cardano",
  );
  await expect(page.getByTestId("collection-quotes").first()).toBeVisible();
  await expect(
    page.getByPlaceholder("Search collections", { exact: true }),
  ).toBeVisible();
  await openFilterDrawer(page, "collection");
  await expect(page.getByTestId("collection-sort")).toHaveAttribute(
    "data-value",
    "volume",
  );
  await expect(page.getByTestId("collection-sort-dir")).toHaveAttribute(
    "data-dir",
    "desc",
  );
  await expect(page.getByTestId("collection-policy-filter")).toHaveAttribute(
    "data-value",
    "all",
  );
  await page.getByTestId("collection-filters-drawer").getByRole("button", { name: "Close" }).click();
  await expect(
    page.getByRole("link", { name: /aggro heroes/i }).first(),
  ).toBeVisible();
  await expect(page.getByTestId("collection-quotes").first()).not.toContainText(
    /bid/i,
  );
  await expect(page.getByTestId("collection-quotes").first()).not.toContainText(
    /assets/i,
  );
  await expect(page.getByTestId("collection-quotes").first()).toContainText(
    /volume/i,
  );
  await expect(page).toHaveURL(/\/collections\/?$/);
});

test("header search matches collections and assets without case", async ({
  page,
}) => {
  await openMarket(page, "/");
  await page.getByTestId("global-search").fill("AlPhA");
  const results = page.getByTestId("global-search-results");
  await expect(results).toBeVisible();
  await expect(
    results.getByRole("link", { name: /alpha/i }).first(),
  ).toBeVisible();
  await results.getByRole("link", { name: /alpha/i }).first().click();
  await expect(page).toHaveURL(new RegExp(`${assetPath(UNIT_ALPHA)}$`));
});

test("entity desks namespace by chain and redirect one-segment urls", async ({
  page,
}) => {
  await openMarket(page, `/asset/${UNIT_ALPHA}`);
  await expect(page).toHaveURL(new RegExp(`${assetPath(UNIT_ALPHA)}$`));
  await openMarket(page, `/collections/${POLICY_HERO}`);
  await expect(page).toHaveURL(new RegExp(`${collectionPath(POLICY_HERO)}$`));
  await openMarket(page, `/wallet/${LISTING_SELLER}`);
  await expect(page).toHaveURL(new RegExp(`${walletPath(SEED_SELLER_STAKE)}$`));
  await openMarket(page, `/collections/midnight/${POLICY_HERO}`);
  await expectNotFoundPage(page);
  await openMarket(page, `/wallet/midnight/${LISTING_SELLER}`);
  await expectNotFoundPage(page);
});
