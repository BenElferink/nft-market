import { test, expect, type Page, type Route } from "@playwright/test";
import { UNIT_ALPHA, waitForHomeDesks, waitForLiveListings } from "./design-lock";

const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43110)}`;
const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="384" height="384"><rect width="384" height="384" fill="#7c3aed"/></svg>';
const optimized = /^https:\/\/media\.example\//;
const direct = /^https:\/\/(gateway\.pinata\.cloud|fallback\.example)\/ipfs\//;
const hero = (page: Page) => page.getByTestId("asset-media").locator("img");
async function image(route: Route) { await route.fulfill({ status: 200, contentType: "image/svg+xml", body: svg }); }
async function open(page: Page) {
  await page.goto(`/asset/cardano/${UNIT_ALPHA}`, { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
  await expect(page.getByRole("heading", { name: "Alpha", exact: true })).toBeVisible();
}
async function loaded(page: Page) {
  await expect.poll(() => hero(page).evaluate((element: HTMLImageElement) => element.complete && element.naturalWidth > 0)).toBe(true);
}
async function twoFrames(page: Page) {
  await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
}
async function noOverflow(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true);
}

test.beforeEach(async ({ request }) => {
  expect((await request.post(`${apiURL}/__fixture/media`, { data: { enabled: true } })).ok()).toBe(true);
});
test.afterEach(async ({ request }) => {
  expect((await request.post(`${apiURL}/__fixture/media`, { data: { enabled: false } })).ok()).toBe(true);
});

for (const width of [320, 1440]) test(`optimized media loads eagerly and fits the asset/gallery at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const errors: string[] = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.route(optimized, image);
  await page.route(direct, image);
  await open(page);
  await expect(hero(page)).toHaveAttribute("src", "https://media.example/v1/image?ref=one&preset=large");
  await expect(hero(page)).toHaveAttribute("loading", "eager");
  await expect(hero(page)).toHaveAttribute("fetchpriority", "high");
  await expect(hero(page)).toHaveAttribute("srcset", "https://media.example/v1/image?ref=one&preset=small 384w, https://media.example/v1/image?ref=one&preset=large 1024w");
  await loaded(page);
  await expect(page.getByTestId("asset-media").getByTestId("media-skeleton")).toHaveCount(0);
  await expect(page.getByTestId("asset-media-thumb").first().locator("img")).toHaveAttribute("loading", "lazy");
  await noOverflow(page);
  await page.getByRole("button", { name: "Alternate", exact: true }).click();
  await expect(hero(page)).toHaveAttribute("src", "https://media.example/v1/image?ref=two&preset=large");
  await loaded(page);
  await noOverflow(page);
  expect(errors).toEqual([]);
});

for (const width of [320, 1440]) test(`media visual QA captures home and asset at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.route(optimized, image);
  await page.route(direct, image);
  await page.goto("/", { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
  await waitForHomeDesks(page);
  await waitForLiveListings(page);
  await noOverflow(page);
  await page.screenshot({ path: test.info().outputPath(`home-${width}.png`), fullPage: true, animations: "disabled" });
  await open(page);
  await loaded(page);
  await noOverflow(page);
  await page.screenshot({ path: test.info().outputPath(`asset-${width}.png`), fullPage: true, animations: "disabled" });
});

test("an optimized failure falls back once and finishes without retry loops", async ({ page }) => {
  const attempts: string[] = [];
  await page.route(optimized, async route => { attempts.push(route.request().url()); await route.abort("failed"); });
  await page.route(direct, async route => { attempts.push(route.request().url()); await image(route); });
  await open(page);
  await expect(hero(page)).toHaveAttribute("src", `https://gateway.pinata.cloud/ipfs/${cid}/one.png`);
  await expect(hero(page)).not.toHaveAttribute("srcset");
  await loaded(page);
  await expect(page.getByTestId("asset-media").getByRole("status")).toHaveCount(0);
  const settled = attempts.length;
  await twoFrames(page);
  expect(attempts).toHaveLength(settled);
  // The hero and two image thumbnails each have at most two attempts.
  expect(attempts.length).toBeLessThanOrEqual(6);
  expect(attempts.some(url => direct.test(url))).toBe(true);
});

test("public gateway configuration routes the bounded direct fallback", async ({ page }) => {
  let configured!: () => void;
  const configurationApplied = new Promise<void>(resolve => { configured = resolve; });
  await page.route(`${apiURL}/config`, async route => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...await response.json(), mediaGateways: ["https://fallback.example/ipfs/"] } });
  });
  await page.route(optimized, async route => { await configurationApplied; await route.abort("failed"); });
  await page.route(direct, image);
  await open(page);
  await expect(page.getByTestId("trading-status")).toContainText("contract release is being prepared");
  configured();
  await expect(hero(page)).toHaveAttribute("src", `https://fallback.example/ipfs/${cid}/one.png`);
  await loaded(page);
});

for (const width of [320, 768, 1440]) test(`exhaustion shows artwork and keyboard recovery without nested thumbnail actions at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  let recovering = false;
  const attempts: string[] = [];
  await page.route(optimized, async route => { attempts.push(route.request().url()); if (recovering) await image(route); else await route.abort("failed"); });
  await page.route(direct, async route => { attempts.push(route.request().url()); if (recovering) await image(route); else await route.abort("failed"); });
  await open(page);
  const media = page.getByTestId("asset-media");
  await expect(media.getByRole("status", { name: "Alpha unavailable" })).toBeVisible();
  await expect(hero(page)).toHaveAttribute("src", "/art/token.svg");
  await loaded(page);
  await expect(media.getByText("Media unavailable", { exact: true })).toHaveCount(0);
  await expect(media.getByText("◇", { exact: true })).toHaveCount(0);
  // At tablet widths the gallery sits below the first viewport; queued images
  // must enter it before either request attempt can run.
  await page.getByTestId("asset-media-thumb").first().scrollIntoViewIfNeeded();
  await expect(page.getByTestId("asset-media-thumb").first().locator("img")).toHaveAttribute("src", "/art/token.svg");
  await media.scrollIntoViewIfNeeded();
  await noOverflow(page);
  await page.screenshot({ path: test.info().outputPath(`exhausted-${width}.png`), fullPage: true, animations: "disabled" });
  const retry = media.getByRole("button", { name: "Retry media" });
  await expect(retry).toBeVisible();
  await expect(media.getByRole("link", { name: "Open original" })).toHaveAttribute("href", `https://gateway.pinata.cloud/ipfs/${cid}/one.png`);
  await expect(page.getByTestId("asset-media-thumb").locator("button, a")).toHaveCount(0);
  const settled = attempts.length;
  await twoFrames(page);
  expect(attempts).toHaveLength(settled);
  recovering = true;
  await retry.focus();
  await expect(retry).toBeFocused();
  await page.keyboard.press("Enter");
  await loaded(page);
  await expect(media.getByRole("status")).toHaveCount(0);
  await noOverflow(page);
});

test("switching gallery files ignores an earlier pending optimized request", async ({ page }) => {
  let resolveOld!: () => void;
  const oldResponse = new Promise<void>(resolve => { resolveOld = resolve; });
  let held = false;
  await page.route(optimized, async route => {
    const url = new URL(route.request().url());
    if (url.searchParams.get("ref") === "one" && url.searchParams.get("preset") === "large") {
      held = true;
      await oldResponse;
    }
    await image(route);
  });
  await page.route(direct, image);
  await open(page);
  await expect.poll(() => held).toBe(true);
  await expect(page.getByTestId("asset-media").getByTestId("media-skeleton")).toBeVisible();
  await page.getByRole("button", { name: "Alternate", exact: true }).click();
  await expect(hero(page)).toHaveAttribute("src", "https://media.example/v1/image?ref=two&preset=large");
  await loaded(page);
  resolveOld();
  await twoFrames(page);
  await expect(hero(page)).toHaveAttribute("src", "https://media.example/v1/image?ref=two&preset=large");
  await expect(page.getByTestId("asset-media").getByRole("status")).toHaveCount(0);
});

test("the opt-in fixture restores original captured media when disabled", async ({ request }) => {
  const enabled = await (await request.get(`${apiURL}/assets/cardano/${UNIT_ALPHA}`)).json();
  expect(enabled.resolved.listing.image).toBe(`ipfs://${cid}/one.png`);
  expect(enabled.resolved.listing.files[0].delivery.small).toContain("ref=two");
  await request.post(`${apiURL}/__fixture/media`, { data: { enabled: false } });
  const disabled = await (await request.get(`${apiURL}/assets/cardano/${UNIT_ALPHA}`)).json();
  expect(disabled.resolved.listing.image).toBe("/api/art/aggro-chain?kind=token");
  expect(disabled.resolved.listing.imageDelivery).toBeUndefined();
  expect(disabled.resolved.listing.files[0].src).toBe("/api/art/aggro-chain?kind=logo");
  expect(disabled.resolved.listing.files[0].delivery).toBeUndefined();
});
