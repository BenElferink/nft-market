import { expect, test, type Page } from "@playwright/test";

const collectionPath = `/collections/cardano/${"a".repeat(56)}`;
async function filters(page: Page) {
  await page.getByTestId("asset-filters-open").filter({ visible: true }).click();
  await expect(page.getByTestId("asset-filters-drawer").filter({ visible: true })).toBeVisible();
}
async function restored(page: Page) {
  await expect(page.getByRole("searchbox", { name: "Search assets", exact: true })).toHaveValue("Al");
  await expect(page.getByTestId("listing-card").filter({ visible: true })).toHaveCount(1);
  await expect(page.getByRole("link", { name: "View Alpha", exact: true })).toBeVisible();
  await filters(page);
  await expect(page.getByTestId("asset-sort").filter({ visible: true })).toHaveAttribute("data-value", "name");
  await expect(page.getByTestId("asset-sort-dir").filter({ visible: true })).toHaveAttribute("data-dir", "desc");
  await expect(page.getByTestId("venue-filter").filter({ visible: true })).toHaveAttribute("data-value", "aggro");
  await expect(page.getByTestId("asset-trait-Class").filter({ visible: true })).toHaveAttribute("data-value", "Captain");
  await page.getByRole("button", { name: "Done", exact: true }).click();
}

for (const width of [320, 768, 1440]) for (const theme of ["light", "dark"] as const) {
  test.describe(`${width}px ${theme}`, () => {
    test.use({ viewport: { width, height: 900 }, colorScheme: theme });
    test("collection filters survive asset Back/Forward, refresh and collection changes", async ({ page }, testInfo) => {
      // Exercise input updates before the router catches up, without slowing navigation.
      const cdp = width === 320 && theme === "light" ? await page.context().newCDPSession(page) : null;
      await cdp?.send("Emulation.setCPUThrottlingRate", { rate: 6 });
      const errors: string[] = [];
      const requests: URL[] = [];
      page.on("pageerror", error => errors.push(error.message));
      page.on("request", request => { if (request.url().includes(`${collectionPath}/desk?`)) requests.push(new URL(request.url())); });
      await page.goto(collectionPath);
      await expect(page.locator("header")).toHaveAttribute("data-ready", "true");
      const historyLength = await page.evaluate(() => history.length);
      await page.getByRole("searchbox", { name: "Search assets", exact: true }).pressSequentially("Al");
      await filters(page);
      await page.getByTestId("asset-sort").filter({ visible: true }).click();
      await page.getByRole("option", { name: "Name", exact: true }).click();
      await page.getByRole("radio", { name: "Desc", exact: true }).click();
      await page.getByTestId("venue-filter").filter({ visible: true }).click();
      await page.getByRole("option", { name: "Aggro", exact: true }).click();
      await page.getByTestId("asset-trait-Class").filter({ visible: true }).click();
      await page.getByRole("option", { name: "Captain", exact: true }).click();
      await page.getByRole("button", { name: "Done", exact: true }).click();
      await restored(page);
      await cdp?.send("Emulation.setCPUThrottlingRate", { rate: 1 });
      expect(await page.evaluate(() => history.length)).toBe(historyLength);
      const savedURL = page.url();
      await page.getByRole("link", { name: "View Alpha", exact: true }).click();
      await expect(page.getByRole("heading", { name: "Alpha", exact: true })).toBeVisible();
      await page.goBack();
      await expect(page).toHaveURL(savedURL);
      await restored(page);
      await page.goForward();
      await expect(page.getByRole("heading", { name: "Alpha", exact: true })).toBeVisible();
      await page.goBack();
      await restored(page);
      requests.length = 0;
      await page.reload();
      await restored(page);
      const browse = requests.find(url => url.searchParams.get("q") === "Al" && url.searchParams.get("view") === "assets" && url.searchParams.get("venue") === "aggro" && url.searchParams.get("sort") === "name" && url.searchParams.get("dir") === "desc" && !url.searchParams.has("offset") && !url.searchParams.has("cursor"));
      expect(browse).toBeDefined();
      expect(JSON.parse(browse!.searchParams.get("traits")!)).toEqual([{ trait: "Class", value: "Captain" }]);
      // An unrelated collection starts with its own defaults; Back restores this one.
      await page.goto(`/collections/cardano/${"b".repeat(56)}`);
      await expect(page.getByRole("heading", { name: "Relic Archive", exact: true })).toBeVisible();
      await expect(page.getByRole("searchbox", { name: "Search assets", exact: true })).toHaveValue("");
      await expect(page.getByTestId("asset-filters-open").filter({ visible: true })).toHaveAccessibleName("Filters");
      await page.goBack();
      await restored(page);
      await filters(page);
      if (width !== 768) await page.screenshot({ path: testInfo.outputPath("restored-filters.png"), animations: "disabled" });
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
      await page.getByRole("button", { name: "Clear", exact: true }).click();
      await expect(page.getByTestId("asset-sort").filter({ visible: true })).toHaveAttribute("data-value", "price");
      await expect(page.getByTestId("asset-sort-dir").filter({ visible: true })).toHaveAttribute("data-dir", "asc");
      await expect(page.getByTestId("venue-filter").filter({ visible: true })).toHaveAttribute("data-value", "all");
      await expect(page.getByTestId("asset-trait-Class").filter({ visible: true })).toHaveAttribute("data-value", "");
      await page.getByRole("button", { name: "Done", exact: true }).click();
      await expect(page.getByRole("searchbox", { name: "Search assets", exact: true })).toHaveValue("");
      await expect(page).toHaveURL(new URL(collectionPath, savedURL).href);
      await page.reload();
      await expect(page.getByRole("searchbox", { name: "Search assets", exact: true })).toHaveValue("");
      await expect(page.getByTestId("asset-filters-open").filter({ visible: true })).toHaveAccessibleName("Filters");
      expect(errors).toEqual([]);
    });
  });
}

test("restored filters survive an API error and retry without showing a stale default page", async ({ page }) => {
  const params = new URLSearchParams({ q: "Alpha", sort: "name", dir: "desc" });
  const route = `**${collectionPath}/desk?*`;
  await page.route(route, async interception => {
    if (new URL(interception.request().url()).searchParams.get("view") === "assets") await interception.fulfill({ status: 503, json: { error: "Unavailable" } });
    else await interception.continue();
  });
  await page.goto(`${collectionPath}?${params}`);
  await expect(page.getByRole("alert").filter({ hasText: "Results could not be loaded." })).toBeVisible();
  await expect(page.getByRole("searchbox", { name: "Search assets", exact: true })).toHaveValue("Alpha");
  await expect(page.getByTestId("listing-card").filter({ visible: true })).toHaveCount(0);
  await page.unroute(route);
  await page.getByRole("button", { name: /retry/i }).click();
  await expect(page.getByRole("link", { name: "View Alpha", exact: true })).toBeVisible();
  await expect(page.getByTestId("listing-card").filter({ visible: true })).toHaveCount(1);
  expect(new URL(page.url()).searchParams.get("q")).toBe("Alpha");
});

test("unavailable traits stay active and can be cleared", async ({ page }) => {
  const traits = JSON.stringify([{ trait: "Removed trait", value: "Old value" }]);
  await page.goto(`${collectionPath}?traits=${encodeURIComponent(traits)}`);
  await expect(page.getByText(/Some restored attributes are unavailable/)).toBeVisible();
  await expect(page.getByTestId("listing-card").filter({ visible: true })).toHaveCount(0);
  await filters(page);
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await page.getByRole("button", { name: "Done", exact: true }).click();
  await expect(page.getByText(/Some restored attributes are unavailable/)).toHaveCount(0);
  await expect(page.getByRole("link", { name: "View Alpha", exact: true })).toBeVisible();
});
