import { test, expect, type Page } from "@playwright/test";
import { randomBytes } from "node:crypto";
import { POLICY_HERO, UNIT_ALPHA, SEED_SELLER_STAKE } from "./design-lock";

const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43110)}`;

test.beforeEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
});
test.afterEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } });
});
async function open(page: Page, path: string) {
  await page.goto(path, { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", {
    timeout: 30_000,
  });
}
async function noOverflow(page: Page) {
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
  ).toBe(true);
}

for (const width of [320, 768, 1440]) {
  test(`public API catalog, collection, asset, and wallet reads at ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    const exceptions: string[] = [];
    page.on("pageerror", (error) => exceptions.push(error.message));
    await open(page, "/");
    await expect(
      page.getByTestId("home-market"),
    ).toBeVisible();
    await expect(page.getByTestId("activity-card").first()).toBeVisible();
    await expect(page.getByTestId("trading-status")).toContainText(
      "contract release is being prepared",
    );
    await noOverflow(page);
    await open(page, `/collections/cardano/${POLICY_HERO}`);
    await expect(
      page.getByRole("heading", { name: "Aggro Heroes", exact: true }),
    ).toBeVisible();
    await expect(page.getByTestId("collection-settings-open")).toBeVisible();
    await noOverflow(page);
    await open(page, `/asset/cardano/${UNIT_ALPHA}`);
    await expect(
      page.getByRole("heading", { name: "Alpha", exact: true }),
    ).toBeVisible();
    // Next can retain inactive route trees; assert the active page owner.
    const owner = page.getByTestId("asset-owner").filter({ visible: true });
    await expect(owner).toHaveCount(1);
    await expect(owner).toBeVisible();
    await expect(page.locator('link[rel="canonical"]')).toHaveAttribute(
      "href",
      `https://aggro.pro/asset/cardano/${UNIT_ALPHA}`,
    );
    await noOverflow(page);
    await page
      .getByTestId("listing-actions")
      .getByRole("button", { name: "Buy", exact: true })
      .click();
    await expect(page.getByTestId("tx-confirm-drawer")).toBeVisible();
    await expect(page.getByTestId("tx-confirm-error")).toContainText(
      "contract release is being prepared",
    );
    await expect(page.getByTestId("tx-confirm")).toBeDisabled();
    await noOverflow(page);
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("tx-confirm-drawer")).not.toBeVisible();
    await open(page, `/wallet/cardano/${SEED_SELLER_STAKE}`);
    await expect(page.getByTestId("wallet-asset").first()).toBeVisible();
    await page.getByRole("tab", { name: /unlisted/i }).click();
    await expect(page.getByText("Held", { exact: true })).toBeVisible();
    await noOverflow(page);
    expect(exceptions).toEqual([]);
  });

  test(`disconnected registry operator fields and keyboard focus at ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    const exceptions: string[] = [],
      transactionRequests: string[] = [];
    page.on("pageerror", (error) => exceptions.push(error.message));
    page.on("request", (request) => {
      const url = new URL(request.url());
      if (
        url.origin === apiURL &&
        /^\/(chain|registry|transactions)(\/|$)/.test(url.pathname)
      )
        transactionRequests.push(url.pathname);
    });
    await open(page, `/operator/registry?policy=${POLICY_HERO}`);
    await expect(
      page.getByRole("heading", { name: "Registry operator", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("combobox", { name: "Operation", exact: true }),
    ).toHaveValue("update");
    await expect(page.getByLabel("Collection policy")).toHaveValue(POLICY_HERO);
    await expect(page.getByTestId("trading-status")).toContainText(
      "contract release is being prepared",
    );
    await page.getByLabel("Royalty basis points").fill("500");
    await page.keyboard.press("Tab");
    await expect(page.getByLabel("Metadata hash (32 bytes)")).toBeFocused();
    await page.keyboard.type("c".repeat(64));
    await expect(page.getByLabel("Metadata hash (32 bytes)")).toHaveValue(
      "c".repeat(64),
    );
    await page
      .getByRole("combobox", { name: "Operation", exact: true })
      .selectOption("publish");
    await page
      .getByLabel("Live predecessor outref")
      .fill("d".repeat(64) + "#0");
    await noOverflow(page);
    await page.keyboard.press("Tab");
    const build = page.getByRole("button", {
      name: "Build unsigned transaction",
    });
    await expect(build).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page.getByTestId("wallet-modal")).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Connect wallet", exact: true }),
    ).toBeVisible();
    await noOverflow(page);
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("wallet-modal")).not.toBeVisible();
    await page
      .getByRole("combobox", { name: "Operation", exact: true })
      .selectOption("transfer");
    await expect(page.getByLabel("New owner payment address")).toBeVisible();
    await expect(page.getByLabel("Metadata hash (32 bytes)")).toHaveCount(0);
    await page
      .getByLabel("New owner payment address")
      .fill("addr1" + "q".repeat(100));
    await noOverflow(page);
    expect(transactionRequests).toEqual([]);
    expect(exceptions).toEqual([]);
  });

  test(`public config outage preserves browsing and blocks checkout at ${width}px`, async ({
    page,
    request,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await request.post(`${apiURL}/__fixture/failures`, {
      data: { paths: ["/config"] },
    });
    await open(page, `/asset/cardano/${UNIT_ALPHA}`);
    await expect(
      page.getByRole("heading", { name: "Alpha", exact: true }),
    ).toBeVisible();
    // #373: the config read retries quietly before reporting the outage.
    await expect(page.getByTestId("trading-status")).toContainText(
      "public API could not be reached",
      { timeout: 20_000 },
    );
    await page
      .getByTestId("listing-actions")
      .getByRole("button", { name: "Buy", exact: true })
      .click();
    await expect(page.getByTestId("tx-confirm-error")).toContainText(
      "public API could not be reached",
    );
    await expect(page.getByTestId("tx-confirm")).toBeDisabled();
    await noOverflow(page);
  });
}

test("keyboard search resolves an API-backed asset route", async ({ page }) => {
  await open(page, "/");
  const search = page.getByTestId("global-search");
  await search.focus();
  await search.fill("Alpha");
  const result = page
    .getByTestId("global-search-results")
    .getByRole("option", { name: /Alpha/ })
    // #340 adds a "See all results" option after the hits.
    .first();
  await expect(result).toBeVisible();
  await page.keyboard.press("ArrowDown");
  await expect(search).toBeFocused();
  await expect(search).toHaveAttribute(
    "aria-activedescendant",
    (await result.getAttribute("id")) ?? "",
  );
  await expect(result).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`/asset/cardano/${UNIT_ALPHA}$`));
  await expect(
    page.getByRole("heading", { name: "Alpha", exact: true }),
  ).toBeVisible();
});

test("request-time sitemap index and pages expose the complete canonical catalog", async ({
  request,
}) => {
  // This scenario runs against the real Go API/PostgreSQL harness. The fixture
  // API suite models these same named REST endpoints separately.
  const response = await request.get("/sitemap.xml");
  expect(response.status()).toBe(200);
  const body = await response.text();
  expect(body).toContain("<sitemapindex");
  const locations = [...body.matchAll(/<loc>([^<]+)<\/loc>/g)].map((match) =>
    match[1].replaceAll("&amp;", "&"),
  );
  const urls = new Set<string>();
  for (const location of locations) {
    const url = new URL(location);
    expect(url.origin).toBe("https://aggro.pro");
    const page = await request.get(url.pathname + url.search);
    expect(page.status()).toBe(200);
    for (const match of (await page.text()).matchAll(/<loc>([^<]+)<\/loc>/g))
      urls.add(match[1]);
  }
  expect(urls.has(`https://aggro.pro/asset/cardano/${UNIT_ALPHA}`)).toBe(true);
  expect(urls.has(`https://aggro.pro/collections/cardano/${POLICY_HERO}`)).toBe(
    true,
  );
  // A failed ranges lookup must not take the index down: it keeps the static
  // page, which needs no API, and drops only the ranges it could not read.
  const staticPage = "https://aggro.pro/sitemap-page.xml?static=1";
  const rangePages = locations.filter((location) => location !== staticPage);
  expect(locations).toContain(staticPage);
  expect(rangePages.length).toBeGreaterThan(0);
  expect((await request.post(`${apiURL}/__fixture/failures`, {
    data: { paths: ["/sitemap/ranges"] },
  })).ok()).toBe(true);
  const degraded = await request.get("/sitemap.xml");
  expect(degraded.status()).toBe(200);
  expect(
    [...(await degraded.text()).matchAll(/<loc>([^<]+)<\/loc>/g)].map(
      (match) => match[1].replaceAll("&amp;", "&"),
    ),
  ).toEqual([staticPage]);
  // A page that reads the API still fails closed rather than serving a
  // truncated catalog; the static page is unaffected.
  expect((await request.post(`${apiURL}/__fixture/failures`, {
    data: { paths: ["/sitemap"] },
  })).ok()).toBe(true);
  const rangePage = new URL(rangePages[0]);
  expect((await request.get(rangePage.pathname + rangePage.search)).status()).toBe(503);
  expect((await request.get("/sitemap-page.xml?static=1")).status()).toBe(200);
});

test("home and asset outages remain unavailable rather than empty or not found", async ({
  page,
  request,
}) => {
  await request.post(`${apiURL}/__fixture/failures`, {
    data: { paths: ["/home", "/assets"] },
  });
  // The public shell has a hard five-second cache. It must expire rather than
  // retaining stale successful data indefinitely when the backend is down.
  await expect(async () => {
    await open(page, "/");
    await expect(
      page
        .getByRole("alert")
        .filter({ hasText: "The market could not be loaded" }),
    ).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 15_000, intervals: [1000] });
  await open(page, `/asset/cardano/${UNIT_ALPHA}`);
  await expect(
    page
      .getByRole("alert")
      .filter({ hasText: "Asset market is temporarily unavailable" }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Not found", exact: true }),
  ).toHaveCount(0);
  await expect(page).toHaveTitle(/temporarily unavailable/i);
});

test("a collection read failure exposes the retry boundary", async ({
  page,
  request,
}) => {
  // A fresh policy keeps this request-failure scenario independent of a prior
  // production server's cached successful not-found response.
  const policy = randomBytes(28).toString("hex");
  expect((await request.post(`${apiURL}/__fixture/failures`, {
    data: { paths: [`/collections/cardano/${policy}`] },
  })).ok()).toBe(true);
  expect((await request.get(`${apiURL}/collections/cardano/${policy}/desk`)).status()).toBe(503);
  await open(page, `/collections/cardano/${policy}`);
  await expect(
    page
      .getByRole("alert")
      .filter({ hasText: "Market temporarily unavailable" }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Try again" })).toBeVisible();
});
