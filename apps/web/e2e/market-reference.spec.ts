import { test, expect, type Page, type APIRequestContext } from "@playwright/test";
import { mkdir, readFile } from "node:fs/promises";
import { resolve } from "node:path";

const evidence = process.env.QA_EVIDENCE_DIR ?? "/private/tmp/aggro-market-reference-evidence";
const api = `http://127.0.0.1:${process.env.QA_API_PORT ?? 44121}`;
const policy = "a".repeat(56);
const routes = {
  home: "/", collections: "/collections", collection: `/collections/cardano/${policy}`,
  asset: `/asset/cardano/${policy}416c706861`,
};
async function scenario(request: APIRequestContext, value: Record<string, unknown> = {}) {
  expect((await request.post(`${api}/__qa/scenario`, { data: value })).ok()).toBe(true);
}
async function prepare(page: Page, theme: "light" | "dark", width = 1440, role = "guest", motion = false) {
  await page.setViewportSize({ width, height: 960 });
  await page.emulateMedia({ colorScheme: theme, reducedMotion: motion ? "no-preference" : "reduce" });
  await page.addInitScript(({ theme, role }) => {
    localStorage.setItem("aggro_theme", theme);
    localStorage.setItem("aggro_qa_role", role);
  }, { theme, role });
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    if (url.hostname === "127.0.0.1" && /^\/_vercel\/(insights|speed-insights)\/script\.js$/.test(url.pathname))
      return route.fulfill({ status: 200, contentType: "application/javascript", body: "/* loopback QA: deployed Vercel telemetry is unavailable */" });
    return ["127.0.0.1", "localhost"].includes(url.hostname) || ["data:", "blob:"].includes(url.protocol)
      ? route.continue() : route.abort();
  });
}
async function open(page: Page, path: string) {
  await page.goto(path, { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true");
  await page.evaluate(() => document.fonts.ready);
}
async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
}
async function screenshot(page: Page, name: string) {
  for (const panel of await page.locator('[data-testid="live-listings"], [data-testid="recent-sales"]').all())
    await expect(panel).toHaveAttribute("aria-busy", "false", { timeout: 15000 });
  await page.waitForFunction(() => Array.from(document.images).filter(image => {
    const box = image.getBoundingClientRect();
    return box.bottom > 0 && box.top < innerHeight && box.right > 0 && box.left < innerWidth;
  }).every(image => image.complete), undefined, { timeout: 15_000 });
  await mkdir(evidence, { recursive: true });
  await page.screenshot({ path: `${evidence}/${name}.png`, fullPage: true, animations: "disabled" });
}
async function contrast(page: Page, full = false) {
  // Installed test-only axe source; no CDN/script download or production dependency.
  const source = await readFile(process.env.QA_AXE_SOURCE ?? resolve("node_modules/.pnpm/axe-core@4.14.0/node_modules/axe-core/axe.min.js"), "utf8");
  await page.evaluate(source => {
    const script = document.createElement("script");
    script.nonce = document.querySelector<HTMLScriptElement>("script[nonce]")?.nonce ?? "";
    script.textContent = source;
    document.head.append(script);
  }, source);
  const result = await page.evaluate(async full => {
    const axe = (window as unknown as { axe: { run: (context: unknown, options: unknown) => Promise<{ violations: unknown[]; incomplete: unknown[] }> } }).axe;
    return axe.run({ exclude: [["nextjs-portal"], ["[data-next-badge-root]"]] }, full
      ? { runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"] } }
      : { runOnly: { type: "rule", values: ["color-contrast"] } });
  }, full);
  await test.info().attach("contrast-review", { body: JSON.stringify(result, null, 2), contentType: "application/json" });
  expect(result.violations, "Accessibility violations require review; incomplete image-background checks remain manual").toEqual([]);
}
test.beforeEach(async ({ request }) => scenario(request));
test.afterEach(async ({ request }) => {
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(events.filter((row: { kind: string }) => row.kind === "blocked-network-write")).toEqual([]);
});
for (const [name, path] of Object.entries(routes)) for (const width of [390, 1440]) for (const theme of ["light", "dark"] as const) {
  test(`${name} ${width} ${theme}: reference layout and contrast`, async ({ page }) => {
    const errors: string[] = [];
    const consoleErrors: { text: string; url: string }[] = [];
    page.on("pageerror", error => errors.push(error.message));
    page.on("console", message => { if (message.type() === "error") consoleErrors.push({ text: message.text(), url: message.location().url }); });
    await prepare(page, theme, width, name === "asset" || name === "collection" ? "buyer" : "guest");
    await open(page, path);
    await expect(page.locator("main h1")).toHaveCount(1);
    if (name === "home") {
      await expect(page.getByTestId("home-market")).toBeVisible();
      await expect(page.getByTestId("market-intro").getByRole("heading", { level: 1 })).toBeVisible();
      await expect(page.getByTestId("home-top-sales")).toBeVisible();
      await expect(page.getByTestId("home-collections")).toBeVisible();
      await expect(page.locator(".hero-band")).toHaveCount(0);
    }
    await fits(page);
    await screenshot(page, `${name}-${width}-${theme}-mock-art`);
    if (name === "home") await page.screenshot({ path: `${evidence}/home-${width}-${theme}-first-fold-mock-art.png`, fullPage: false, animations: "disabled" });
    await test.info().attach("browser-console-errors", { body: JSON.stringify(consoleErrors, null, 2), contentType: "application/json" });
    const unexpectedConsoleErrors = consoleErrors.filter(message => {
      try {
        const url = new URL(message.url);
        // The harness deliberately aborts external analytics/media requests.
        return ["127.0.0.1", "localhost"].includes(url.hostname) || !message.text.includes("net::ERR_FAILED");
      } catch { return true; }
    });
    expect(unexpectedConsoleErrors, "Only explicitly blocked external requests may produce console errors").toEqual([]);
    await contrast(page, name === "home");
    expect(errors).toEqual([]);
  });
}
test("header geometry and navigation glyphs survive every changed breakpoint", async ({ page }) => {
  await prepare(page, "light");
  await open(page, "/");
  for (const width of [320, 359, 360, 389, 390, 639, 640, 767, 768, 1023, 1024, 1279, 1280, 1440]) {
    await page.setViewportSize({ width, height: 960 });
    const header = page.locator("header");
    for (const label of ["Menu", "Cart"]) {
      const control = header.getByRole("button", { name: label, exact: true });
      const box = await control.boundingBox();
      expect(box!.height).toBeGreaterThanOrEqual(44);
      expect(box!.width).toBeGreaterThanOrEqual(44);
      await expect(control).toHaveCSS("border-radius", "12px");
    }
    const wallet = header.getByTestId("wallet-button");
    expect((await wallet.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await expect(wallet).toHaveCSS("border-radius", "12px");
    if (width < 1024) await expect(header.getByRole("button", { name: "Search", exact: true })).toBeVisible();
    else {
      const nav = header.getByRole("navigation", { name: "Main navigation" });
      const market = nav.getByRole("link", { name: "Market", exact: true });
      const collections = nav.getByRole("link", { name: "Collections", exact: true });
      await expect(market.locator("svg")).toHaveClass(/lucide-compass/);
      await expect(collections.locator("svg")).toHaveClass(/lucide-grid-2x2/);
      await expect(market.locator("span").first()).toHaveCSS("gap", "8px");
    }
    await fits(page);
  }
  const footer = page.getByRole("contentinfo");
  await expect(footer.getByRole("link", { name: "Collections", exact: true }).locator("svg")).toHaveCount(1);
  await expect(footer.getByRole("link", { name: "Aggro PRO home", exact: true })).toBeVisible();
  await expect(footer).toContainText("One feed.");
  for (const action of ["Buy", "Sell", "Offer"]) await expect(footer.getByText(action, { exact: true })).toBeVisible();
  await expect(footer).toContainText("Midnight");
  await expect(footer).toContainText("Coming soon");
  for (const label of ["Market", "Collections", "Favorites", "Fee benefits"])
    await expect(footer.getByRole("link", { name: label, exact: true })).toBeVisible();
});
test("collections precede sales in DOM order, desktop columns and mobile stacking", async ({ page }) => {
  await prepare(page, "dark", 1440);
  await open(page, "/");
  const sales = page.getByTestId("home-top-sales"), collections = page.getByTestId("home-collections");
  for (const desk of [sales, collections]) {
    await expect(desk.getByRole("list")).toBeVisible();
    const links = desk.getByTestId(desk === sales ? "home-sale-link" : "home-collection-link");
    expect(await links.count()).toBeGreaterThan(0);
    expect(await links.count()).toBeLessThanOrEqual(10);
    await expect(links.first()).toHaveAttribute("href", desk === sales ? /^\/asset\/cardano\// : /^\/collections\/cardano\//);
  }
  const salesBox = (await sales.boundingBox())!, collectionsBox = (await collections.boundingBox())!;
  expect(await page.getByTestId("home-market").locator('[data-testid="home-collections"], [data-testid="home-top-sales"]').evaluateAll(elements => elements.map(element => element.getAttribute("data-testid")))).toEqual(["home-collections", "home-top-sales"]);
  expect(Math.abs(salesBox.y - collectionsBox.y)).toBeLessThan(2);
  expect(collectionsBox.x + collectionsBox.width).toBeLessThan(salesBox.x);
  await page.setViewportSize({ width: 320, height: 960 });
  const narrowSales = (await sales.boundingBox())!, narrowCollections = (await collections.boundingBox())!;
  expect(narrowSales.y).toBeGreaterThanOrEqual(narrowCollections.y + narrowCollections.height);
  await fits(page);
});
test("ranking range and chain filters preserve accessible selection and unavailable chains", async ({ page }) => {
  await prepare(page, "light", 390);
  await open(page, "/");
  const market = page.getByTestId("home-market");
  const ranges = market.getByRole("radiogroup", { name: "Market ranking range" });
  await ranges.getByRole("radio", { name: "7d", exact: true }).click();
  await expect(ranges.getByRole("radio", { name: "7d", exact: true })).toHaveAttribute("aria-checked", "true");
  await expect(page.getByTestId("home-top-sales").getByRole("list", { name: "7d top sales" })).toBeVisible();
  await expect(page.getByTestId("home-collections").getByRole("list", { name: "7d collection rankings" })).toBeVisible();
  await ranges.getByRole("radio", { name: "7d", exact: true }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(ranges.getByRole("radio", { name: "30d", exact: true })).toBeFocused();
  await expect(ranges.getByRole("radio", { name: "30d", exact: true })).toHaveAttribute("aria-checked", "true");
  for (const id of ["live-listings", "recent-sales"])
    await expect(page.getByTestId(id).getByText("All time", { exact: true })).toBeVisible();
  const chains = market.getByRole("radiogroup", { name: "Chain" });
  await expect(chains.getByRole("radio", { name: "Midnight", exact: true })).toBeDisabled();
  await chains.getByRole("radio", { name: "Cardano", exact: true }).click();
  await expect(chains.getByRole("radio", { name: "Cardano", exact: true })).toHaveAttribute("aria-checked", "true");
  await fits(page);
});
for (const data of ["empty", "error"]) test(`home ${data} state remains actionable`, async ({ page, request }) => {
  await scenario(request, { data });
  // The production loader intentionally shares successful public feeds for 5s.
  await page.waitForTimeout(5200);
  await prepare(page, "dark", 390);
  await open(page, "/");
  if (data === "empty") {
    await expect(page.getByText("No collections available for this chain.")).toBeVisible();
    await expect(page.getByRole("link", { name: /Explore collections/ }).first()).toBeVisible();
    await expect(page.getByTestId("home-top-sales")).toContainText("No sales in this range.");
  } else await expect(page.getByText("The market could not be loaded", { exact: true })).toBeVisible();
  await fits(page);
  await screenshot(page, `home-${data}-390-dark-mock-art`);
});
for (const theme of ["light", "dark"] as const) test(`${theme}: purple stays stable when a wallet connects and theme changes`, async ({ page }) => {
  await prepare(page, theme);
  await open(page, "/");
  const tokens = () => page.locator("body").evaluate(el => ({ accent: getComputedStyle(el).getPropertyValue("--accent").trim(), shell: getComputedStyle(el).getPropertyValue("--shell-accent").trim() }));
  const guest = await tokens();
  expect(guest.shell).toBe(guest.accent);
  await page.evaluate(() => { localStorage.setItem("aggro_qa_role", "buyer"); window.dispatchEvent(new Event("aggro-qa-role")); });
  await expect(page.locator("html")).toHaveAttribute("data-qa-role", "buyer");
  expect(await tokens()).toEqual(guest);
  const opposite = theme === "light" ? "Dark" : "Light";
  await page.locator("header").getByRole("radio", { name: opposite, exact: true }).click();
  await expect(page.locator("html")).toHaveClass(new RegExp(opposite.toLowerCase()));
  const changed = await tokens();
  expect(changed.shell).toBe(changed.accent);
  expect(changed.accent).not.toBe(guest.accent);
});
for (const theme of ["light", "dark"] as const) test(`${theme}: decorative hashes mutate sparsely, respond smoothly and pause in every static mode`, async ({ browser }) => {
  await mkdir(evidence, { recursive: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 960 }, recordVideo: { dir: `${evidence}/motion`, size: { width: 1440, height: 960 } } });
  const page = await context.newPage();
  await prepare(page, theme, 1440, "guest", true);
  await open(page, "/");
  const field = page.getByTestId("ambient-canvas");
  await expect(field).toHaveAttribute("aria-hidden", "true");
  await expect(field).toHaveCSS("pointer-events", "none");
  await expect(field).toHaveAttribute("data-motion", "interactive");
  expect(Number(await field.getAttribute("data-glyphs"))).toBeGreaterThan(0);
  const visiblePixels = await field.evaluate(node => {
    const canvas = node as HTMLCanvasElement;
    const pixels = canvas.getContext("2d")!.getImageData(0, 0, canvas.width, canvas.height).data;
    let painted = 0;
    for (let index = 3; index < pixels.length; index += 4) if (pixels[index] > 0) painted++;
    return painted;
  });
  expect(visiblePixels).toBeGreaterThan(100);
  await test.info().attach("glyph-paint", { body: JSON.stringify({ visiblePixels, mockArtwork: true }), contentType: "application/json" });
  const initialRevision = Number(await field.getAttribute("data-revision"));
  await expect(field).toHaveAttribute("data-active", "false");
  await expect.poll(async () => Number(await field.getAttribute("data-revision"))).toBeGreaterThan(initialRevision);
  await expect(field).toHaveAttribute("data-active", "false");
  // Record ordinary small pointer movements along the open page margin in each theme.
  for (const point of [[32, 130], [48, 170], [36, 210], [58, 255], [42, 300], [62, 345]]) {
    await page.mouse.move(point[0], point[1], { steps: 10 });
    await page.waitForTimeout(180);
  }
  await page.mouse.click(32, 380);
  await expect(field).toHaveAttribute("data-active", "true");
  await page.waitForTimeout(700);
  await screenshot(page, `ambient-${theme}-mock-art`);
  await page.mouse.move(1439, 959);
  await page.mouse.move(0, 0);
  await expect(field).toHaveAttribute("data-active", "false", { timeout: 4000 });
  await page.evaluate(() => {
    Object.defineProperty(document, "visibilityState", { configurable: true, value: "hidden" });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect(field).toHaveAttribute("data-motion", "static");
  await expect(field).toHaveAttribute("data-active", "false");
  const hiddenRevision = await field.getAttribute("data-revision");
  await page.waitForTimeout(2300);
  await expect(field).toHaveAttribute("data-revision", hiddenRevision!);
  await page.evaluate(() => {
    Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect(field).toHaveAttribute("data-motion", "interactive");
  await expect.poll(async () => Number(await field.getAttribute("data-revision"))).toBeGreaterThan(Number(hiddenRevision));
  await page.locator("header").getByRole("button", { name: "Menu", exact: true }).click();
  const appearance = page.getByTestId("site-menu").getByRole("button", { name: /interactive ambience/i });
  await appearance.click();
  await expect(field).toHaveAttribute("data-motion", "static");
  const offRevision = await field.getAttribute("data-revision");
  await page.waitForTimeout(2300);
  await expect(field).toHaveAttribute("data-revision", offRevision!);
  await appearance.click();
  await expect(field).toHaveAttribute("data-motion", "interactive");
  await expect.poll(async () => Number(await field.getAttribute("data-revision"))).toBeGreaterThan(0);
  await page.keyboard.press("Escape");
  await page.emulateMedia({ reducedMotion: "reduce" });
  await expect(field).toHaveAttribute("data-motion", "static");
  const reducedRevision = await field.getAttribute("data-revision");
  await page.waitForTimeout(2300);
  await expect(field).toHaveAttribute("data-revision", reducedRevision!);
  await expect(field).toHaveAttribute("data-active", "false");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await expect(field).toHaveAttribute("data-motion", "interactive");
  await expect.poll(async () => Number(await field.getAttribute("data-revision"))).toBeGreaterThan(Number(reducedRevision));
  const video = page.video();
  await context.close();
  await video?.saveAs(`${evidence}/motion-${theme}-mock-art.webm`);
});


test("collection ranking links retain native keyboard navigation", async ({ page }) => {
  await prepare(page, "dark");
  await open(page, "/");
  const choices = page.getByTestId("home-collection-link");
  const destination = await choices.nth(1).getAttribute("href");
  await choices.nth(1).focus();
  await expect(choices.nth(1)).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`${destination}$`));
});

test("broken collection artwork leaves identity, price and discovery controls usable", async ({ page }) => {
  await prepare(page, "light", 390);
  await page.route("**/art/logo.svg", route => route.fulfill({ status: 200, contentType: "image/svg+xml", body: "deliberately invalid QA artwork" }));
  await open(page, "/");
  const collections = page.getByTestId("home-collections");
  const row = collections.getByTestId("home-collection-link").first();
  await expect(row.getByRole("status", { name: /unavailable/ })).toBeVisible();
  await expect(row).toHaveAccessibleName(/Aggro Heroes/);
  await expect(row).toHaveAttribute("href", /^\/collections\/cardano\//);
  await expect(row.locator('[aria-label^="Floor "]')).toBeVisible();
  await expect(collections.getByRole("link", { name: "View all" })).toHaveAttribute("href", "/collections");
  await fits(page);
  await screenshot(page, "home-broken-art-390-light-mock-art");
});

test("long labels remain bounded in narrow compact ranking rows", async ({ page, request }) => {
  await scenario(request, { longLabels: true });
  await page.waitForTimeout(5200);
  await prepare(page, "dark", 320);
  for (const width of [320, 390]) {
    await page.setViewportSize({ width, height: 960 });
    await open(page, "/");
    for (const id of ["home-top-sales", "home-collections"]) {
      const desk = page.getByTestId(id);
      const row = desk.getByTestId(id === "home-top-sales" ? "home-sale-link" : "home-collection-link").first();
      await expect(row).toBeVisible();
      expect(await row.evaluate(node => node.scrollWidth - node.clientWidth)).toBeLessThanOrEqual(1);
      const deskBox = (await desk.boundingBox())!, rowBox = (await row.boundingBox())!;
      expect(rowBox.x).toBeGreaterThanOrEqual(deskBox.x);
      expect(rowBox.x + rowBox.width).toBeLessThanOrEqual(deskBox.x + deskBox.width);
      await expect(row).toHaveAccessibleName(id === "home-top-sales" ? /Delta/ : /Aggro Heroes/);
    }
    await screenshot(page, `home-long-label-${width}-dark-mock-art`);
    await fits(page);
  }
});

test("collection financial amounts stay on one line with full USD hints at narrow widths", async ({ context }) => {
  for (const theme of ["light", "dark"] as const) for (const width of [320, 390]) {
    const page = await context.newPage();
    await prepare(page, theme, width, "buyer");
    await open(page, routes.collection);
    const quotes = page.getByTestId("collection-quotes").first();
    for (const kind of ["floor", "volume"]) {
      const cell = quotes.locator(`[data-quote="${kind}"]`);
      const amount = cell.locator("p[title] > span").first();
      const hint = cell.getByTestId("usd-hint");
      await expect(amount).toHaveText(kind === "volume" ? "₳854" : "₳42");
      await expect(hint).toHaveText(kind === "volume" ? "($427.00)" : "($21.00)");
      for (const text of [amount, hint]) {
        await expect(text).toBeVisible();
        expect(await text.evaluate(node => { const range = document.createRange(); range.selectNodeContents(node); return range.getClientRects().length; })).toBe(1);
        const textBox = (await text.boundingBox())!, cellBox = (await cell.boundingBox())!;
        expect(textBox.x + textBox.width).toBeLessThanOrEqual(cellBox.x + cellBox.width + 1);
      }
    }
    await fits(page);
    await screenshot(page, `collection-stats-${width}-${theme}-mock-art`);
    await page.close();
  }
});

for (const width of [320, 1440]) test(`${width}px activity panels match and keep local and shared filters distinct`, async ({ page }) => {
  await prepare(page, "light", width);
  await open(page, "/");
  const live = page.getByTestId("live-listings"), recent = page.getByTestId("recent-sales");
  for (const panel of [live, recent]) {
    await expect(panel).toBeVisible();
    await expect(panel).toHaveAttribute("aria-busy", "false");
    await expect(panel.getByText("All time", { exact: true })).toBeVisible();
    expect(await panel.evaluate(node => node.scrollWidth - node.clientWidth)).toBeLessThanOrEqual(1);
  }
  await expect(live.getByTestId("live-listings-end")).toContainText("All available results shown");
  await expect(recent.getByTestId("recent-sales-end")).toContainText("All available results shown");
  await expect(live).toContainText("Up to 500 latest listings");
  await expect(recent).toContainText("Available sales history.");
  const paint = async (panel: typeof live) => panel.evaluate(node => {
    const style = getComputedStyle(node);
    return { radius: style.borderRadius, border: style.borderTopColor, background: style.backgroundColor };
  });
  expect(await paint(live)).toEqual(await paint(recent));
  const liveBox = (await live.boundingBox())!, recentBox = (await recent.boundingBox())!;
  if (width === 1440) {
    expect(Math.abs(liveBox.y - recentBox.y)).toBeLessThan(2);
    expect(liveBox.x + liveBox.width).toBeLessThan(recentBox.x);
  } else expect(recentBox.y).toBeGreaterThanOrEqual(liveBox.y + liveBox.height);
  await live.getByPlaceholder("Search live listings", { exact: true }).fill("No such cryptic collection 937");
  await expect(live).toContainText("No results match these filters.");
  await expect(recent.getByPlaceholder("Search recent sales", { exact: true })).toHaveValue("");
  await live.getByRole("button", { name: "Clear panel filters", exact: true }).click();
  await expect(live.getByPlaceholder("Search live listings", { exact: true })).toHaveValue("");
  await page.getByTestId("live-listings-filters-open").click();
  const drawer = page.getByTestId("live-listings-filters-drawer");
  await expect(drawer.getByTestId("live-listings-range").getByRole("radio", { name: "All time", exact: true })).toHaveAttribute("aria-checked", "true");
  await drawer.getByTestId("live-listings-range").getByRole("radio", { name: "7d", exact: true }).click();
  await drawer.getByTestId("live-listings-venue").click();
  await page.getByRole("option", { name: "Aggro", exact: true }).click();
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("live-listings-filters-open")).toBeFocused();
  for (const panel of [live, recent]) await expect(panel.getByText("Last 7d", { exact: true })).toBeVisible();
  await expect(page.getByTestId("home-market").getByRole("radio", { name: "24h", exact: true })).toHaveAttribute("aria-checked", "true");
  const liveVenues = live.getByTestId("market-listing-row").getByTestId("venue-badge");
  expect(await liveVenues.count()).toBeGreaterThan(0);
  for (const badge of await liveVenues.all()) await expect(badge).toHaveText("Aggro");
  await page.getByTestId("recent-sales-filters-open").click();
  await expect(page.getByTestId("recent-sales-venue")).toHaveAttribute("data-value", "all");
  await expect(page.getByTestId("recent-sales-range").getByRole("radio", { name: "7d", exact: true })).toHaveAttribute("aria-checked", "true");
  await page.getByTestId("recent-sales-filters-drawer").getByRole("button", { name: "Clear", exact: true }).click();
  await expect(page.getByTestId("recent-sales-range").getByRole("radio", { name: "All time", exact: true })).toHaveAttribute("aria-checked", "true");
  await page.keyboard.press("Escape");
  for (const panel of [live, recent]) await expect(panel.getByText("All time", { exact: true })).toBeVisible();
  await expect(page.getByTestId("home-market").getByRole("radio", { name: "24h", exact: true })).toHaveAttribute("aria-checked", "true");
  await page.getByTestId("live-listings-filters-open").click();
  await expect(page.getByTestId("live-listings-venue")).toHaveAttribute("data-value", "aggro");
  await expect(page.getByTestId("live-listings-range").getByRole("radio", { name: "All time", exact: true })).toHaveAttribute("aria-checked", "true");
  await page.keyboard.press("Escape");
  await fits(page);
  await screenshot(page, `activity-panels-${width}-light-mock-art`);
});

const annotatedViewports = [
  { width: 1084, height: 866 },
  { width: 1137, height: 866 },
  { width: 320, height: 866 },
  { width: 390, height: 844 },
  { width: 1440, height: 960 },
];

for (const viewport of annotatedViewports) for (const theme of ["light", "dark"] as const) {
  test(`annotated comments: ${viewport.width}x${viewport.height} ${theme} hero, segments, navigation and social link`, async ({ page }) => {
    const pageErrors: string[] = [];
    page.on("pageerror", error => pageErrors.push(error.message));
    await prepare(page, theme, viewport.width);
    await page.setViewportSize(viewport);
    await open(page, "/");

    const market = page.getByTestId("home-market");
    const hero = page.getByTestId("home-market-hero");
    const intro = page.getByTestId("market-intro");
    const ranges = hero.getByRole("radiogroup", { name: "Market ranking range" });
    const chains = hero.getByRole("radiogroup", { name: "Chain" });
    await expect(page.locator("main h1")).toHaveCount(1);
    await expect(hero.getByTestId("market-intro")).toHaveCount(1);
    await expect(hero.getByRole("heading", { level: 1 })).toHaveText("One feed.");
    await expect(hero.getByText("Market", { exact: true })).toHaveCount(0);
    const totals = hero.getByLabel("Global market totals");
    await expect(totals).toBeVisible();
    await expect(totals.locator("dt")).toHaveText(["24h volume", "Offer TVL", "Listings", "Collections"]);
    await expect(totals.locator("dd")).toHaveCount(4);
    // Totals and both filter groups share the same toolbar, replacing the old
    // Market label and separate statistics row. Natural wrapping remains valid.
    const toolbar = totals.locator("..");
    await expect(toolbar.getByRole("radiogroup")).toHaveCount(2);
    expect(await totals.evaluate(element => Boolean(element.nextElementSibling?.contains(element.parentElement!.querySelector('[role="radiogroup"]'))))).toBe(true);
    await expect(hero.getByTestId("home-top-sales")).toHaveCount(0);
    await expect(hero.getByTestId("home-collections")).toHaveCount(0);
    await expect(hero.getByTestId("live-listings")).toHaveCount(0);
    await expect(market).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    await expect(intro).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    await expect(hero).toHaveCSS("border-radius", "20px");
    expect(await hero.evaluate(element => getComputedStyle(element).backdropFilter)).toContain("blur(");
    expect(await hero.evaluate(element => getComputedStyle(element).backgroundColor)).not.toBe("rgba(0, 0, 0, 0)");

    const heroBox = (await hero.boundingBox())!;
    for (const child of [intro, ranges, chains, totals]) {
      const box = (await child.boundingBox())!;
      expect(box.x).toBeGreaterThanOrEqual(heroBox.x);
      expect(box.y).toBeGreaterThanOrEqual(heroBox.y);
      expect(box.x + box.width).toBeLessThanOrEqual(heroBox.x + heroBox.width);
      expect(box.y + box.height).toBeLessThanOrEqual(heroBox.y + heroBox.height);
    }
    for (const id of ["home-top-sales", "home-collections"])
      expect((await page.getByTestId(id).boundingBox())!.y).toBeGreaterThanOrEqual(heroBox.y + heroBox.height);
    const totalsBox = (await totals.boundingBox())!;
    const rangeBox = (await ranges.boundingBox())!;
    const chainBox = (await chains.boundingBox())!;
    if (viewport.width >= 1084) {
      expect(Math.abs(totalsBox.y + totalsBox.height / 2 - rangeBox.y - rangeBox.height / 2)).toBeLessThan(2);
      expect(Math.abs(rangeBox.y + rangeBox.height / 2 - chainBox.y - chainBox.height / 2)).toBeLessThan(2);
      expect(totalsBox.x + totalsBox.width).toBeLessThan(rangeBox.x);
    } else if (viewport.width < 768) {
      expect(rangeBox.y).toBeGreaterThanOrEqual(totalsBox.y + totalsBox.height);
    }
    const collectionsBox = (await page.getByTestId("home-collections").boundingBox())!;
    const salesBox = (await page.getByTestId("home-top-sales").boundingBox())!;
    expect(await market.locator('[data-testid="home-collections"], [data-testid="home-top-sales"]').evaluateAll(elements => elements.map(element => element.getAttribute("data-testid")))).toEqual(["home-collections", "home-top-sales"]);
    if (viewport.width >= 768) expect(collectionsBox.x + collectionsBox.width).toBeLessThan(salesBox.x);
    else expect(salesBox.y).toBeGreaterThanOrEqual(collectionsBox.y + collectionsBox.height);

    const segmentGeometry = [];
    for (const group of [ranges, chains]) {
      const groupPaint = await group.evaluate(element => {
        const style = getComputedStyle(element, "::before");
        return { height: Number.parseFloat(style.height), top: style.top, bottom: style.bottom };
      });
      expect(groupPaint.height).toBeGreaterThan(0);
      expect(groupPaint.height).toBeLessThanOrEqual(36);
      const selected = group.getByRole("radio", { checked: true });
      const selectedPaint = await selected.evaluate(element => Number.parseFloat(getComputedStyle(element, "::before").height));
      expect(selectedPaint).toBeGreaterThan(0);
      expect(selectedPaint).toBeLessThan(groupPaint.height);
      expect(selectedPaint).toBeLessThanOrEqual(32);
      for (const radio of await group.getByRole("radio").all()) {
        const box = (await radio.boundingBox())!;
        expect(box.width).toBeGreaterThanOrEqual(44);
        expect(box.height).toBeGreaterThanOrEqual(44);
      }
      segmentGeometry.push({ rail: groupPaint, selectedPaint });
    }
    await expect(chains.getByRole("radio", { name: "Midnight", exact: true })).toBeDisabled();
    await fits(page);
    await screenshot(page, `annotated-${viewport.width}-${theme}`);
    await page.screenshot({ path: `${evidence}/annotated-${viewport.width}-${theme}-first-fold.png`, animations: "disabled" });
    await contrast(page, [1084, 1137, 320].includes(viewport.width));

    const boundaryGeometry = [];
    if (viewport.width === 1084 && theme === "light") {
      for (const width of [479, 480, 767, 768, 1023, 1024, 1083, 1084, 1085]) {
        await page.setViewportSize({ width, height: viewport.height });
        await fits(page);
        const boundaryHero = (await hero.boundingBox())!;
        for (const group of [ranges, chains]) {
          const box = (await group.boundingBox())!;
          expect(box.x).toBeGreaterThanOrEqual(boundaryHero.x);
          expect(box.x + box.width).toBeLessThanOrEqual(boundaryHero.x + boundaryHero.width);
          for (const radio of await group.getByRole("radio").all())
            expect((await radio.boundingBox())!.height).toBeGreaterThanOrEqual(44);
        }
        boundaryGeometry.push({ width, totals: await totals.boundingBox(), range: await ranges.boundingBox(), chain: await chains.boundingBox() });
      }
      await page.setViewportSize(viewport);
    }

    await ranges.getByRole("radio", { name: "24h", exact: true }).focus();
    await page.keyboard.press("ArrowRight");
    await expect(ranges.getByRole("radio", { name: "7d", exact: true })).toBeFocused();
    await expect(ranges.getByRole("radio", { name: "7d", exact: true })).toHaveAttribute("aria-checked", "true");
    await page.keyboard.press("ArrowLeft");
    await expect(ranges.getByRole("radio", { name: "24h", exact: true })).toHaveAttribute("aria-checked", "true");
    for (const id of ["live-listings", "recent-sales"])
      await expect(page.getByTestId(id).getByText("All time", { exact: true })).toBeVisible();

    const footer = page.getByRole("contentinfo");
    const social = footer.getByRole("link", { name: "Aggro on X (@aggro_pro)", exact: true });
    await expect(social).toHaveAttribute("href", "https://x.com/aggro_pro");
    await expect(social).toHaveAttribute("target", "_blank");
    await expect(social).toHaveAttribute("rel", "noopener noreferrer");
    await expect(social.locator("svg")).toHaveAttribute("aria-hidden", "true");
    await expect(footer.getByRole("navigation", { name: "Footer", exact: true }).getByRole("link")).toHaveCount(4);
    await expect(footer.getByRole("navigation", { name: "Footer", exact: true }).getByRole("link", { name: /Aggro on X/ })).toHaveCount(0);
    const socialBox = (await social.boundingBox())!;
    expect(socialBox.width).toBeGreaterThanOrEqual(44);
    expect(socialBox.height).toBeGreaterThanOrEqual(44);
    await social.focus();
    await page.keyboard.press("Tab");
    await page.keyboard.press("Shift+Tab");
    await expect(social).toBeFocused();
    await expect(social).toHaveCSS("outline-width", "2px");
    await footer.screenshot({ path: `${evidence}/annotated-${viewport.width}-${theme}-footer.png`, animations: "disabled" });

    if (viewport.width >= 1024) {
      const navigation = page.locator("header").getByRole("navigation", { name: "Main navigation" });
      const homeLink = navigation.getByRole("link", { name: "Market", exact: true });
      const collectionsLink = navigation.getByRole("link", { name: "Collections", exact: true });
      async function expectActiveUnderline(active: typeof homeLink, inactive: typeof homeLink) {
        await expect(active).toHaveAttribute("aria-current", "page");
        await expect(active).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
        await expect(active).toHaveCSS("box-shadow", "none");
        const paint = await active.evaluate(element => ({ color: getComputedStyle(element, "::after").backgroundColor, height: getComputedStyle(element, "::after").height }));
        expect(Number.parseFloat(paint.height)).toBeGreaterThan(0);
        expect(paint.color).not.toBe("rgba(0, 0, 0, 0)");
        await expect(inactive).not.toHaveAttribute("aria-current");
        expect(await inactive.evaluate(element => getComputedStyle(element, "::after").backgroundColor)).toBe("rgba(0, 0, 0, 0)");
      }
      await expectActiveUnderline(homeLink, collectionsLink);
      await homeLink.focus();
      await page.keyboard.press("Tab");
      await page.keyboard.press("Shift+Tab");
      await expect(homeLink).toBeFocused();
      await expect(homeLink).toHaveCSS("outline-width", "2px");
      await collectionsLink.click();
      await expect.poll(() => new URL(page.url()).pathname).toBe("/collections");
      await expectActiveUnderline(collectionsLink, homeLink);
      await fits(page);
    } else {
      const menuTrigger = page.locator("header").getByRole("button", { name: "Menu", exact: true });
      await menuTrigger.click();
      const menu = page.getByTestId("site-menu");
      await expect(menu.getByRole("link", { name: "Market", exact: true })).toHaveAttribute("aria-current", "page");
      await expect(menu.locator(".nav-tab")).toHaveCount(0);
      await page.keyboard.press("Escape");
      await expect(menuTrigger).toBeFocused();
    }
    await test.info().attach("annotated-comment-geometry", { body: JSON.stringify({ viewport, theme, heroBox, totalsBox, rangeBox, chainBox, collectionsBox, salesBox, boundaryGeometry, segmentGeometry, socialBox }, null, 2), contentType: "application/json" });
    expect(pageErrors).toEqual([]);
  });
}
