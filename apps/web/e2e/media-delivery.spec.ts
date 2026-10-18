import { test, expect, type Page, type Route } from "@playwright/test";
import { UNIT_ALPHA, waitForHomeDesks, waitForLiveListings } from "./design-lock";

const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43110)}`;
const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const source = (file: string) => `${apiURL}/ipfs/${cid}/${file}.png`;
const mediaRequests = `${apiURL}/ipfs/**`;
let directGatewayRequests: string[] = [];
function observeDirectGatewayRequests(page: Page) {
  page.on("request", request => {
    const host = new URL(request.url()).hostname;
    if (host.endsWith("pinata.cloud") || host.endsWith("mypinata.cloud")) directGatewayRequests.push(request.url());
  });
}
const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="384" height="384"><rect width="384" height="384" fill="#7c3aed"/></svg>';
const hero = (page: Page) => page.getByTestId("asset-media").locator("img");
async function image(route: Route) { await route.fulfill({ status: 200, contentType: "image/svg+xml", headers: { "Access-Control-Allow-Origin": "*" }, body: svg }); }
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

test.beforeEach(async ({ request, page }) => {
  directGatewayRequests = [];
  observeDirectGatewayRequests(page);
  expect((await request.post(`${apiURL}/__fixture/media`, { data: { enabled: true } })).ok()).toBe(true);
});
test.afterEach(async ({ request }) => {
  expect((await request.post(`${apiURL}/__fixture/media`, { data: { enabled: false } })).ok()).toBe(true);
  expect(directGatewayRequests).toEqual([]);
});

for (const width of [320, 768, 1440]) test(`API media loads eagerly and fits the asset/gallery at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const errors: string[] = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.route(mediaRequests, image);
  await open(page);
  await expect(hero(page)).toHaveAttribute("src", source("one"));
  await expect(hero(page)).toHaveAttribute("loading", "eager");
  await expect(hero(page)).toHaveAttribute("fetchpriority", "high");
  await expect(hero(page)).not.toHaveAttribute("srcset");
  await expect(hero(page)).not.toHaveAttribute("crossorigin");
  await loaded(page);
  await expect(page.getByTestId("asset-media").getByTestId("media-skeleton")).toHaveCount(0);
  await expect(page.getByTestId("asset-media-thumb").first().locator("img")).toHaveAttribute("loading", "lazy");
  await noOverflow(page);
  await page.getByRole("button", { name: "Alternate", exact: true }).click();
  await expect(hero(page)).toHaveAttribute("src", source("two"));
  await loaded(page);
  await noOverflow(page);
  expect(errors).toEqual([]);
});

for (const width of [320, 768, 1440]) test(`pending media shows a skeleton without delaying its request at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  let release!: () => void;
  const response = new Promise<void>(resolve => { release = resolve; });
  await page.route(mediaRequests, async route => { await response; await image(route); });
  try {
    const requested = page.waitForRequest(source("one"));
    await open(page);
    await requested;
    await expect(hero(page)).toHaveAttribute("src", source("one"));
    const skeleton = page.getByTestId("asset-media").getByTestId("media-skeleton");
    await expect(skeleton).toBeVisible();
    await expect(skeleton).toHaveAttribute("aria-hidden", "true");
    await expect(skeleton).toHaveCSS("pointer-events", "none");
    const mediaBox = await hero(page).boundingBox();
    expect(await skeleton.boundingBox()).toEqual(mediaBox);
    await noOverflow(page);
    await page.screenshot({ path: test.info().outputPath(`pending-${width}.png`), fullPage: true, animations: "disabled" });
    release();
    await loaded(page);
    await expect(skeleton).toHaveCount(0);
    await noOverflow(page);
  } finally {
    release();
  }
});

for (const width of [320, 768, 1440]) for (const surface of ["home", "asset"]) test(`API media preserves the content path and filename on ${surface} at ${width}px`, async ({ page, request }) => {
  await page.setViewportSize({ width, height: 900 });
  expect((await request.post(`${apiURL}/__fixture/media`, { data: { enabled: true, filenameQuery: true } })).ok()).toBe(true);
  const url = `${source("one")}?filename=Art%20One.png`;
  const attempts: string[] = [];
  const errors: string[] = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.route(mediaRequests, async route => {
    attempts.push(route.request().url());
    expect(new URL(route.request().url()).searchParams.has("pinataGatewayToken")).toBe(false);
    await image(route);
  });
  let displayed = page.locator(`img[src="${url}"]`).first();
  if (surface === "asset") await open(page);
  else {
    await page.goto("/", { waitUntil: "domcontentloaded" });
    await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
    await waitForHomeDesks(page);
    await waitForLiveListings(page);
    // Alpha is an older ask outside the initial virtual window. Find it through
    // the same panel search a visitor uses before inspecting its media request.
    await page.getByRole("searchbox", { name: "Search live listings", exact: true }).fill("Alpha");
    const row = page.getByTestId("live-listings").getByTestId("market-listing-row");
    await expect(row).toHaveCount(1);
    await expect(row).toContainText("Alpha");
    displayed = row.getByRole("img", { name: "Alpha", exact: true });
  }
  await expect(displayed).toHaveAttribute("src", url);
  await displayed.scrollIntoViewIfNeeded();
  await expect(displayed).not.toHaveAttribute("crossorigin");
  await expect.poll(() => displayed.evaluate((element: HTMLImageElement) => element.complete && element.naturalWidth > 0)).toBe(true);
  expect(attempts).toContain(url);
  const settled = attempts.length;
  await twoFrames(page);
  expect(attempts).toHaveLength(settled);
  if (surface === "asset") {
    await expect(hero(page)).toHaveAttribute("src", url);
    await expect(page.getByTestId("asset-media").getByRole("status")).toHaveCount(0);
    await expect(page.getByTestId("asset-media").getByTestId("media-skeleton")).toHaveCount(0);
  }
  await noOverflow(page);
  await page.screenshot({ path: test.info().outputPath(`api-${surface}-${width}.png`), fullPage: true, animations: "disabled" });
  expect(errors).toEqual([]);
});

test("native media sources are discoverable and load without JavaScript", async ({ browser, baseURL }) => {
  const context = await browser.newContext({ javaScriptEnabled: false });
  try {
    const page = await context.newPage();
    observeDirectGatewayRequests(page);
    await page.route(mediaRequests, image);
    await page.goto(`${baseURL}/asset/cardano/${UNIT_ALPHA}`, { waitUntil: "domcontentloaded" });
    await expect(hero(page)).toHaveAttribute("src", source("one"));
    await expect(hero(page)).toHaveAttribute("loading", "eager");
    await loaded(page);
    await expect(page.getByTestId("asset-media").getByTestId("media-skeleton")).toHaveCount(0);
  } finally {
    await context.close();
  }
});

for (const width of [320, 768, 1440]) test(`HTML and file media use one API URL at ${width}px`, async ({ page, request }) => {
  await page.setViewportSize({ width, height: 900 });
  expect((await request.post(`${apiURL}/__fixture/media`, { data: { enabled: true, interactiveIpfs: true } })).ok()).toBe(true);
  const htmlUrl = `${apiURL}/ipfs/${cid}/interactive.html`;
  const scriptUrl = `${apiURL}/ipfs/${cid}/interactive.js`;
  const styleUrl = `${apiURL}/ipfs/${cid}/interactive.css`;
  const modelUrl = `${apiURL}/ipfs/${cid}/model.glb`;
  const fileUrl = `${apiURL}/ipfs/${cid}/file.bin`;
  const requests: string[] = [];
  await page.route(mediaRequests, async route => {
    const url = route.request().url();
    requests.push(url);
    if (url === htmlUrl) await route.fulfill({ status: 200, contentType: "text/html", body: '<html><head><link rel="stylesheet" href="./interactive.css" crossorigin="anonymous"></head><body><script src="./interactive.js" crossorigin="anonymous"></script></body></html>' });
    else if (url === scriptUrl || url === styleUrl) {
      // The iframe has an opaque sandbox origin; relative resources stay on API.
      expect(route.request().headers().origin).toBe("null");
      await route.fulfill({ status: 200, headers: { "Access-Control-Allow-Origin": "*" },
        contentType: url === scriptUrl ? "application/javascript" : "text/css",
        body: url === scriptUrl ? 'document.body.textContent="API interactive media"' : "body { color: rgb(1, 2, 3); }" });
    } else await image(route);
  });
  await open(page);
  await page.getByRole("button", { name: "Interactive", exact: true }).click();
  const frame = page.getByTestId("asset-media").locator("iframe");
  await expect(frame).toHaveAttribute("src", htmlUrl);
  await expect(frame).toHaveAttribute("sandbox", "allow-scripts");
  await expect(frame).toHaveAttribute("referrerpolicy", "no-referrer");
  const interactive = page.frameLocator('[data-testid="asset-media"] iframe').getByText("API interactive media");
  await expect(interactive).toBeVisible();
  await expect(interactive).toHaveCSS("color", "rgb(1, 2, 3)");
  await expect(page.getByRole("button", { name: /Use .* gateway/ })).toHaveCount(0);
  await page.getByRole("button", { name: "Model", exact: true }).click();
  await expect(page.getByRole("link", { name: "Open file", exact: true })).toHaveAttribute("href", modelUrl);
  await expect(page.getByRole("link", { name: "Open file via dedicated gateway", exact: true })).toHaveCount(0);
  await expect(page.getByTestId("asset-media").locator("iframe")).toHaveCount(0);
  for (const url of [htmlUrl, scriptUrl, styleUrl]) expect(requests.filter(requested => requested === url)).toHaveLength(1);
  expect(requests).not.toContain(modelUrl);
  await page.getByRole("button", { name: "File", exact: true }).click();
  await expect(page.getByRole("link", { name: "Open file", exact: true })).toHaveAttribute("href", fileUrl);
  expect(requests).not.toContain(fileUrl);
  await noOverflow(page);
  await page.screenshot({ path: test.info().outputPath(`html-files-${width}.png`), fullPage: true, animations: "disabled" });
});

for (const width of [320, 768, 1440]) test(`media visual QA captures home and asset at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.route(mediaRequests, image);
  await page.goto("/", { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 30_000 });
  await waitForHomeDesks(page);
  await waitForLiveListings(page);
  await expect(page.getByTestId("market-listing-row").first().locator("img")).toHaveAttribute("loading", "lazy");
  await noOverflow(page);
  await page.screenshot({ path: test.info().outputPath(`home-${width}.png`), fullPage: true, animations: "disabled" });
  await open(page);
  await loaded(page);
  await noOverflow(page);
  await page.screenshot({ path: test.info().outputPath(`asset-${width}.png`), fullPage: true, animations: "disabled" });
});

for (const width of [320, 768, 1440]) test(`an API 403 shows stock artwork and keyboard retry at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  let recovering = false;
  const attempts: string[] = [];
  await page.route(mediaRequests, async route => {
    attempts.push(route.request().url());
    if (recovering) await image(route); else await route.fulfill({ status: 403, headers: { "Access-Control-Allow-Origin": "*" }, body: "Forbidden" });
  });
  await open(page);
  const media = page.getByTestId("asset-media");
  await expect(media.getByRole("status", { name: "Alpha unavailable" })).toBeVisible();
  await expect(hero(page)).toHaveAttribute("src", "/art/token.svg");
  await expect(media.getByTestId("media-skeleton")).toHaveCount(0);
  await loaded(page);
  await expect(media.getByText("Media unavailable", { exact: true })).toHaveCount(0);
  await page.getByTestId("asset-media-thumb").first().scrollIntoViewIfNeeded();
  await expect(page.getByTestId("asset-media-thumb").first().locator("img")).toHaveAttribute("src", "/art/token.svg");
  await media.scrollIntoViewIfNeeded();
  await noOverflow(page);
  await page.screenshot({ path: test.info().outputPath(`failed-${width}.png`), fullPage: true, animations: "disabled" });
  const retry = media.getByRole("button", { name: "Retry media" });
  await expect(retry).toBeVisible();
  await expect(media.getByRole("link", { name: "Open original" })).toHaveAttribute("href", source("one"));
  await expect(page.getByTestId("asset-media-thumb").locator("button, a")).toHaveCount(0);
  expect(attempts).toContain(source("one"));
  const settled = attempts.length;
  await twoFrames(page);
  expect(attempts).toHaveLength(settled);
  recovering = true;
  await retry.focus();
  await expect(retry).toBeFocused();
  const apiRetry = page.waitForRequest(source("one"));
  await page.keyboard.press("Enter");
  await apiRetry;
  await loaded(page);
  await expect(hero(page)).toHaveAttribute("src", source("one"));
  await expect(media.getByRole("status")).toHaveCount(0);
  await noOverflow(page);
});

test("switching gallery files ignores an earlier pending API request", async ({ page }) => {
  let resolveOld!: () => void;
  const oldResponse = new Promise<void>(resolve => { resolveOld = resolve; });
  let held = false;
  await page.route(mediaRequests, async route => {
    if (route.request().url() === source("one")) {
      held = true;
      await oldResponse;
    }
    await image(route);
  });
  try {
    await open(page);
    await expect.poll(() => held).toBe(true);
    await expect(hero(page)).toHaveAttribute("src", source("one"));
    await page.getByRole("button", { name: "Alternate", exact: true }).click();
    await expect(hero(page)).toHaveAttribute("src", source("two"));
    await loaded(page);
    resolveOld();
    await twoFrames(page);
    await expect(hero(page)).toHaveAttribute("src", source("two"));
    await expect(page.getByTestId("asset-media").getByRole("status")).toHaveCount(0);
  } finally {
    resolveOld();
  }
});

test("the opt-in fixture restores original captured media when disabled", async ({ request }) => {
  const enabled = await (await request.get(`${apiURL}/assets/cardano/${UNIT_ALPHA}`)).json();
  expect(enabled.resolved.listing.image).toBe(`ipfs://${cid}/one.png`);
  expect(enabled.resolved.listing.files[0].src).toBe(`ipfs://${cid}/two.png`);
  await request.post(`${apiURL}/__fixture/media`, { data: { enabled: false } });
  const disabled = await (await request.get(`${apiURL}/assets/cardano/${UNIT_ALPHA}`)).json();
  expect(disabled.resolved.listing.image).toBe("/api/art/aggro-chain?kind=token");
  expect(disabled.resolved.listing.files[0].src).toBe("/api/art/aggro-chain?kind=logo");
});
