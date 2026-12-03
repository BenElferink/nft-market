import { expect, test, type Page, type APIRequestContext } from "@playwright/test";
import { cardanoHexToBech32 } from "@aggro/tx/address";
const api = `http://127.0.0.1:${process.env.READONLY_QA_API_PORT ?? 45130}`;
const policy = "8804474d85430846883b804375b26b17c563df2338ea9b46652c3164";
const address = cardanoHexToBech32("01" + "12".repeat(28) + "34".repeat(28))!;
async function scenario(request: APIRequestContext, mode: string) {
  expect((await request.post(`${api}/__fixture/readonly`, { data: { mode } })).ok()).toBe(true);
}
async function role(page: Page, value: string) {
  await page.evaluate(value => { localStorage.setItem("aggro_readonly_role", value); window.dispatchEvent(new Event("aggro-readonly-role")); }, value);
}
async function open(page: Page, value = "stake") {
  await page.addInitScript(value => localStorage.setItem("aggro_readonly_role", value), value);
  await page.goto("/discounts");
  await expect(page.getByTestId("trading-status")).toContainText("trading is unavailable");
}
test.beforeEach(async ({ request }) => { await scenario(request, "base"); });
test.afterEach(async ({ request }) => {
  const evidence = await (await request.get(`${api}/__fixture/readonly`)).json();
  expect(evidence.syntheticSession).toBe(true);
  expect(evidence.cryptographicLoginVerified).toBe(false);
  expect(evidence.blockedPaths ?? []).toEqual([]);
  expect(evidence.blocked).toBe(0);
});

/** The guest ladder: first row is the base rate, with no personalized progress or holder discount. */
async function expectGuestLadder(page: Page) {
  const table = page.getByRole("table", { name: "Aggro service fee tiers" });
  const first = table.getByRole("row").nth(1);
  await expect(first).toContainText("0–99");
  await expect(first.getByRole("cell").nth(0)).toHaveText(/^5\s*ADA$/);
  await expect(first.getByRole("cell").nth(1)).toHaveText(/^25\s*ADA$/);
  await expect(page.getByRole("progressbar")).toHaveCount(0);
  await expect(page.getByText("Your rate")).toHaveCount(0);
  await expect(page.getByTestId("holder-benefits")).toHaveCount(0);
  await expect(table.locator("s")).toHaveCount(0);
}

test("guest makes no personal request; keyboard connect exposes only synthetic base reads", async ({ page, request }) => {
  await open(page, "guest");
  await expectGuestLadder(page);
  expect((await (await request.get(`${api}/__fixture/readonly`)).json()).reads).toEqual([]);
  const connect = page.getByRole("button", { name: "Connect to see your fees" });
  await connect.focus(); await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { name: "Your Aggro fees" })).toBeVisible();
  await expect(page.getByRole("table", { name: "Aggro service fee tiers" })).toBeVisible();
  await expect(page.getByText("This wallet does not support identity proofs. Trading remains available at base fees.")).toBeVisible();
  const reads = (await (await request.get(`${api}/__fixture/readonly`)).json()).reads;
  expect(reads.length).toBeGreaterThan(0);
  expect(reads.every((r: { address: string; sessionTokenPresent: boolean }) => r.address === address && !r.sessionTokenPresent)).toBe(true);
  await expect(page.getByRole("button", { name: "Buy lowest on Aggro" })).toBeDisabled();
});

for (const width of [320, 768, 1440]) for (const theme of ["light", "dark"] as const) {
  test(`${width}px ${theme}: synthetic holder fee reads preserve inactive controls`, async ({ page, request }, info) => {
    await scenario(request, "holder");
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme: theme, reducedMotion: "reduce" });
    const errors: string[] = []; page.on("pageerror", error => errors.push(error.message));
    await open(page);
    await expect(page.getByTestId("holder-benefits").getByText("Applied", { exact: true })).toBeVisible();
    await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "99");
    await expect(page.getByLabel("Original 5 ADA, holder discount 1 ADA, final 4 ADA", { exact: true })).toBeVisible();
    await expect(page.getByLabel("Original 25 ADA, holder discount 5 ADA, final 20 ADA", { exact: true })).toBeVisible();
    await expect(page.getByRole("row").filter({ hasText: "100–199" })).toContainText("3 ADA");
    await expect(page.getByRole("row").filter({ hasText: "100–199" })).toContainText("15 ADA");
    await expect(page.getByRole("button", { name: "Buy lowest on Aggro" })).toBeDisabled();
    await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);
    const view = page.getByRole("link", { name: "View collection", exact: true });
    await expect(view).toHaveAttribute("href", `/collections/cardano/${policy}`);
    await view.focus(); await expect(view).toBeFocused();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
    await page.screenshot({ path: info.outputPath("readonly-holder.png"), fullPage: true });
    const config = await (await request.get(`${api}/config`)).json();
    expect(config.tradingAvailable).toBe(false); expect(config.release).toBeNull();
    expect(errors).toEqual([]);
  });
}

test("payment-only, network and wallet switches never inherit another identity's savings", async ({ page, request }) => {
  await scenario(request, "holder"); await open(page, "payment");
  await expect(page.getByText("Stake identity required", { exact: true })).toBeVisible();
  await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "99");
  await expect(page.getByLabel(/holder discount/)).toHaveCount(0);
  await role(page, "stake");
  await expect(page.getByTestId("holder-benefits").getByText("Applied", { exact: true })).toBeVisible();
  await role(page, "other");
  await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "0");
  await expect(page.getByTestId("holder-benefits").getByText("Applied", { exact: true })).toHaveCount(0);
  await role(page, "wrong-network");
  await expect(page.getByTestId("discounts-desk").getByRole("alert")).toContainText(/network/i);
  await expect(page.getByRole("progressbar")).toHaveCount(0);
  const before = (await (await request.get(`${api}/__fixture/readonly`)).json()).reads.length;
  await role(page, "guest");
  await expect(page.getByRole("button", { name: "Connect to see your fees" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Your Aggro fees" })).toHaveCount(0);
  await expectGuestLadder(page);
  expect((await (await request.get(`${api}/__fixture/readonly`)).json()).reads).toHaveLength(before);
});

test("loading, sanitized outage and invalid synthetic session hide stale prices and recover", async ({ page, request }) => {
  await scenario(request, "delayed"); await open(page);
  await expect(page.getByTestId("fee-summary-loading")).toBeVisible();
  await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "99");
  await scenario(request, "unavailable");
  await page.evaluate(() => window.dispatchEvent(new Event("aggro-benefits-changed")));
  await expect(page.getByTestId("discounts-desk").getByRole("alert")).toContainText("Fee authorization is unavailable");
  await expect(page.getByText(/PRIVATE_FIXTURE_CANARY/)).toHaveCount(0);
  await expect(page.getByRole("progressbar")).toHaveCount(0);
  await expect(page.getByTestId("holder-benefits").getByText("Applied", { exact: true })).toHaveCount(0);
  await scenario(request, "invalid");
  await page.getByRole("button", { name: "Retry fee history" }).click();
  await expect(page.getByTestId("discounts-desk").getByRole("alert")).toContainText("Synthetic session expired");
  await scenario(request, "holder");
  const retry = page.getByRole("button", { name: "Retry fee history" });
  await retry.focus(); await page.keyboard.press("Enter");
  await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "99");
});

test("late response cannot repopulate a disconnected wallet; suspended accounting is not zero", async ({ page, request }) => {
  await scenario(request, "delayed"); await open(page);
  await expect(page.getByTestId("fee-summary-loading")).toBeVisible();
  await role(page, "guest");
  await expect(page.getByRole("button", { name: "Connect to see your fees" })).toBeVisible();
  // Drain the old request through its bounded fixture delay before reconnecting.
  await expect.poll(async () => (await (await request.get(`${api}/__fixture/readonly`)).json()).active).toBe(0);
  await expect(page.getByRole("heading", { name: "Your Aggro fees" })).toHaveCount(0);
  await expectGuestLadder(page);
  await scenario(request, "suspended"); await role(page, "stake");
  await expect(page.getByText("Fee history is delayed or temporarily unavailable. Your earned progress is preserved.")).toBeVisible();
  await expect(page.getByRole("progressbar")).toHaveCount(0);
  await expect(page.getByTestId("holder-benefits").getByText("Unavailable", { exact: true })).toBeVisible();
});
