import { expect, test, type Locator, type Page } from "@playwright/test";
import { cardanoHexToBech32 } from "../../../packages/tx/src/address";

const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_API_PORT ?? 43210)}`;
const webURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_PUBLIC_WEB_PORT ?? 43211)}`;
const runtimeErrors = new WeakMap<Page, string[]>();
const policy = "a".repeat(56);
const payment = "11".repeat(28), stake = "22".repeat(28);
const address = (paymentKey: string, stakeKey: string, network = 1) =>
  cardanoHexToBech32(`0${network}${paymentKey}${stakeKey}`)!;
const owner = address(payment, stake);
const buyer = address("77".repeat(28), "88".repeat(28));
const names = {
  stake: "Wayup stake owner", payment: "Wayup payment owner",
  missing: "Wayup missing owner", wrong: "Wayup wrong owner",
  tokenriot: "Token Riot payment owner",
  jpg: "JPG legacy owner recovery", genesis: "Genesis v3 owner recovery", flipr: "Flipr owner recovery",
  genesisV2: "Genesis v2 owner recovery", fliprV2: "Flipr v2 owner recovery",
};
const path = (name: string) => `/asset/cardano/${policy}${Buffer.from(name).toString("hex")}`;
type PreparedRequest = { intent: { kind: string; venue: string; build: { action: string; listing?: { marketOwnerKey?: string }; listings?: { marketOwnerKey?: string }[] } } };

test.beforeEach(async ({ request }) => {
  expect((await request.post(`${apiURL}/__fixture/failures`, { data: { paths: [] } })).ok()).toBe(true);
});

async function prepare(page: Page, width: number, wallet: string | null = owner, networkId: 0 | 1 = 1) {
  const errors: string[] = [];
  runtimeErrors.set(page, errors);
  page.on("pageerror", error => errors.push(error.message));
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
  await page.addInitScript(({ wallet, networkId }) => {
    localStorage.setItem("aggro_theme", "dark");
    localStorage.setItem("aggro_venue_qa_wallet", JSON.stringify({ address: wallet, networkId }));
  }, { wallet, networkId });
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    return ["127.0.0.1", "localhost"].includes(url.hostname) || ["data:", "blob:"].includes(url.protocol)
      ? route.continue() : route.abort();
  });
}

async function open(page: Page, name: string) {
  await page.goto(path(name), { waitUntil: "domcontentloaded" });
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 45_000 });
  await expect(page.locator("html")).toHaveAttribute("data-venue-qa-ready", "true");
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
}

async function fits(page: Page, surface?: Locator) {
  expect(runtimeErrors.get(page)).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
  if (surface) expect(await surface.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
}

async function controlFits(page: Page, button: Locator) {
  await expect(button).toBeVisible();
  const box = await button.boundingBox();
  expect(box).not.toBeNull();
  expect(box!.height).toBeGreaterThanOrEqual(40);
  expect(box!.x).toBeGreaterThanOrEqual(-1);
  expect(box!.x + box!.width).toBeLessThanOrEqual(page.viewportSize()!.width + 1);
}

async function noSubmission(page: Page) {
  expect(await page.evaluate(() => (window as unknown as { __venueQAAttempts: unknown[] }).__venueQAAttempts)).toEqual([]);
}

async function refuseTerms(page: Page) {
  const requests: PreparedRequest[] = [];
  await page.route("**/transactions/prepare", async route => {
    requests.push(route.request().postDataJSON() as PreparedRequest);
    await route.fulfill({ status: 503, contentType: "application/json", headers: { "access-control-allow-origin": "*" }, body: JSON.stringify({ error: "Private venue terms unavailable." }) });
  });
  return requests;
}

for (const width of [320, 768, 1440]) {
  test(`Wayup payment and stake owner recovery, keyboard, terms outage at ${width}px`, async ({ page }, info) => {
    const errors: string[] = [];
    page.on("pageerror", error => errors.push(error.message));
    await prepare(page, width);
    const requests = await refuseTerms(page);
    for (const [name, ownerKey] of [[names.stake, stake], [names.payment, payment]]) {
      await open(page, name);
      const actions = page.getByRole("main").getByTestId("listing-actions");
      const unlist = actions.getByRole("button", { name: "Unlist", exact: true });
      const migrate = actions.getByRole("button", { name: "Migrate to Aggro", exact: true });
      await expect(unlist).toBeEnabled();
      await expect(migrate).toBeEnabled();
      await expect(actions.getByRole("button", { name: "Buy", exact: true })).toHaveCount(0);
      await expect(page.getByTestId("offer-form")).toHaveCount(0);
      await controlFits(page, unlist);
      await controlFits(page, migrate);
      await unlist.focus();
      await page.keyboard.press("Tab");
      await expect(migrate).toBeFocused();
      await page.keyboard.press("Enter");
      const drawer = page.getByTestId("tx-confirm-drawer");
      await expect(drawer).toBeVisible();
      await expect(drawer.getByRole("heading", { name: "Confirm migrate", exact: true })).toBeVisible();
      await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private venue terms unavailable.");
      await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
      expect(requests.at(-1)?.intent).toMatchObject({ venue: "wayup", build: { action: "migrate", listing: { marketOwnerKey: ownerKey } } });
      await fits(page, drawer);
      if (name === names.stake) await page.screenshot({ path: info.outputPath(`wayup-stake-outage-${width}.png`), fullPage: true });
      await page.keyboard.press("Escape");
      await expect(drawer).not.toBeVisible();
      await expect(migrate).toBeFocused();
      await unlist.focus();
      await page.keyboard.press("Enter");
      await expect(drawer.getByRole("heading", { name: "Confirm unlist", exact: true })).toBeVisible();
      await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private venue terms unavailable.");
      await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
      expect(requests.at(-1)?.intent).toMatchObject({ venue: "wayup", build: { action: "unlist", listings: [{ marketOwnerKey: ownerKey }] } });
      await noSubmission(page);
      await page.keyboard.press("Escape");
      await fits(page);
    }
    expect(errors).toEqual([]);
  });

  test(`missing and wrong Wayup owner keys never expose recovery or self-buy at ${width}px`, async ({ page }) => {
    await prepare(page, width);
    for (const name of [names.missing, names.wrong]) {
      await open(page, name);
      const actions = page.getByRole("main").getByTestId("listing-actions");
      await expect(actions.getByRole("button", { name: "Unlist", exact: true })).toHaveCount(0);
      await expect(actions.getByRole("button", { name: "Migrate to Aggro", exact: true })).toHaveCount(0);
      await expect(actions.getByRole("button", { name: "Buy", exact: true })).toBeDisabled();
      await expect(actions.getByTestId("add-to-cart")).toBeDisabled();
      await expect(page.getByTestId("offer-form")).toHaveCount(0);
      await fits(page);
      await noSubmission(page);
    }
  });

  test(`Token Riot payment owner has recovery without atomic migration at ${width}px`, async ({ page }, info) => {
    await prepare(page, width);
    const requests = await refuseTerms(page);
    await open(page, names.tokenriot);
    const actions = page.getByRole("main").getByTestId("listing-actions");
    const unlist = actions.getByRole("button", { name: "Unlist", exact: true });
    await expect(unlist).toBeEnabled();
    await expect(actions.getByRole("button", { name: "Migrate to Aggro", exact: true })).toHaveCount(0);
    await expect(actions.getByRole("button", { name: "Buy", exact: true })).toHaveCount(0);
    await controlFits(page, unlist);
    await unlist.focus();
    await page.keyboard.press("Enter");
    await expect(page.getByTestId("tx-confirm-error")).toContainText("Private venue terms unavailable.");
    await expect(page.getByTestId("tx-confirm")).toBeDisabled();
    expect(requests.at(-1)?.intent).toMatchObject({ venue: "tokenriot", build: { action: "unlist" } });
    await fits(page, page.getByTestId("tx-confirm-drawer"));
    await page.keyboard.press("Escape");
    await expect(unlist).toBeFocused();
    await page.screenshot({ path: info.outputPath(`tokenriot-owner-${width}.png`), fullPage: true });
    await noSubmission(page);
  });

  test(`Token Riot shared stake alone cannot recover or self-buy at ${width}px`, async ({ page }) => {
    await prepare(page, width, address("33".repeat(28), "66".repeat(28)));
    await open(page, names.tokenriot);
    const actions = page.getByRole("main").getByTestId("listing-actions");
    await expect(actions.getByRole("button", { name: "Unlist", exact: true })).toHaveCount(0);
    await expect(actions.getByRole("button", { name: "Migrate to Aggro", exact: true })).toHaveCount(0);
    await expect(actions.getByRole("button", { name: "Buy", exact: true })).toBeDisabled();
    await expect(actions.getByTestId("add-to-cart")).toBeDisabled();
    await fits(page);
    await noSubmission(page);
  });

  test(`legacy owners retain Unlist and self-buy and atomic migration remain gated at ${width}px`, async ({ page }, info) => {
    await prepare(page, width);
    await refuseTerms(page);
    for (const name of [names.jpg, names.genesis, names.genesisV2, names.flipr, names.fliprV2]) {
      await open(page, name);
      const actions = page.getByRole("main").getByTestId("listing-actions");
      const unlist = actions.getByRole("button", { name: "Unlist", exact: true });
      await expect(unlist).toBeEnabled();
      await expect(actions.getByRole("button", { name: "Migrate to Aggro", exact: true })).toHaveCount(0);
      await expect(actions.getByRole("button", { name: "Buy", exact: true })).toHaveCount(0);
      await expect(page.getByRole("button", { name: "Migrate in two steps", exact: true })).toBeEnabled();
      await controlFits(page, unlist);
      await unlist.focus();
      await page.keyboard.press("Enter");
      await expect(page.getByTestId("tx-confirm-error")).toContainText("Private venue terms unavailable.");
      await expect(page.getByTestId("tx-confirm")).toBeDisabled();
      await fits(page, page.getByTestId("tx-confirm-drawer"));
      await page.keyboard.press("Escape");
      await noSubmission(page);
    }
    await page.screenshot({ path: info.outputPath(`legacy-recovery-${width}.png`), fullPage: true });
  });

  test(`guest and wrong-network sessions cannot recover foreign orders at ${width}px`, async ({ browser }) => {
    for (const wallet of [null, address(payment, stake, 0)]) {
      const page = await browser.newPage({ baseURL: webURL });
      await prepare(page, width, wallet, wallet ? 0 : 1);
      const requests = await refuseTerms(page);
      for (const name of [names.stake, names.tokenriot, names.jpg, names.genesisV2, names.flipr, names.fliprV2]) {
        await open(page, name);
        const actions = page.getByRole("main").getByTestId("listing-actions");
        await expect(actions.getByRole("button", { name: "Unlist", exact: true })).toHaveCount(0);
        await expect(actions.getByRole("button", { name: "Migrate to Aggro", exact: true })).toHaveCount(0);
        const buy = actions.getByRole("button", { name: "Buy", exact: true });
        if (wallet) {
          await expect(buy).toBeDisabled();
          await expect(actions.getByTestId("add-to-cart")).toBeDisabled();
        } else {
          await expect(buy).toBeEnabled();
          await buy.click();
          await expect(page.getByTestId("tx-confirm-drawer")).toContainText("Connect your wallet to load current transaction terms.");
          await page.keyboard.press("Escape");
        }
        await fits(page);
        await noSubmission(page);
      }
      expect(requests).toEqual([]);
      await page.close();
    }
  });

  test(`foreign buys use live terms and new offers remain on Aggro at ${width}px`, async ({ page }) => {
    await prepare(page, width, buyer);
    const terms = await refuseTerms(page);
    const quotes: PreparedRequest[] = [];
    await page.route("**/loyalty/quote", async route => {
      quotes.push(route.request().postDataJSON() as PreparedRequest);
      await route.fulfill({ status: 503, contentType: "application/json", headers: { "access-control-allow-origin": "*" }, body: JSON.stringify({ error: "Private fee quote unavailable." }) });
    });
    for (const name of [names.stake, names.tokenriot, names.jpg, names.genesis, names.genesisV2, names.flipr, names.fliprV2]) {
      await open(page, name);
      const buy = page.getByRole("main").getByTestId("listing-actions").getByRole("button", { name: "Buy", exact: true });
      await expect(buy).toBeEnabled();
      await buy.click();
      await expect(page.getByTestId("tx-confirm-error")).toContainText("Private venue terms unavailable.");
      await expect(page.getByTestId("tx-confirm")).toBeDisabled();
      const expectedVenue = name === names.stake ? "wayup" : name === names.tokenriot ? "tokenriot" : name === names.jpg ? "jpg-v2" : name === names.flipr || name === names.fliprV2 ? "flipr" : "genesishouse";
      expect(terms.at(-1)?.intent.venue).toBe(expectedVenue);
      await page.keyboard.press("Escape");
      const form = page.getByTestId("offer-form");
      const amount = form.getByRole("textbox", { name: "Amount", exact: true });
      await amount.fill("10");
      await amount.focus();
      await page.keyboard.press("Tab");
      await expect(form.getByRole("button", { name: "Offer", exact: true })).toBeFocused();
      await page.keyboard.press("Enter");
      await expect(page.getByTestId("tx-confirm-error")).toContainText("Private fee quote unavailable.");
      await expect(page.getByTestId("tx-confirm")).toBeDisabled();
      expect(quotes.at(-1)?.intent).toMatchObject({ venue: "aggro", build: { action: "offer" } });
      await fits(page, page.getByTestId("tx-confirm-drawer"));
      await noSubmission(page);
      await page.keyboard.press("Escape");
    }
    expect(terms).toHaveLength(7);
    expect(quotes).toHaveLength(7);
  });
}
