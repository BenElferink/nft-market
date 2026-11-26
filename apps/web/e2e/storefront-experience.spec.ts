import { assetCard, pageFits } from "./asset-card-assertions";
import { waitForStreamsRevealed } from "./design-lock";
import {
  expect,
  test,
  type Page,
  type Locator,
  type APIRequestContext,
} from "@playwright/test";
const api = `http://127.0.0.1:${process.env.QA_API_PORT ?? 44121}`;
const policy = "a".repeat(56),
  unit = policy + "416c706861";
const asset = `/asset/cardano/${unit}`,
  collection = `/collections/cardano/${policy}`;
const owner =
  "addr1q9knw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fslm56p9";
type Role =
  "guest" | "buyer" | "owner" | "holder" | "wrong-network" | "no-proof";
async function scenario(
  request: APIRequestContext,
  value: Record<string, unknown> = {},
) {
  expect(
    (await request.post(`${api}/__qa/scenario`, { data: value })).ok(),
  ).toBe(true);
}
async function prepare(
  page: Page,
  role: Role = "buyer",
  theme: "light" | "dark" | "system" = "dark",
  width = 1440,
) {
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({
    colorScheme: theme === "system" ? "light" : theme,
    reducedMotion: "reduce",
  });
  await page.addInitScript(
    ({ role, theme }) => {
      localStorage.setItem("aggro_qa_role", role);
      localStorage.setItem("aggro_theme", theme);
    },
    { role, theme },
  );
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    // Safari upgrades even loopback HTTP subresources under this directive.
    // Adapt only the test transport; retain nonces and every other CSP rule.
    // Real production uses HTTPS; production CSP verification runs separately.
    if (
      page.context().browser()?.browserType().name() === "webkit" &&
      url.protocol === "http:" &&
      url.hostname === "127.0.0.1" &&
      route.request().resourceType() === "document"
    ) {
      const response = await route.fetch();
      const headers = response.headers();
      if (headers["content-security-policy"])
        headers["content-security-policy"] = headers[
          "content-security-policy"
        ].replace(/upgrade-insecure-requests;?/g, "");
      return route.fulfill({ response, headers });
    }
    return ["127.0.0.1", "localhost"].includes(url.hostname) ||
      ["data:", "blob:"].includes(url.protocol)
      ? route.continue()
      : route.abort();
  });
}
async function open(page: Page, path: string) {
  await page.goto(path, { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", {
    timeout: 60_000,
  });
  await expect(page.locator("html")).toHaveAttribute(
    "data-qa-role",
    /guest|buyer|owner|holder|wrong-network|no-proof/,
  );
  // Streamed Suspense content lands in batches after load; until then the page
  // holds a hidden duplicate of controls such as asset-filters-open.
  await waitForStreamsRevealed(page);
}
async function fits(page: Page) {
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  ).toBe(true);
}
// Assert rendered paint, not only the presence of styling classes.
async function glass(surface: Locator, theme: "light" | "dark", radius?: number) {
  await expect(surface).toBeVisible();
  const paint = await surface.evaluate(node => {
    const style = getComputedStyle(node);
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = 1;
    const context = canvas.getContext("2d")!;
    context.fillStyle = style.backgroundColor;
    context.fillRect(0, 0, 1, 1);
    const alpha = context.getImageData(0, 0, 1, 1).data[3] / 255;
    context.clearRect(0, 0, 1, 1);
    context.fillStyle = style.color;
    context.fillRect(0, 0, 1, 1);
    return { alpha, foregroundAlpha: context.getImageData(0, 0, 1, 1).data[3] / 255,
      blur: style.backdropFilter || style.getPropertyValue("-webkit-backdrop-filter"),
      opacity: style.opacity, radius: parseFloat(style.borderTopLeftRadius),
      fits: node.scrollWidth <= node.clientWidth + 1 };
  });
  expect(paint.alpha).toBeCloseTo(theme === "light" ? .6 : .5, 2);
  expect(paint.foregroundAlpha).toBe(1);
  expect(paint.blur).toBe("blur(4px)");
  expect(paint.opacity).toBe("1");
  if (radius !== undefined) expect(paint.radius).toBe(radius);
  expect(paint.fits).toBe(true);
}
async function controlGeometry(control: Locator) {
  await expect(control).toHaveCSS("border-radius", "12px");
  expect((await control.boundingBox())!.height).toBeGreaterThanOrEqual(44);
}
async function drawerGlass(page: Page, id: string, theme: "light" | "dark") {
  const drawer = page.getByTestId(id);
  await glass(drawer, theme, 0);
  const scrim = page.locator(".drawer-scrim").last();
  await expect(scrim).toHaveCSS("backdrop-filter", "none");
  const alpha = await scrim.evaluate(node => {
    const canvas = document.createElement("canvas"), context = canvas.getContext("2d")!;
    context.fillStyle = getComputedStyle(node).backgroundColor;
    context.fillRect(0, 0, 1, 1);
    return context.getImageData(0, 0, 1, 1).data[3] / 255;
  });
  expect(alpha).toBeCloseTo(.48, 2);
  const close = drawer.getByRole("button", { name: "Close drawer", exact: true });
  const box = (await close.boundingBox())!;
  expect(box.height).toBeGreaterThanOrEqual(44);
  expect(box.width).toBeGreaterThanOrEqual(44);
  await fits(page);
  await page.screenshot({ path: test.info().outputPath(`${id}-${theme}.png`), animations: "disabled" });
  return drawer;
}
// Window feeds mount only the rows near the viewport; scroll until one mounts.
async function revealRow(page: Page, row: Locator) {
  for (let step = 0; step < 40 && !(await row.count()); step++) {
    await page.evaluate(() => window.scrollBy(0, Math.round(innerHeight * 0.75)));
    await page.waitForTimeout(100);
  }
  await row.scrollIntoViewIfNeeded();
}
async function reviewBuy(page: Page) {
  await open(page, asset);
  await page
    .getByTestId("listing-actions")
    .getByRole("button", { name: "Buy", exact: true })
    .click();
  const drawer = page.getByTestId("tx-confirm-drawer");
  await expect(drawer.getByTestId("fee-breakdown")).toBeVisible();
  await expect(drawer.getByTestId("tx-confirm")).toBeEnabled();
  return drawer;
}
test.beforeEach(async ({ request }) => scenario(request));
test.afterEach(async ({ request }) => {
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter(
      (row: { kind: string }) => row.kind === "blocked-network-write",
    ),
    "UI must not contact a real chain or unsupported write boundary",
  ).toEqual([]);
});
const routes = [
  { name: "market", path: "/", role: "guest" },
  { name: "collections", path: "/collections", role: "guest" },
  { name: "collection", path: collection, role: "buyer" },
  { name: "asset", path: asset, role: "buyer" },
  { name: "wallet", path: `/wallet/cardano/${owner}`, role: "owner" },
  { name: "inventory", path: "/inventory", role: "holder" },
  { name: "favorites", path: "/favorites", role: "guest" },
  { name: "discounts", path: "/discounts", role: "buyer" },
  { name: "operator", path: "/operator/registry", role: "owner" },
] as const;
for (const route of routes)
  for (const width of [320, 1440])
    for (const theme of ["light", "dark"] as const) {
      test(`${route.name}: ${width}px ${theme} renders without overflow`, async ({
        page,
      }) => {
        const errors: string[] = [];
        page.on("pageerror", (error) => errors.push(error.message));
        await prepare(page, route.role, theme, width);
        await open(page, route.path);
        await expect(
          page.getByRole("heading", { name: "Not found", exact: true }),
        ).toHaveCount(0);
        const headings: Record<string, RegExp> = {
          collections: /collections/i,
          collection: /Aggro Heroes/i,
          asset: /Alpha/i,
          favorites: /Favorites/i,
          discounts: /Discounts/i,
          operator: /Registry operator/i,
        };
        if (route.name === "wallet" || route.name === "inventory") {
          await expect(
            page.getByRole("tablist", { name: "Wallet inventory" }),
          ).toBeVisible();
          await expect(
            page.getByRole("tab", { name: /listed/i }).first(),
          ).toBeVisible();
          if (route.name === "inventory")
            await expect(page).toHaveURL(/\/wallet\/cardano\//);
        } else if (route.name === "market") {
          await expect(page.getByTestId("home-market").getByRole("heading", { level: 1 })).toBeVisible();
        } else
          await expect(
            page.getByRole("heading", { name: headings[route.name] }).first(),
          ).toBeVisible();
        await expect(page.locator("html")).toHaveClass(new RegExp(theme));
        if (route.name === "discounts")
          await expect(
            page.getByRole("table", { name: "Aggro service fee tiers" }),
          ).toBeVisible();
        for (const surface of await page.locator("main .surface-panel, main .glass, main .glass-strong, main .market-card").all()) {
          if (await surface.isVisible()) await glass(surface, theme, 20);
        }
        for (const inset of await page.locator("main .surface-inset").all())
          await expect(inset).toHaveCSS("backdrop-filter", "none");
        for (const control of await page.locator("main .btn-primary, main .btn-ghost, main .tool-select").all()) {
          if (!(await control.isVisible())) continue;
          const box = (await control.boundingBox())!;
          // docs/storefront-design.md: inline Copy and Re-sync utilities are 32px
          // on fine pointers and 44px on coarse ones. Everything else is 44px.
          const inline = await control.evaluate(node => node.classList.contains("btn-inline"));
          const minimum = inline && !(await page.evaluate(() => matchMedia("(pointer: coarse)").matches)) ? 32 : 44;
          expect(box.height, await control.evaluate(node => node.outerHTML.slice(0, 160))).toBeGreaterThanOrEqual(minimum);
          if (inline) expect(box.width).toBeGreaterThanOrEqual(minimum);
          await expect(control).toHaveCSS("border-radius", "12px");
        }
        if (route.name !== "market") {
          const title = page.locator("main h1").first();
          if (await title.count()) await expect(title).toHaveCSS("font-size", width < 640 ? "20px" : "24px");
        }
        await fits(page);
        await page.screenshot({
          path: test.info().outputPath(`${route.name}-${width}-${theme}.png`),
          fullPage: false,
          animations: "disabled",
          timeout: 10_000,
        });
        expect(errors).toEqual([]);
      });
    }
test("buyer reviews exact fees and fake confirmation clears the action", async ({
  page,
  request,
}) => {
  await prepare(page);
  const drawer = await reviewBuy(page);
  await expect(drawer).toContainText("Aggro service fee");
  await expect(drawer).toContainText("Collection royalties");
  await drawer.getByTestId("tx-confirm").click();
  await expect(drawer).toBeHidden();
  await expect(page.getByText("Pending first acquisition", { exact: true })).toHaveCount(0);
  await expect(
    page.getByTestId("toast").filter({ hasText: "QA transaction confirmed" }),
  ).toBeVisible();
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-submit"),
  ).toEqual([{ kind: "fake-submit", action: "buy" }]);
});
test("confirmed acquisition from /discounts closes the review and keeps focus inside the benefit panel", async ({
  page,
  request,
}) => {
  await scenario(request, { verified: true });
  await prepare(page);
  await open(page, "/discounts");
  const benefit = page.getByTestId("holder-benefits");
  await benefit.getByRole("button", { name: "Buy lowest on Aggro" }).click();
  const drawer = page.getByTestId("tx-confirm-drawer");
  await expect(drawer.getByTestId("tx-confirm")).toBeEnabled();
  await drawer.getByTestId("tx-confirm").click();
  await expect(drawer).toBeHidden();
  await expect(page.getByText("Pending first acquisition", { exact: true })).toHaveCount(0);
  await expect.poll(() => benefit.evaluate(node => node.contains(document.activeElement))).toBe(true);
  await expect(
    page.getByTestId("toast").filter({ hasText: "QA transaction confirmed" }),
  ).toBeVisible();
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-submit"),
  ).toEqual([{ kind: "fake-submit", action: "buy" }]);
});
test("rejected approval keeps review open with actionable error", async ({
  page,
  request,
}) => {
  await scenario(request, { outcome: "error" });
  await prepare(page);
  const drawer = await reviewBuy(page);
  await drawer.getByTestId("tx-confirm").click();
  await expect(drawer.getByRole("alert")).toContainText("QA wallet rejected");
  await expect(drawer).toBeVisible();
  await expect(drawer.getByTestId("tx-confirm")).toBeEnabled();
});
test("pending check and explicit retry reuse the stored fake transaction without another wallet attempt", async ({
  page,
  request,
}) => {
  await scenario(request, { outcome: "pending" });
  await prepare(page);
  const drawer = await reviewBuy(page);
  await drawer.getByTestId("tx-confirm").click();
  await expect(drawer.getByRole("status")).toContainText(
    "do not sign a replacement",
  );
  await drawer
    .getByRole("button", { name: "Check transaction status" })
    .click();
  await drawer
    .getByRole("button", { name: "Retry previous signed transaction" })
    .click();
  await expect(drawer.getByRole("status")).toContainText("resent");
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-submit"),
  ).toHaveLength(1);
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-retry"),
  ).toHaveLength(1);
});
test("quote failure blocks confirmation rather than inventing a fee", async ({
  page,
  request,
}) => {
  await scenario(request, { quoteError: true });
  await prepare(page);
  await open(page, asset);
  await page
    .getByTestId("listing-actions")
    .getByRole("button", { name: "Buy", exact: true })
    .click();
  await expect(page.getByTestId("tx-confirm-error")).toContainText("expired");
  await expect(page.getByTestId("tx-confirm")).toBeDisabled();
});
test("owner sees unlist and buyer controls are absent", async ({ page }) => {
  await prepare(page, "owner");
  await open(page, asset);
  const actions = page.getByTestId("listing-actions");
  await expect(
    actions.getByRole("button", { name: "Unlist", exact: true }),
  ).toBeVisible();
  await expect(
    actions.getByRole("button", { name: "Buy", exact: true }),
  ).toHaveCount(0);
  await actions.getByRole("button", { name: "Unlist", exact: true }).click();
  await expect(
    page.getByTestId("tx-confirm-drawer").getByTestId("fee-breakdown"),
  ).toBeVisible();
});
test("holder validates list price and reviews list without buyer controls", async ({
  page,
}) => {
  await prepare(page, "holder");
  await open(page, asset);
  const form = page.getByTestId("asset-list");
  await controlGeometry(form.getByRole("textbox", { name: "List price" }));
  await expect(
    form.getByRole("button", { name: "List", exact: true }),
  ).toBeDisabled();
  await form.getByRole("textbox", { name: "List price" }).fill("-1");
  await expect(
    form.getByRole("button", { name: "List", exact: true }),
  ).toBeDisabled();
  await form.getByRole("textbox", { name: "List price" }).fill("100");
  await form.getByRole("button", { name: "List", exact: true }).click();
  await expect(page.getByTestId("tx-confirm-drawer")).toContainText(
    "Confirm list",
  );
});
test("wrong network blocks trading and hides personalized discounts", async ({
  page,
}) => {
  await prepare(page, "wrong-network");
  await open(page, "/discounts");
  await expect(
    page.locator('[role="alert"]:not(#__next-route-announcer__)'),
  ).toContainText(/network|mainnet/i);
  await expect(page.getByRole("progressbar")).toHaveCount(0);
  await open(page, asset);
  const actions = page.getByTestId("listing-actions");
  await expect(
    actions.getByRole("button", { name: "Buy", exact: true }),
  ).toBeDisabled();
  await expect(
    actions.getByRole("button", { name: "Buy", exact: true }),
  ).toHaveAttribute("title", /mainnet/i);
  await expect(actions.getByTestId("add-to-cart")).toBeDisabled();
});
for (const count of [99, 100, 199, 200, 299, 300])
  test(`discount threshold ${count} uses authoritative schedule`, async ({
    page,
    request,
  }) => {
    await scenario(request, { count });
    await prepare(page);
    await open(page, "/discounts");
    await expect(
      page.getByText(`${count} confirmed transactions`, { exact: false }),
    ).toBeVisible();
    await expect(
      page.getByRole("row").filter({ hasText: "Your rate" }),
    ).toHaveCount(1);
    if (count < 300)
      await expect(page.getByRole("progressbar")).toHaveAttribute(
        "aria-valuenow",
        String(count % 100),
      );
    else await expect(page.getByText("Lowest fees unlocked")).toBeVisible();
  });
test("disconnected discounts show base tiers, request no personal history and connect is actionable", async ({
  page,
}) => {
  await prepare(page, "guest");
  const personal: string[] = [];
  page.on("request", (req) => {
    if (req.url().endsWith("/loyalty/summary")) personal.push(req.url());
  });
  await open(page, "/discounts");
  await expect(
    page.getByRole("button", { name: "Connect to see your fees" }),
  ).toBeVisible();
  await expect(
    page.getByRole("table", { name: "Aggro service fee tiers" }),
  ).toBeVisible();
  await expect(page.getByText("Your rate")).toHaveCount(0);
  await page.waitForLoadState("networkidle");
  expect(personal).toEqual([]);
  await page
    .getByRole("button", { name: "Connect to see your fees" })
    .click();
  await expect(page.getByRole("progressbar")).toBeVisible();
});
test("unsupported identity proof is explicit and retains base fees", async ({
  page,
  request,
}) => {
  await scenario(request, { verified: false });
  await prepare(page, "no-proof");
  await open(page, "/discounts");
  await expect(
    page.getByText(
      "This wallet does not support identity proofs. Trading remains available at base fees.",
    ),
  ).toBeVisible();
});
test("holder verification applies benefit and full-cost acquisition review never submits", async ({
  page,
  request,
}) => {
  await scenario(request, { verified: true });
  await prepare(page);
  await open(page, "/discounts");
  const benefit = page.getByTestId("holder-benefits");
  await benefit.getByRole("button", { name: "Buy lowest on Aggro" }).click();
  await expect(page.getByTestId("fee-breakdown")).toContainText("42");
  await page.keyboard.press("Escape");
  await expect(
    benefit.getByRole("button", { name: "Buy lowest on Aggro" }),
  ).toBeFocused();
  await benefit.getByRole("button", { name: "Verify holder benefit" }).click();
  await expect(benefit.getByText("Applied", { exact: true })).toBeVisible();
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-submit"),
  ).toHaveLength(0);
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-proof").length,
  ).toBeGreaterThan(0);
});

for (const width of [320, 768, 1440]) for (const theme of ["light", "dark"] as const) {
  test(`holder integration: ${width}px ${theme} prices survive full purchase review`, async ({ page, request }) => {
    await scenario(request, { count: 199, holder: "eligible" });
    await prepare(page, "buyer", theme, width);
    const errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    await open(page, "/discounts");
    const benefit = page.getByTestId("holder-benefits");
    await expect(benefit.getByText("Applied", { exact: true })).toBeVisible();
    await expect(page.getByLabel("Original 5 ADA, holder discount 1 ADA, final 4 ADA", { exact: true })).toBeVisible();
    await expect(page.getByLabel("Original 25 ADA, holder discount 5 ADA, final 20 ADA", { exact: true })).toBeVisible();
    await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "99");
    await expect(benefit.getByRole("link", { name: "View collection" })).toHaveAttribute("href", /\/collections\/cardano\/8804474/);
    const quoteRequest = page.waitForRequest(request => request.url().endsWith("/loyalty/quote"));
    const buy = benefit.getByRole("button", { name: "Buy lowest on Aggro" });
    await buy.focus();
    await page.keyboard.press("Enter");
    const input = (await quoteRequest).postDataJSON();
    expect(input.wallet.stakeAddress).toMatch(/^stake1/);
    expect(input.wallet.holderHints).toHaveLength(1);
    expect(input.intent.build.listings[0].id).toBe("qa-holder-listing");
    const drawer = page.getByTestId("tx-confirm-drawer");
    await expect(drawer.getByTestId("tx-confirm")).toBeEnabled();
    await expect(drawer).toContainText("Final service fee: 3 ADA");
    await expect(drawer).toContainText("Holder benefits applied: bad-fox-3d");
    await expect(drawer.getByTestId("fee-breakdown")).toContainText("42");
    await page.keyboard.press("Tab");
    expect(await drawer.evaluate(node => node.contains(document.activeElement))).toBe(true);
    await fits(page);
    expect(await drawer.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
    await page.screenshot({ path: test.info().outputPath(`holder-review-${width}-${theme}.png`), animations: "disabled" });
    await page.keyboard.press("Escape");
    await expect(buy).toBeFocused();
    const events = await (await request.get(`${api}/__qa/events`)).json();
    expect(events.filter((row: { kind: string }) => row.kind === "fake-submit")).toHaveLength(0);
    expect(errors).toEqual([]);
  });
}

test("holder integration: loading, failed proof, retry and opt-out retain honest prices", async ({ page, request }) => {
  await scenario(request, { delayMs: 800 });
  await prepare(page, "buyer", "light", 320);
  await open(page, "/discounts");
  await expect(page.getByTestId("fee-summary-loading")).toBeVisible();
  await expect(page.getByTestId("holder-benefits")).toBeVisible();
  let reject = true;
  await page.route("**/loyalty/holder/challenge", route => reject
    ? route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ error: "QA proof temporarily unavailable" }) })
    : route.continue());
  await page.getByRole("button", { name: "Verify holder benefit" }).click();
  await expect(page.getByRole("alert").filter({ hasText: "QA proof temporarily unavailable" })).toBeVisible();
  await expect(page.getByText("Applied", { exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "Continue at loyalty fee without holder benefit", exact: true }).click();
  await expect(page.getByLabel(/holder discount/)).toHaveCount(0);
  reject = false;
  await page.getByRole("button", { name: "Verify holder benefit" }).click();
  await expect(page.getByText("Applied", { exact: true })).toBeVisible();
  await fits(page);
});

test("holder integration: expired review blocks signing and refresh preserves the listing", async ({ page, request }) => {
  await scenario(request, { quoteExpired: true });
  await prepare(page);
  await open(page, "/discounts");
  await page.getByRole("button", { name: "Buy lowest on Aggro" }).click();
  const drawer = page.getByTestId("tx-confirm-drawer");
  await expect(drawer.getByTestId("tx-confirm-error")).toContainText("expired fee quote");
  await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
  await scenario(request);
  const response = page.waitForRequest(row => row.url().endsWith("/loyalty/quote"));
  await drawer.getByRole("button", { name: "Refresh service fee and review again" }).click();
  expect((await response).postDataJSON().intent.build.listings[0].id).toBe("qa-holder-listing");
  await expect(drawer.getByTestId("tx-confirm")).toBeEnabled();
});

test("holder integration: first acquisition stays pending and confirmation recovers without signing again", async ({ page, request }) => {
  await scenario(request, { outcome: "pending" });
  await prepare(page, "buyer", "dark", 320);
  let confirmed = false;
  await page.route(/\/chain\/transactions\/[7]{64}$/, route => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ txHash: "7".repeat(64), confirmed }) }));
  await open(page, "/discounts");
  await page.getByRole("button", { name: "Buy lowest on Aggro" }).click();
  const drawer = page.getByTestId("tx-confirm-drawer");
  await drawer.getByTestId("tx-confirm").click();
  await expect(drawer.getByTestId("tx-confirm")).toHaveText("Check transaction status");
  await expect(page.getByText("Pending first acquisition", { exact: true })).toBeVisible();
  await expect(page.getByText("Applied", { exact: true })).toHaveCount(0);
  await drawer.getByRole("button", { name: "Retry previous signed transaction" }).click();
  await page.route("**/loyalty/quote", route => route.fulfill({ status: 409, contentType: "application/json", body: JSON.stringify({ error: "QA quote expired while pending" }) }));
  await page.evaluate(() => window.dispatchEvent(new Event("aggro-benefits-changed")));
  await expect(drawer.getByTestId("tx-confirm-error")).toContainText("QA quote expired while pending");
  confirmed = true;
  await drawer.getByTestId("tx-confirm").click();
  await expect(drawer).toBeHidden();
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(events.filter((row: { kind: string }) => row.kind === "fake-submit")).toHaveLength(1);
  expect(events.filter((row: { kind: string }) => row.kind === "fake-retry")).toHaveLength(1);
  await fits(page);
});
test("suspended history and API error never advertise earned discounts", async ({
  page,
  request,
}) => {
  await scenario(request, {
    health: "suspended",
    count: 300,
    holder: "eligible",
  });
  await prepare(page);
  await open(page, "/discounts");
  await expect(page.getByText(/Fee history is delayed/)).toBeVisible();
  await expect(page.getByRole("progressbar")).toHaveCount(0);
  await expect(page.getByText("Your rate", { exact: true })).toHaveCount(0);
  await scenario(request, { loyaltyError: true });
  await page.reload();
  await expect(
    page.locator('[role="alert"]:not(#__next-route-announcer__)'),
  ).toContainText("QA fee history unavailable");
  await expect(
    page.getByRole("button", { name: "Retry fee history" }),
  ).toBeVisible();
  await scenario(request);
  await page.getByRole("button", { name: "Retry fee history" }).click();
  await expect(page.getByRole("progressbar")).toBeVisible();
});
test("collection filters, tabs, activity and settings remain separate keyboard journeys", async ({
  page,
}) => {
  await prepare(page);
  await open(page, collection);
  await page.getByTestId("asset-filters-open").click();
  await expect(page.getByTestId("asset-filters-drawer")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("asset-filters-open")).toBeFocused();
  await page.getByRole("tab", { name: /offers/i }).click();
  await expect(page.getByRole("tab", { name: /offers/i })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(page.getByTestId("collection-settings-open")).toHaveCount(0);
  await fits(page);
});
test("collection settings and sync are offered to the owner wallet and open in a drawer", async ({
  page,
}) => {
  await prepare(page, "owner");
  await open(page, collection);
  const trigger = page.getByTestId("collection-settings-open");
  await expect(trigger).toBeVisible();
  await expect(page.getByTestId("collection-sync")).toBeVisible();
  const resync = (await page.getByRole("button", { name: "Re-sync collection", exact: true }).boundingBox())!;
  expect(resync.height).toBe(32);
  expect(resync.width).toBeGreaterThanOrEqual(32);
  await trigger.click();
  await expect(page.getByTestId("collection-settings-drawer")).toBeVisible();
  await expect(page.getByTestId("collection-settings")).toBeVisible();
  await expect(page.getByTestId("owner-gate")).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
  await fits(page);
});
test("catalog failure retries and distinguishes unavailable from recovered not-found", async ({
  page,
  request,
}) => {
  await scenario(request, { data: "error" });
  await prepare(page, "guest");
  await open(page, `/collections/cardano/${"e".repeat(56)}`);
  await expect(
    page.getByRole("button", { name: /try again|retry/i }).first(),
  ).toBeVisible();
  await scenario(request);
  await page
    .getByRole("button", { name: /try again|retry/i })
    .first()
    .click();
  await expect(
    page.getByRole("heading", { name: "Not found", exact: true }),
  ).toBeVisible();
});

test("ambient canvas is event driven and respects appearance, visibility and motion preferences", async ({
  page,
}) => {
  await prepare(page);
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await open(page, "/");
  const canvas = page.getByTestId("ambient-canvas");
  await expect(canvas).toHaveAttribute("data-motion", "interactive");
  await expect(canvas).toHaveAttribute("aria-hidden", "true");
  await expect(canvas).toHaveCSS("pointer-events", "none");
  await page.mouse.move(700, 400);
  await expect(canvas).toHaveAttribute("data-active", "true");
  await expect(canvas).toHaveAttribute("data-active", "false", {
    timeout: 3000,
  });
  await page.evaluate(() => {
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      value: "hidden",
    });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect(canvas).toHaveAttribute("data-motion", "static");
  await page.evaluate(() => {
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      value: "visible",
    });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect(canvas).toHaveAttribute("data-motion", "interactive");
  await page.emulateMedia({ reducedMotion: "reduce" });
  await expect(canvas).toHaveAttribute("data-motion", "static");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page
    .locator("header")
    .getByRole("button", { name: "Menu", exact: true })
    .click();
  await page.getByRole("button", { name: /Interactive ambience/i }).click();
  await expect(canvas).toHaveAttribute("data-motion", "static");
  await page.reload();
  await expect(canvas).toHaveAttribute("data-motion", "static");
});
for (const theme of ["light", "dark"] as const) {
  for (const width of [320, 768, 1440]) {
    test(`${theme} ${width}px: ambient text reels animate, settle and respect reduced motion`, async ({ page }) => {
      await prepare(page, "guest", theme, width);
      await page.clock.install();
      await page.emulateMedia({ reducedMotion: "no-preference" });
      const errors: string[] = [];
      page.on("pageerror", error => errors.push(error.message));
      await open(page, "/");
      const canvas = page.getByTestId("ambient-canvas");
      await expect(canvas).toHaveAttribute("data-motion", "interactive");
      await page.clock.pauseAt(await page.evaluate(() => Date.now()) + 100);
      let visiblyAnimated = false;
      // Sample early reel frames without wall-clock races. A sparse batch can
      // select fragments outside the clipped viewport, so allow another batch.
      for (let batch = 0; batch < 4 && !visiblyAnimated; batch++) {
        const revision = Number(await canvas.getAttribute("data-revision"));
        for (let step = 0; step < 18 && Number(await canvas.getAttribute("data-revision")) === revision; step++) {
          await page.clock.runFor(100);
        }
        expect(Number(await canvas.getAttribute("data-revision"))).toBeGreaterThan(revision);
        await page.clock.runFor(32);
        await expect(canvas).toHaveAttribute("data-reels", /^[1-6]$/);
        await expect(canvas).toHaveAttribute("data-active", "true");
        const first = await canvas.evaluate(node => (node as HTMLCanvasElement).toDataURL());
        await page.clock.runFor(100);
        visiblyAnimated = first !== await canvas.evaluate(node => (node as HTMLCanvasElement).toDataURL());
      }
      expect(visiblyAnimated, "reel frames should visibly change the canvas").toBe(true);
      await page.screenshot({ path: test.info().outputPath("ambient-reels.png") });
      await page.clock.runFor(800);
      await expect(canvas).toHaveAttribute("data-reels", "0");
      await expect(canvas).toHaveAttribute("data-active", "false");
      await fits(page);
      await page.emulateMedia({ reducedMotion: "reduce" });
      await expect(canvas).toHaveAttribute("data-reels", "0");
      await expect(canvas).toHaveAttribute("data-motion", "static");
      const still = await canvas.evaluate(node => (node as HTMLCanvasElement).toDataURL());
      const stoppedRevision = await canvas.getAttribute("data-revision");
      await page.clock.runFor(1800);
      expect(await canvas.evaluate(node => (node as HTMLCanvasElement).toDataURL()) === still).toBe(true);
      await expect(canvas).toHaveAttribute("data-revision", stoppedRevision!);
      expect(errors).toEqual([]);
    });
  }
}
test("mobile search autofocus and wallet keyboard menu retain focus and fit the screen", async ({
  page,
}) => {
  await prepare(page, "buyer", "light", 320);
  await open(page, "/");
  await page
    .getByRole("button", { name: /search/i })
    .first()
    .click();
  const input = page.getByRole("combobox");
  await expect(input).toBeFocused();
  await input.fill("Alpha");
  await expect(page.getByRole("option").first()).toBeVisible();
  await page.keyboard.press("Escape");
  const trigger = page.locator("header").getByTestId("wallet-button");
  await trigger.focus();
  await page.keyboard.press("ArrowDown");
  const menu = page.getByRole("menu", { name: "Wallet" });
  await expect(menu).toBeVisible();
  await expect(menu.getByRole("menuitem").first()).toBeFocused();
  await page.keyboard.press("End");
  await expect(menu.getByRole("menuitem").last()).toBeFocused();
  const box = await menu.boundingBox();
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(321);
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
  await fits(page);
});

test("buyer offer validates input and submits only the reviewed fake intent", async ({
  page,
  request,
}) => {
  await prepare(page);
  await open(page, asset);
  const form = page.getByTestId("offer-form");
  const amount = form.getByRole("textbox", { name: "Amount" });
  await controlGeometry(amount);
  await expect(form.getByRole("alert")).toHaveCount(0);
  await amount.fill("-1");
  await expect(amount).toHaveAttribute("aria-invalid", "true");
  await expect(
    form.getByRole("button", { name: "Offer", exact: true }),
  ).toBeDisabled();
  await amount.fill("50");
  await form.getByRole("button", { name: "Offer", exact: true }).click();
  const drawer = page.getByTestId("tx-confirm-drawer");
  await expect(drawer.getByTestId("fee-breakdown")).toBeVisible();
  await drawer.getByTestId("tx-confirm").click();
  await expect(drawer).toBeHidden();
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-submit"),
  ).toEqual([{ kind: "fake-submit", action: "offer" }]);
});
test("cart batches two Aggro listings with one authoritative service fee", async ({
  page,
  request,
}) => {
  await prepare(page);
  for (const hex of ["416c706861", "44656c7461"]) {
    await open(page, `/asset/cardano/${policy}${hex}`);
    await page
      .getByTestId("listing-actions")
      .getByTestId("add-to-cart")
      .click();
  }
  await page.locator("header").getByRole("button", { name: /^Cart/ }).click();
  const drawer = page.getByTestId("cart-drawer");
  await expect(drawer.getByTestId("fee-breakdown")).toContainText("25");
  await expect(drawer.getByTestId("cart-sign")).toBeEnabled();
  await drawer.getByTestId("cart-sign").click();
  await expect(drawer).toBeHidden();
  await page
    .locator("header")
    .getByRole("button", { name: "Cart", exact: true })
    .click();
  await expect(drawer.getByText(/Nothing here yet/)).toBeVisible();
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-submit"),
  ).toEqual([{ kind: "fake-submit", action: "buy" }]);
});
test("holder accepts and rejects offers with full review at mobile width", async ({
  page,
}) => {
  await prepare(page, "holder", "dark", 320);
  await open(page, asset);
  const row = page
    .getByTestId("asset-offer")
    .filter({ has: page.getByRole("button", { name: "Accept", exact: true }) })
    .first();
  await row.getByRole("button", { name: "Accept", exact: true }).click();
  await expect(page.getByTestId("confirm-asset-unit")).toContainText(unit);
  await expect(page.getByTestId("tx-confirm")).toBeEnabled();
  await page.keyboard.press("Escape");
  await row.getByRole("button", { name: "Reject", exact: true }).click();
  await expect(page.getByTestId("tx-confirm-drawer")).toContainText(
    "Confirm reject",
  );
  await page.keyboard.press("Escape");
  await fits(page);
});
test("operator operation variants expose required fields and reject invalid policies before any chain request", async ({
  page,
}) => {
  await prepare(page, "owner");
  await open(page, "/operator/registry");
  const operation = page.getByRole("combobox", { name: "Operation" });
  for (const action of ["publish", "update", "transfer", "claim"]) {
    await operation.selectOption(action);
    await expect(
      page.getByRole("textbox", { name: "Collection policy", exact: true }),
    ).toBeVisible();
    if (action === "publish" || action === "update")
      await expect(
        page.getByRole("textbox", {
          name: "Metadata hash (32 bytes)",
          exact: true,
        }),
      ).toBeVisible();
    else
      await expect(
        page.getByRole("textbox", {
          name: "New owner payment address",
          exact: true,
        }),
      ).toBeVisible();
  }
  await page
    .getByRole("textbox", { name: "Collection policy", exact: true })
    .fill("bad");
  await page
    .getByRole("textbox", { name: "New owner payment address", exact: true })
    .fill(owner);
  await page
    .getByRole("button", { name: "Build unsigned transaction" })
    .click();
  await expect(
    page.locator('[role="alert"]:not(#__next-route-announcer__)'),
  ).toContainText("28-byte collection policy");
});

for (const width of [639, 640, 641, 1023, 1024, 1025, 1279, 1280, 1281])
  test(`breakpoint boundary ${width}px retains controls and system theme`, async ({
    page,
  }) => {
    await prepare(page, "buyer", "system", width);
    await open(page, "/");
    await expect(page.locator("html")).toHaveClass(/light/);
    await fits(page);
    await expect(
      page.locator("header").getByTestId("wallet-button"),
    ).toBeVisible();
    await page.emulateMedia({ colorScheme: "dark" });
    await expect(page.locator("html")).toHaveClass(/dark/);
    await fits(page);
  });
test("short-screen appearance menu scrolls and restores its trigger", async ({
  page,
}) => {
  await prepare(page, "buyer", "light", 390);
  await page.setViewportSize({ width: 390, height: 480 });
  await open(page, "/");
  const trigger = page
    .locator("header")
    .getByRole("button", { name: "Menu", exact: true });
  await trigger.click();
  const appearance = page.getByRole("button", { name: /Interactive ambience/ });
  await appearance.scrollIntoViewIfNeeded();
  await expect(appearance).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
  await fits(page);
});
test("200 percent text sizing preserves navigation and asset review", async ({
  page,
}) => {
  await prepare(page, "buyer", "dark", 768);
  await open(page, asset);
  await page.addStyleTag({ content: "html{font-size:200% !important}" });
  await expect(
    page.getByRole("heading", { name: "Alpha", exact: true }),
  ).toBeVisible();
  await fits(page);
  await page
    .getByTestId("listing-actions")
    .getByRole("button", { name: "Buy", exact: true })
    .click();
  await expect(page.getByTestId("fee-breakdown")).toBeVisible();
  const drawer = page.getByTestId("tx-confirm-drawer");
  expect(
    await drawer.evaluate((node) => node.scrollWidth <= node.clientWidth + 1),
  ).toBe(true);
});
test("long on-chain labels wrap without losing the asset market at mobile width", async ({
  page,
  request,
}) => {
  await scenario(request, { longLabels: true });
  await prepare(page, "buyer", "light", 320);
  await open(page, asset);
  await expect(
    page.getByRole("heading", { name: /Alpha A long collectible title/ }),
  ).toBeVisible();
  await fits(page);
  const title = page.locator("main h1");
  expect(
    await title.evaluate((node) => node.scrollWidth <= node.clientWidth + 1),
  ).toBe(true);
  await expect(
    page
      .getByTestId("listing-actions")
      .getByRole("button", { name: "Buy", exact: true }),
  ).toBeVisible();
});
test("pending cart retains items and offers status and identical retry without a second wallet attempt", async ({
  page,
  request,
}) => {
  await scenario(request, { outcome: "pending" });
  await prepare(page);
  await open(page, asset);
  await page.getByTestId("listing-actions").getByTestId("add-to-cart").click();
  await page.locator("header").getByRole("button", { name: /^Cart/ }).click();
  const drawer = page.getByTestId("cart-drawer");
  await drawer.getByTestId("cart-sign").click();
  await expect(drawer.getByTestId("cart-pending")).toContainText(
    "do not sign a replacement",
  );
  await expect(drawer.getByTestId("listing-card")).toHaveCount(1);
  await drawer
    .getByRole("button", { name: "Check transaction status" })
    .click();
  await drawer
    .getByRole("button", { name: "Retry previous signed transaction" })
    .click();
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-submit"),
  ).toHaveLength(1);
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-retry"),
  ).toHaveLength(1);
  await expect(drawer).toBeVisible();
  await expect(
    page.getByTestId("toast").filter({ hasText: "QA transaction confirmed" }),
  ).toHaveCount(0);
});

test("favorites persist, recover from API errors and open full-cost review without signing", async ({
  page,
  request,
}) => {
  await prepare(page);
  await open(page, asset);
  await page.getByTestId("asset-favorite").click();
  await page.reload();
  await expect(page.getByTestId("asset-favorite")).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await open(page, "/favorites");
  const card = page.getByTestId("listing-card");
  await expect(card).toContainText("Alpha");
  await card.getByRole("button", { name: "Buy", exact: true }).click();
  await expect(
    page.getByTestId("tx-confirm-drawer").getByTestId("fee-breakdown"),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await scenario(request, { data: "error" });
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "Favorites are unavailable" }),
  ).toBeVisible();
  await scenario(request);
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(card).toContainText("Alpha");
  await open(page, asset);
  await page.getByTestId("asset-favorite").click();
  await open(page, "/favorites");
  await expect(
    page.getByRole("heading", { name: "No favorites yet" }),
  ).toBeVisible();
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-submit"),
  ).toHaveLength(0);
});

test("mobile Menu Activity handoff restores the persistent Menu trigger", async ({
  page,
}) => {
  await prepare(page, "buyer", "light", 320);
  await open(page, "/");
  const trigger = page
    .locator("header")
    .getByRole("button", { name: "Menu", exact: true });
  await trigger.click();
  await page
    .getByTestId("site-menu")
    .getByRole("button", { name: "Activity", exact: true })
    .click();
  const drawer = page.getByTestId("activity-drawer");
  await expect(drawer).toBeVisible();
  await expect(page.getByTestId("site-menu")).toBeHidden();
  await page.keyboard.press("Escape");
  await expect(drawer).toBeHidden();
  await expect(trigger).toBeFocused();
  await fits(page);
});

test("transaction recovery follows the active wallet without requesting another signature", async ({
  page,
  request,
}) => {
  await scenario(request, { outcome: "pending" });
  await prepare(page);
  const drawer = await reviewBuy(page);
  await drawer.getByTestId("tx-confirm").click();
  await expect(drawer.getByRole("status")).toContainText(
    "do not sign a replacement",
  );
  const records = () =>
    page.evaluate(() =>
      Object.keys(sessionStorage).filter(key => key.startsWith("aggro.pending.v1:")),
    );
  expect(await records()).toHaveLength(1);
  await page.evaluate(() => {
    localStorage.setItem("aggro_qa_role", "guest");
    window.dispatchEvent(new Event("aggro-qa-role"));
  });
  await expect(page.locator("html")).toHaveAttribute("data-qa-role", "guest");
  // A wallet change resets the review scope, so the drawer closes and shows
  // nothing of the previous wallet's recovery; its saved record stays.
  await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Check transaction status" }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Retry previous signed transaction" }),
  ).toHaveCount(0);
  expect(await records()).toHaveLength(1);
  await page.evaluate(() => {
    localStorage.setItem("aggro_qa_role", "buyer");
    window.dispatchEvent(new Event("aggro-qa-role"));
  });
  await expect(page.locator("html")).toHaveAttribute("data-qa-role", "buyer");
  await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
  // Reopening in the same wallet restores the saved recovery, never a fresh review.
  await page
    .getByTestId("listing-actions")
    .getByRole("button", { name: "Buy", exact: true })
    .click();
  const reopened = page.getByTestId("tx-confirm-drawer");
  await expect(
    reopened.getByRole("status").filter({ hasText: "do not sign a replacement" }),
  ).toBeVisible();
  await expect(reopened.getByTestId("tx-confirm")).toHaveText("Check transaction status");
  await expect(
    reopened.getByRole("button", { name: "Check transaction status" }),
  ).toBeVisible();
  await expect(
    reopened.getByRole("button", { name: "Retry previous signed transaction" }),
  ).toBeVisible();
  expect(await records()).toHaveLength(1);
  const events = await (await request.get(`${api}/__qa/events`)).json();
  expect(
    events.filter((row: { kind: string }) => row.kind === "fake-submit"),
  ).toHaveLength(1);
  await expect(
    page.getByTestId("toast").filter({ hasText: "QA transaction confirmed" }),
  ).toHaveCount(0);
});

test.describe("touchscreen navigation", () => {
  test.use({ hasTouch: true, isMobile: true });

  test("inline Copy utility expands to a 44px target on coarse pointers", async ({ page }) => {
    await prepare(page, "buyer", "light", 390);
    await open(page, collection);
    expect(await page.evaluate(() => matchMedia("(pointer: coarse)").matches)).toBe(true);
    const copy = page.getByRole("button", { name: "Copy policy ID", exact: true });
    await expect(copy).toBeVisible();
    const box = (await copy.boundingBox())!;
    expect(box.height).toBeGreaterThanOrEqual(44);
    expect(box.width).toBeGreaterThanOrEqual(44);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`390px ${theme} native taps preserve search, cart and appearance journeys`, async ({
      page,
      request,
    }) => {
      await prepare(page, "buyer", theme, 390);
      await open(page, "/");
      expect(
        await page.evaluate(() => navigator.maxTouchPoints),
      ).toBeGreaterThan(0);
      const header = page.locator("header");
      await header.getByRole("button", { name: "Search", exact: true }).tap();
      const search = page.getByTestId("site-search");
      const input = search.getByRole("combobox");
      await expect(input).toBeFocused();
      await input.fill("Alpha");
      await search.getByRole("option", { name: /^Alpha/ }).tap();
      await expect(page).toHaveURL(new RegExp(`${asset}$`));
      await expect(
        page.getByRole("heading", { name: "Alpha", exact: true }),
      ).toBeVisible();
      await expect(search).toBeHidden();

      const cartTrigger = header.getByRole("button", {
        name: "Cart",
        exact: true,
      });
      await cartTrigger.tap();
      const cart = page.getByTestId("cart-drawer");
      await expect(cart).toBeVisible();
      await expect(cart.getByText(/Nothing here yet/)).toBeVisible();
      await cart.getByRole("button", { name: "Close drawer", exact: true }).tap();
      await expect(cart).toBeHidden();
      await expect(cartTrigger).toBeFocused();

      const menuTrigger = header.getByRole("button", {
        name: "Menu",
        exact: true,
      });
      await menuTrigger.tap();
      const menu = page.getByTestId("site-menu");
      const ambience = menu.getByRole("button", {
        name: /Interactive ambience/,
      });
      const before = await ambience.getAttribute("aria-pressed");
      await ambience.tap();
      await expect(ambience).toHaveAttribute(
        "aria-pressed",
        before === "true" ? "false" : "true",
      );
      await expect(page.locator("html")).toHaveClass(new RegExp(theme));
      expect(
        await menu.evaluate((node) => node.scrollWidth <= node.clientWidth + 1),
      ).toBe(true);
      await menu.getByRole("button", { name: "Close drawer", exact: true }).tap();
      await expect(menu).toBeHidden();
      await expect(menuTrigger).toBeFocused();
      await fits(page);
      expect(
        await page.evaluate(() => document.body.scrollWidth <= innerWidth + 1),
      ).toBe(true);
      const events = await (await request.get(`${api}/__qa/events`)).json();
      expect(
        events.filter((row: { kind: string }) => row.kind === "fake-submit"),
      ).toHaveLength(0);
    });
  }
});

for (const theme of ["light", "dark"] as const) {
  test(`whole-store glass overlays: ${theme} retain paint, nested Escape and ordinary interaction`, async ({ page }) => {
    await prepare(page, "buyer", theme, 390);
    await open(page, "/");
    const header = page.locator("header");
    const menuTrigger = header.getByRole("button", { name: "Menu", exact: true });
    await menuTrigger.click();
    const menu = await drawerGlass(page, "site-menu", theme);
    for (const radio of await menu.getByRole("radio").all()) await controlGeometry(radio);
    await menu.getByRole("button", { name: "Activity", exact: true }).click();
    await drawerGlass(page, "activity-drawer", theme);
    await page.keyboard.press("Escape");
    await expect(menuTrigger).toBeFocused();
    const searchTrigger = header.getByRole("button", { name: "Search", exact: true });
    await searchTrigger.click();
    const search = await drawerGlass(page, "site-search", theme);
    await search.getByRole("combobox").fill("Alpha");
    await expect(search.getByRole("option").first()).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(searchTrigger).toBeFocused();
    const walletTrigger = header.getByTestId("wallet-button");
    await walletTrigger.click();
    await glass(page.getByTestId("wallet-menu"), theme, 12);
    await page.keyboard.press("Escape");
    await expect(walletTrigger).toBeFocused();
    await open(page, collection);
    const filtersTrigger = page.getByTestId("asset-filters-open");
    await filtersTrigger.click();
    const filters = await drawerGlass(page, "asset-filters-drawer", theme);
    const venue = filters.getByTestId("venue-filter");
    await venue.click();
    await glass(page.getByRole("listbox"), theme, 12);
    await page.keyboard.press("Escape");
    await expect(venue).toBeFocused();
    await expect(filters).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(filtersTrigger).toBeFocused();
    // A closed overlay must leave the page's normal pointer target usable.
    await filtersTrigger.hover();
    await expect(filtersTrigger).toHaveCSS("pointer-events", "auto");
    await filtersTrigger.click();
    await expect(filters).toBeVisible();
    await page.keyboard.press("Escape");
    await open(page, collection);
    // A connected wallet that does not own the collection is not offered its settings.
    await expect(page.getByTestId("collection-settings-open")).toHaveCount(0);
    const activityTrigger = page.getByTestId("collection-activity-open");
    await activityTrigger.click();
    const activity = await drawerGlass(page, "collection-activity-drawer", theme);
    await expect(activity.getByRole("heading", { name: /Aggro Heroes activity/ })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(activityTrigger).toBeFocused();
    await open(page, asset);
    await page.getByTestId("listing-actions").getByTestId("add-to-cart").click();
    const cartTrigger = header.getByRole("button", { name: /^Cart/ });
    await cartTrigger.click();
    await drawerGlass(page, "cart-drawer", theme);
    await page.keyboard.press("Escape");
    await expect(cartTrigger).toBeFocused();
    const buy = page.getByTestId("listing-actions").getByRole("button", { name: "Buy", exact: true });
    await buy.click();
    const tx = await drawerGlass(page, "tx-confirm-drawer", theme);
    await tx.getByTestId("tx-confirm").click();
    const toast = page.getByTestId("toast").filter({ hasText: "QA transaction confirmed" });
    await expect(toast).toBeVisible();
    // Tone tint deliberately mixes into the same transparent glass fill.
    await expect(toast).toHaveCSS("backdrop-filter", "blur(4px)");
    await expect(toast).toHaveCSS("opacity", "1");
    await expect(toast).toHaveCSS("border-radius", "20px");
    await fits(page);
    await page.screenshot({ path: test.info().outputPath(`overlay-toast-${theme}.png`), animations: "disabled" });
  });
}

for (const theme of ["light", "dark"] as const)
  test(`personal failure and disconnected states retain glass: ${theme}`, async ({ page, request }) => {
    await prepare(page, "buyer", theme, 320);
    await scenario(request, { loyaltyError: true });
    await open(page, "/discounts");
    await expect(page.getByRole("button", { name: "Retry fee history" })).toBeVisible();
    for (const panel of await page.locator("main .surface-panel, main .glass").all())
      if (await panel.isVisible()) await glass(panel, theme, 20);
    await fits(page);
    await page.screenshot({ path: test.info().outputPath(`discounts-failure-${theme}.png`), animations: "disabled" });
    await open(page, "/favorites");
    await page.evaluate(() => {
      localStorage.setItem("aggro_qa_role", "guest");
      window.dispatchEvent(new Event("aggro-qa-role"));
    });
    await expect(page.getByRole("heading", { name: "Connect to view favorites" })).toBeVisible();
    for (const panel of await page.locator("main .surface-panel, main .glass").all())
      if (await panel.isVisible()) await glass(panel, theme, 20);
    await fits(page);
  });

test.describe("ordinary pointer ambience recording", () => {
  for (const theme of ["light", "dark"] as const)
    test(`${theme} harmless panel interactions retain visible ambience`, async ({ page, request }) => {
      await prepare(page, "buyer", theme, 1210);
      await page.setViewportSize({ width: 1210, height: 866 });
      await page.emulateMedia({ reducedMotion: "no-preference" });
      async function moveAcross(panel: Locator) {
        const box = (await panel.boundingBox())!;
        await page.mouse.move(box.x + 30, box.y + Math.min(120, box.height / 2));
        await page.mouse.move(box.x + box.width - 30, box.y + Math.min(220, box.height / 2), { steps: 30 });
        await expect(page.getByTestId("ambient-canvas")).toHaveAttribute("data-motion", "interactive");
        await expect(page.getByTestId("ambient-canvas")).toHaveAttribute("data-active", "true");
      }
      await open(page, "/discounts");
      await expect(page.getByRole("progressbar")).toBeVisible();
      await moveAcross(page.locator("main .glass, main .surface-panel").first());
      await page.screenshot({ path: test.info().outputPath(`pointer-fees-${theme}.png`), animations: "disabled" });
      await open(page, `/wallet/cardano/${owner}`);
      await expect(page.getByTestId("wallet-asset").first()).toBeVisible();
      await moveAcross(page.getByTestId("wallet-asset").first());
      await page.getByRole("tab", { name: /unlisted/i }).click();
      await page.getByRole("tab", { name: /^listed/i }).click();
      await page.screenshot({ path: test.info().outputPath(`pointer-wallet-${theme}.png`), animations: "disabled" });
      await open(page, "/");
      const header = page.locator("header");
      for (const [trigger, id] of [
        [header.getByRole("button", { name: "Menu", exact: true }), "site-menu"],
        [header.getByTestId("activity-toggle"), "activity-drawer"],
        [header.getByRole("button", { name: /^Cart/ }), "cart-drawer"],
      ] as const) {
        await trigger.click();
        const panel = page.getByTestId(id);
        await expect(panel).toBeVisible();
        await moveAcross(panel);
        if (id === "site-menu") await panel.getByRole("radio", { name: theme === "light" ? "Light" : "Dark", exact: true }).click();

        await page.screenshot({ path: test.info().outputPath(`pointer-${id}-${theme}.png`), animations: "disabled" });
        await panel.getByRole("button", { name: "Close drawer", exact: true }).click();
        await expect(panel).toBeHidden();
        await expect(trigger).toBeFocused();
      }
      await fits(page);
      const events = await (await request.get(`${api}/__qa/events`)).json();
      expect(events.filter((row: { kind: string }) => row.kind === "fake-submit")).toEqual([]);
    });
});


for (const theme of ["light", "dark"] as const) for (const width of [320, 1440]) {
  test(`shared asset cards preserve owned inventory and favorites at ${width}px ${theme}`, async ({ page, request }, testInfo) => {
    const errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    await prepare(page, "owner", theme, width);
    await open(page, `/wallet/cardano/${owner}`);
    const owned = page.getByTestId("wallet-asset").filter({ hasText: "Alpha" });
    await revealRow(page, owned);
    await assetCard(owned);
    await expect(owned.getByRole("button", { name: "Buy", exact: true })).toHaveCount(0);
    await expect(owned.getByRole("link", { name: "Buy", exact: true })).toHaveCount(0);
    await expect(owned.getByRole("button", { name: "Unlist", exact: true })).toBeEnabled();
    const price = owned.getByRole("textbox");
    await price.fill("0");
    await expect(owned.getByRole("button", { name: "Update price", exact: true })).toBeDisabled();
    await price.fill("100");
    await owned.getByRole("button", { name: "Update price", exact: true }).click();
    await expect(page.getByTestId("tx-confirm-drawer")).toContainText("Confirm price");
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
    await owned.getByRole("button", { name: "Unlist", exact: true }).click();
    await expect(page.getByTestId("tx-confirm-drawer")).toContainText("Confirm unlist");
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
    await pageFits(page);
    await owned.screenshot({ path: testInfo.outputPath("owned-listed-card.png"), animations: "disabled" });

    // Role seeds run on every document navigation. Separate pages keep each
    // mocked session deterministic without overriding the installed harness.
    page = await page.context().newPage();
    page.on("pageerror", error => errors.push(error.message));
    await prepare(page, "holder", theme, width);
    await open(page, "/inventory");
    await page.getByRole("tab", { name: /^Unlisted / }).click();
    const held = page.getByTestId("wallet-asset").filter({ hasText: "Held" });
    await assetCard(held);
    await expect(held.getByTestId("wallet-asset-status")).toHaveText("Unlisted");
    const list = held.getByRole("button", { name: "List", exact: true });
    await expect(list).toBeDisabled();
    await held.getByRole("textbox").fill("42.123456");
    await expect(list).toBeEnabled();
    await list.click();
    await expect(page.getByTestId("tx-confirm-drawer")).toContainText("Confirm list");
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
    await pageFits(page);
    await held.screenshot({ path: testInfo.outputPath("owned-unlisted-card.png"), animations: "disabled" });

    page = await page.context().newPage();
    page.on("pageerror", error => errors.push(error.message));
    await prepare(page, "buyer", theme, width);
    await open(page, asset);
    await expect(page.locator('[data-asset-card="true"]')).toHaveCount(0);
    await page.getByTestId("asset-favorite").click();
    await expect(page.getByTestId("asset-favorite")).toHaveAttribute("aria-pressed", "true");
    await open(page, "/favorites");
    const favorite = page.getByTestId("favorites-grid").getByTestId("listing-card");
    await assetCard(favorite);
    await expect(favorite.getByRole("link", { name: "Alpha", exact: true })).toHaveAttribute("href", asset);
    await expect(favorite.getByRole("link", { name: "Aggro Heroes", exact: true })).toHaveAttribute("href", collection);
    await favorite.getByRole("button", { name: "Buy", exact: true }).click();
    await expect(page.getByTestId("tx-confirm-drawer").getByTestId("fee-breakdown")).toBeVisible();
    await expect(page.getByTestId("tx-confirm")).toBeEnabled();
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
    await pageFits(page);
    await favorite.screenshot({ path: testInfo.outputPath("favorite-card.png"), animations: "disabled" });
    await favorite.getByTestId("add-to-cart").click();
    await page.locator("header").getByRole("button", { name: /cart, 1 items/i }).click();
    await assetCard(page.getByTestId("cart-drawer").getByTestId("listing-card"));
    await expect(page.getByTestId("cart-sign")).toBeEnabled();
    await page.keyboard.press("Escape");
    await open(page, asset);
    await page.getByTestId("asset-favorite").click();
    await open(page, "/favorites");
    await expect(page.getByRole("heading", { name: "No favorites yet", exact: true })).toBeVisible();
    const events: { kind: string }[] = await (await request.get(`${api}/__qa/events`)).json();
    expect(events.filter(event => event.kind === "submit")).toEqual([]);
    expect(errors).toEqual([]);
  });
}
