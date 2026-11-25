import { test, expect, type Locator, type Page } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";
import { openDesign, waitForHomeDesks, collectionPath, assetPath, walletPath, POLICY_HERO, UNIT_ALPHA, SEED_SELLER_STAKE, semanticColors } from "./design-lock";

const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43110)}`;
const labels = ["Listed", "Sold", "Price updated", "Unlisted", "Offer placed", "Offer accepted", "Offer rejected", "Offer cancelled"];

async function fits(page: Page) {
  expect(await page.evaluate(() => Math.max(document.documentElement.scrollWidth, document.body.scrollWidth) <= innerWidth + 1)).toBe(true);
}
async function signal(badges: Locator, size: "s" | "m" = "s") {
  const colors = await semanticColors(badges.page());
  const metrics = await badges.evaluateAll(elements => elements.map(element => {
    const style = getComputedStyle(element);
    const rail = getComputedStyle(element, "::before");
    const box = element.getBoundingClientRect();
    return {
      label: element.textContent, radius: style.borderRadius, height: box.height, minimum: style.minHeight, lineHeight: Number.parseFloat(style.lineHeight), font: style.fontSize,
      color: style.color, background: style.backgroundColor, rail: rail.width,
      overflow: element.scrollWidth - element.clientWidth,
      icons: Array.from(element.querySelectorAll("svg, .chain-currency-symbol")).map(icon => ({ hidden: Boolean(icon.closest('[aria-hidden="true"]')), width: icon.getBoundingClientRect().width })),
    };
  }));
  expect(metrics.length).toBeGreaterThan(0);
  for (const item of metrics) {
    expect(item.radius, item.label ?? "Badge").toBe("5px");
    const minimum = size === "s" ? 24 : 28;
    expect(item.minimum).toBe(`${minimum}px`);
    expect(item.height, item.label ?? "Badge").toBeGreaterThanOrEqual(minimum);
    expect(item.height, item.label ?? "Badge").toBeLessThanOrEqual(minimum + item.lineHeight * 2);
    expect(item.font).toBe(size === "s" ? "11px" : "12px");
    expect(item.color).toBe(colors.foreground);
    expect(item.background).not.toBe("rgba(0, 0, 0, 0)");
    expect(item.rail).toBe("3px");
    expect(item.overflow, item.label ?? "Badge").toBeLessThanOrEqual(1);
    for (const icon of item.icons) {
      expect(icon.hidden).toBe(true);
      expect(icon.width).toBeGreaterThanOrEqual(12);
    }
  }
}
async function target(control: Locator) {
  await expect(control).toBeVisible();
  const box = (await control.boundingBox())!;
  expect(box.width).toBeGreaterThanOrEqual(44);
  expect(box.height).toBeGreaterThanOrEqual(44);
}
async function mediaThumbsFit(page: Page) {
  const thumbs = page.getByTestId("asset-media-thumb");
  const originals = await thumbs.evaluateAll(elements => elements.map(element => (element as HTMLElement).style.width));
  try {
    for (const { width, wideGlyphs } of [
      ...[40, 64, 80, 81, 96, 97].map(width => ({ width, wideGlyphs: false })),
      { width: 81, wideGlyphs: true },
    ]) {
      await thumbs.evaluateAll((elements, size) => elements.forEach(element => { (element as HTMLElement).style.width = `${size}px`; }), width);
      const badges = thumbs.locator(".badge");
      await expect(badges.first()).toBeVisible();
      // Exercise wider glyph metrics at the icon breakpoint on every OS.
      // Linux originally wrapped HTML/Audio here while macOS happened to fit.
      await badges.evaluateAll((elements, wider) => elements.forEach(element => {
        (element as HTMLElement).style.letterSpacing = wider ? "0.15em" : "";
      }), wideGlyphs);
      const layout = await badges.evaluateAll(elements => elements.map(element => {
        const bounds = element.getBoundingClientRect();
        const thumb = element.closest('[data-testid="asset-media-thumb"]')!.getBoundingClientRect();
        const text = Array.from(element.childNodes).find(node => node.nodeType === Node.TEXT_NODE && node.textContent?.trim());
        const range = document.createRange();
        if (text) range.selectNodeContents(text);
        return {
          label: element.textContent, font: getComputedStyle(element).fontSize,
          height: bounds.height, width: bounds.width, thumbWidth: thumb.width,
          textLines: text ? range.getClientRects().length : 0,
          overflow: element.scrollWidth - element.clientWidth,
          iconWidths: Array.from(element.querySelectorAll(".badge-icon")).map(icon => icon.getBoundingClientRect().width),
        };
      }));
      expect(layout.length).toBeGreaterThanOrEqual(3);
      for (const badge of layout) {
        expect(badge.height, badge.label ?? "Media badge").toBe(24);
        expect(badge.font).toBe("11px");
        expect(badge.width).toBeLessThanOrEqual(badge.thumbWidth + 1);
        expect(badge.thumbWidth).toBe(width);
        expect(badge.textLines, badge.label ?? "Media badge").toBe(1);
        expect(badge.overflow, badge.label ?? "Media badge").toBeLessThanOrEqual(1);
        expect(badge.iconWidths).toEqual([width <= 80 ? 0 : 14]);
      }
    }
  } finally {
    await thumbs.locator(".badge").evaluateAll(elements => elements.forEach(element => {
      (element as HTMLElement).style.removeProperty("letter-spacing");
    }));
    await thumbs.evaluateAll((elements, widths) => elements.forEach((element, index) => { (element as HTMLElement).style.width = widths[index]; }), originals);
  }
}
async function contrast(page: Page) {
  const source = await readFile(process.env.QA_AXE_SOURCE ?? resolve("node_modules/.pnpm/axe-core@4.14.0/node_modules/axe-core/axe.min.js"), "utf8");
  await page.evaluate(source => {
    const script = document.createElement("script");
    script.nonce = document.querySelector<HTMLScriptElement>("script[nonce]")?.nonce ?? "";
    script.textContent = source;
    document.head.append(script);
  }, source);
  const result = await page.evaluate(async () => {
    const axe = (window as unknown as { axe: { run: (context: unknown, options: unknown) => Promise<{ violations: unknown[]; incomplete: unknown[] }> } }).axe;
    return axe.run({ include: [[".badge"]] }, { runOnly: { type: "rule", values: ["color-contrast", "label-content-name-mismatch"] } });
  });
  await test.info().attach("badge-accessibility", { body: JSON.stringify(result, null, 2), contentType: "application/json" });
  expect(result.violations).toEqual([]);
}
async function openActivity(page: Page, width: number) {
  if (width < 1024) {
    await page.locator("header").getByRole("button", { name: "Menu", exact: true }).click();
    await page.getByTestId("site-menu").getByTestId("activity-toggle").click();
  } else await page.locator("header").getByTestId("activity-toggle").click();
  await expect(page.getByTestId("activity-drawer")).toBeVisible();
}

test.beforeAll(async ({ request, browser, baseURL }) => {
  await request.post(`${apiURL}/__fixture/activity`, { data: { mode: "history" } });
  // Warm SSR shell reads coalesce for five seconds. Wait for the changed fixture
  // snapshot once rather than asserting stale drawer data or sleeping per case.
  const page = await browser.newPage({ baseURL, viewport: { width: 1440, height: 1000 } });
  try {
    await expect.poll(async () => {
      await page.goto("/", { waitUntil: "load" });
      await openActivity(page, 1440);
      return page.getByTestId("activity-drawer").getByTestId("activity-kind").allTextContents();
    }, { timeout: 20_000, intervals: [250, 500, 1000] }).toEqual(expect.arrayContaining(labels));
  } finally { await page.close(); }
});
test.afterAll(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/activity`, { data: { mode: "captured" } });
});
test.afterEach(async ({ request }) => {
  await request.post(`${apiURL}/__fixture/media`, { data: { enabled: false } });
});

for (const theme of ["light", "dark"] as const) for (const width of [320, 479, 480, 639, 640, 1023, 1024, 1440]) {
  test(`Signal activity badges stay legible at ${width}px in ${theme}`, async ({ page }, testInfo) => {
    const errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.setViewportSize({ width, height: 1000 });
    await openDesign(page, "/", theme);
    await waitForHomeDesks(page);
    const cards = page.getByTestId("home-activity-grid").getByTestId("activity-card");
    await expect(page.getByTestId("activity-feed")).toHaveAttribute("data-total", "48");
    for (const label of labels) {
      const badge = cards.getByTestId("activity-card-kind").filter({ hasText: new RegExp(`^${label}$`) }).first();
      // The window feed mounts only the rows near the viewport: scroll until this kind appears.
      for (let step = 0; step < 40 && !(await badge.count()); step++) { await page.evaluate(() => window.scrollBy(0, 300)); await page.waitForTimeout(50); }
      await badge.scrollIntoViewIfNeeded();
      await expect(badge).toBeVisible();
      await signal(badge);
      await expect(badge.locator("svg")).toHaveCount(1);
    }
    await page.evaluate(() => window.scrollTo(0, 0));
    await cards.first().scrollIntoViewIfNeeded();
    const offer = cards.nth(4);
    await expect(offer).toHaveAttribute("href", collectionPath(POLICY_HERO));
    await expect(offer.getByTestId("activity-card-kind")).toHaveText("Offer placed");
    await signal(offer.getByTestId("activity-card-offer-scope"));
    await expect(offer.getByTestId("activity-card-kind").locator("svg.lucide-hand-coins")).toHaveCount(1);
    await signal(cards.first().getByTestId("venue-badge"));
    const currency = cards.first().getByTestId("venue-badge").locator(".chain-currency-symbol");
    await expect(currency).toHaveText("₳");
    await expect(currency).toHaveCSS("color", (await semanticColors(page)).cardano);
    await expect(cards.first().getByTestId("venue-badge").locator(".chain-mark")).toHaveCount(0);
    await expect(page.getByTestId("home-chain-filter-cardano").locator(".chain-mark")).toHaveCount(1);
    await expect(page.locator(".badge svg.lucide-sparkles")).toHaveCount(0);
    await signal(page.getByTestId("live-badge"));
    await expect(page.getByTestId("live-badge")).toHaveAccessibleName(/Aggro trading: Offline/);
    expect(await page.locator(".market-heartbeat-dot").evaluate(element => getComputedStyle(element).animationName)).toBe("none");
    await target(page.locator("header").getByTestId("wallet-button"));
    await fits(page);
    const capture = (width === 320 && theme === "dark") || (width === 1440 && theme === "light");
    if (capture) {
      await offer.screenshot({ path: testInfo.outputPath("collection-offer.png"), animations: "disabled" });
      await cards.first().scrollIntoViewIfNeeded();
      await page.screenshot({ path: testInfo.outputPath("activity-cards.png"), animations: "disabled" });
    }
    if (width === 320 || width === 1440) await contrast(page);
    await page.evaluate(() => scrollTo(0, 0));
    await openActivity(page, width);
    const drawer = page.getByTestId("activity-drawer");
    for (const label of labels) {
      const badge = drawer.getByTestId("activity-kind").filter({ hasText: new RegExp(`^${label}$`) }).first();
      await expect(badge).toBeVisible();
      await signal(badge, "m");
    }
    await signal(drawer.getByTestId("venue-badge").first(), "m");
    await expect.poll(async () => drawer.getByTestId("activity-row").evaluateAll(rows => rows.every((row, index) => index === 0 || row.getBoundingClientRect().top >= rows[index - 1].getBoundingClientRect().bottom - 1))).toBe(true);
    const rowGeometry = await drawer.getByTestId("activity-row").evaluateAll(rows => rows.map(row => {
      const bounds = row.getBoundingClientRect();
      const group = row.querySelector(".activity-chips")!;
      const badges = Array.from(group.children).map(badge => {
        const box = badge.getBoundingClientRect();
        return { center: box.top + box.height / 2, right: box.right, left: box.left };
      });
      return { overflow: row.scrollWidth - row.clientWidth, badgeRight: group.getBoundingClientRect().right, right: bounds.right, wrap: getComputedStyle(group).flexWrap, badges };
    }));
    for (const row of rowGeometry) {
      expect(row.overflow).toBeLessThanOrEqual(1);
      expect(row.badgeRight).toBeLessThanOrEqual(row.right + 1);
      expect(row.wrap).toBe("nowrap");
      expect(row.badges).toHaveLength(2);
      expect(Math.abs(row.badges[0].center - row.badges[1].center)).toBeLessThanOrEqual(1);
      expect(row.badges[1].left).toBeGreaterThanOrEqual(row.badges[0].right);
    }
    await target(drawer.getByRole("button", { name: "Close drawer", exact: true }));
    if (capture) await page.screenshot({ path: testInfo.outputPath("activity-drawer.png"), animations: "disabled" });
    if (width === 320 || width === 1440) await contrast(page);
    const firstRow = drawer.getByTestId("activity-row").first();
    await page.keyboard.press("Tab");
    await firstRow.focus();
    await expect(firstRow).toBeFocused();
    await expect(firstRow).toHaveCSS("outline-width", "2px");
    const href = await firstRow.getAttribute("href");
    expect(href).toMatch(/^\/asset\/cardano\//);
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(new RegExp(`${href}$`));
    await expect(drawer).toHaveCount(0);
    await fits(page);
    expect(errors).toEqual([]);
  });
}

for (const theme of ["light", "dark"] as const) for (const width of [320, 1440]) {
  test(`Signal identity and media badges retain sibling flows at ${width}px in ${theme}`, async ({ page, request }, testInfo) => {
    const errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.setViewportSize({ width, height: 1000 });
    await openDesign(page, "/collections", theme);
    const catalogChain = page.getByTestId("all-collections").getByTestId("chain-badge").first();
    await signal(catalogChain);
    await expect(catalogChain.locator(".chain-currency-symbol")).toHaveText("₳");
    await expect(catalogChain.locator(".chain-currency-symbol")).toHaveCSS("color", (await semanticColors(page)).cardano);
    await expect(catalogChain.locator(".chain-mark")).toHaveCount(0);
    await fits(page);
    await openDesign(page, collectionPath(POLICY_HERO), theme);
    await signal(page.getByTestId("chain-badge").first());
    const listing = page.getByTestId("listing-card").filter({ hasText: "Alpha" });
    await expect(listing.getByRole("link", { name: "Alpha", exact: true })).toHaveAttribute("href", assetPath(UNIT_ALPHA));
    await signal(listing.getByTestId("venue-badge"));
    await expect(page.getByTestId("policy-lock")).toBeVisible();
    await fits(page);
    await openDesign(page, walletPath(SEED_SELLER_STAKE), theme);
    await expect(page.getByTestId("wallet-asset").first()).toBeVisible();
    await signal(page.getByTestId("chain-badge").first());
    await fits(page);
    await request.post(`${apiURL}/__fixture/media`, { data: { enabled: true, interactiveIpfs: true } });
    await page.route(`${apiURL}/ipfs/**`, async route => {
      if (route.request().url().endsWith("interactive.html")) await route.fulfill({ status: 200, contentType: "text/html", body: "<!doctype html><title>Fixture</title><p>Interactive artwork</p>" });
      else await route.fulfill({ status: 200, contentType: "image/svg+xml", body: '<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><path fill="#6040c0" d="M0 0h16v16H0z"/></svg>' });
    });
    await openDesign(page, assetPath(UNIT_ALPHA), theme);
    await signal(page.getByTestId("asset-identity-badges").getByTestId("chain-badge"));
    await signal(page.getByTestId("asset-listing").getByTestId("venue-badge"));
    const story = page.getByTestId("market-activity");
    await expect(story.getByTestId("activity-row").first()).toBeVisible();
    await expect(story.getByTestId("activity-thumb")).toHaveCount(0);
    await expect(story.locator(".activity-chips").first()).toHaveCSS("padding-left", "0px");
    expect(await story.getByTestId("activity-row").first().evaluate(row => row.scrollWidth - row.clientWidth)).toBeLessThanOrEqual(1);
    await mediaThumbsFit(page);
    const media = page.getByTestId("asset-media");
    await page.getByRole("button", { name: "Model", exact: true }).click();
    await signal(media.locator(".badge").filter({ hasText: /^3D$/ }));
    const file = media.getByRole("link", { name: "Open file", exact: true });
    await target(file);
    const modelBadge = media.locator(".media-kind-badge").filter({ hasText: /^3D$/ });
    expect(await file.evaluate(element => getComputedStyle(element.parentElement!).flexWrap)).toBe("nowrap");
    const modelBounds = (await modelBadge.boundingBox())!;
    const fileBounds = (await file.boundingBox())!;
    expect(Math.abs(modelBounds.y + modelBounds.height / 2 - fileBounds.y - fileBounds.height / 2)).toBeLessThanOrEqual(1);
    await expect(file).toHaveAttribute("href", /\/model\.glb$/);
    await page.keyboard.press("Tab");
    await file.focus();
    await expect(file).toHaveCSS("outline-width", "2px");
    expect(await file.locator("svg").evaluate(icon => Boolean(icon.closest('[aria-hidden="true"]')))).toBe(true);
    await fits(page);
    await contrast(page);
    if (width === 320 || theme === "light") {
      await media.scrollIntoViewIfNeeded();
      await page.screenshot({ path: testInfo.outputPath("asset-media.png"), animations: "disabled" });
    }
    await page.getByRole("button", { name: "Interactive", exact: true }).click();
    await expect(media.locator("iframe")).toHaveAttribute("sandbox", "allow-scripts");
    await page.getByRole("button", { name: "File", exact: true }).click();
    await expect(media.getByRole("link", { name: "Open file", exact: true })).toHaveAttribute("href", /\/file\.bin$/);
    await target(media.getByRole("link", { name: "Open file", exact: true }));
    await fits(page);
    expect(errors).toEqual([]);
  });
}
