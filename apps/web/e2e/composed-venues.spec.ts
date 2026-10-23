import { expect, test, type Locator, type Page } from "@playwright/test";
import type { Listing, Payout, TxIntent } from "@aggro/types";
import { cardanoHexToBech32 } from "../../../packages/tx/src/address";

test.skip(process.env.NFT_MARKET_PRIVATE_COMPOSITION_BROWSER_QA !== "true", "Requires the disposable composition QA app; real wallets are never used.");
const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_COMPOSITION_API_PORT ?? 43260)}`;
const owner = cardanoHexToBech32("01" + "11".repeat(28) + "77".repeat(28))!;
const testnetOwner = cardanoHexToBech32("00" + "11".repeat(28) + "77".repeat(28))!;
const hash = "66".repeat(32);
type Prepared = { intent: TxIntent; wallet: { changeAddress: string; addresses: string[] } };
type State = { confirmed: boolean; failTerms: boolean; royalty: string; prepares: Prepared[]; retries: unknown[]; unexpected: string[]; errors: string[] };

async function prepare(page: Page, width: number): Promise<State> {
  const state: State = { confirmed: false, failTerms: false, royalty: "0", prepares: [], retries: [], unexpected: [], errors: [] };
  page.on("pageerror", error => state.errors.push(error.message));
  page.on("console", message => { if (message.type() === "error" && !/Failed to load resource: the server responded with a status of 503/.test(message.text())) state.errors.push(message.text()); });
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
  await page.addInitScript(({ owner }) => {
    localStorage.setItem("aggro_theme", "dark");
    if (!sessionStorage.getItem("aggro.composition.qa.initialized")) {
      sessionStorage.setItem("aggro.composition.qa.wallet", JSON.stringify({ address: owner, networkId: 1 }));
      sessionStorage.setItem("aggro.composition.qa.results", JSON.stringify(["reject", "pending"]));
      sessionStorage.setItem("aggro.composition.qa.initialized", "true");
    }
  }, { owner });
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    return ["127.0.0.1", "localhost"].includes(url.hostname) || ["data:", "blob:"].includes(url.protocol) ? route.continue() : route.abort();
  });
  await page.route(`${apiURL}/**`, async route => {
    const request = route.request(), url = new URL(request.url());
    const headers = { "access-control-allow-origin": "*", "access-control-allow-methods": "GET,POST,OPTIONS", "access-control-allow-headers": "Content-Type,Accept" };
    const answer = (body: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", headers, body: JSON.stringify(body) });
    if (request.method() === "OPTIONS") return answer({});
    if (url.pathname === "/transactions/prepare") {
      const input = request.postDataJSON() as Prepared;
      state.prepares.push(input);
      if (state.failTerms) return answer({ error: "Private source terms unavailable" }, 503);
      const spec = input.intent.build;
      if (spec?.action === "buy") {
        const listings = spec.listings.map((source): Listing => {
          const venueFee = source.venue === "aggro" ? 0n : 1_000_000n;
          const seller = BigInt(source.priceLovelace) - BigInt(state.royalty) - venueFee;
          const payouts: Payout[] = [{ address: source.seller, label: "Seller", lovelace: seller.toString() }, ...(state.royalty !== "0" ? [{ address: source.seller, label: "Collection royalties", lovelace: state.royalty }] : []), ...(venueFee ? [{ address: source.seller, label: "Venue fee", lovelace: venueFee.toString() }] : []), { address: source.seller, label: "Source escrow returned to owner", lovelace: "3000000" }, { address: owner, label: "ADA with your NFT", lovelace: "2000000" }];
          return { ...source, marketTerms: { payouts, sellerLovelace: seller.toString(), royaltyLovelace: state.royalty, venueFeeLovelace: venueFee.toString(), depositLovelace: "3000000", escrowLovelace: "3000000", nftDepositLovelace: "2000000" } };
        });
        return answer({ ...input.intent, build: { ...spec, listings }, payouts: [...listings.flatMap(source => source.marketTerms!.payouts), { address: owner, label: "Aggro service fee", lovelace: listings.length > 1 ? "25000000" : "5000000" }] });
      }
      if (spec?.action === "accept-offer" && spec.listing) {
        const terms = { payouts: [], sellerLovelace: "32500000", royaltyLovelace: "0", venueFeeLovelace: "2500000", depositLovelace: "0", escrowLovelace: "38000000", nftDepositLovelace: "3000000" };
        return answer({ ...input.intent, build: { ...spec, offer: { ...spec.offer, marketTerms: terms }, listing: { ...spec.listing, marketTerms: { ...terms, sellerLovelace: "0", venueFeeLovelace: "0", escrowLovelace: "3000000", depositLovelace: "3000000", nftDepositLovelace: "0" } } }, payouts: [{ address: owner, label: "Seller", lovelace: "32500000", side: "credit" }, { address: owner, label: "Venue fee", lovelace: "2500000", side: "info" }, { address: owner, label: "ADA with the offeror's NFT", lovelace: "3000000", side: "info" }, { address: owner, label: "Source escrow returned to owner", lovelace: "3000000", side: "info" }] });
      }
      return answer({ error: "Private QA refuses an unexpected composition" }, 400);
    }
    if (url.pathname === "/loyalty/quote") {
      const input = request.postDataJSON() as Prepared;
      const count = input.intent.build?.action === "buy" ? input.intent.build.listings.length : 1;
      return answer({ id: "private-composition-quote", programId: "qa-program", network: "mainnet", releaseId: "qa-release", changeAddress: input.wallet.changeAddress, action: input.intent.build?.action ?? input.intent.kind, assetCount: count, confirmedCount: 0, tier: 0, serviceLovelace: count > 1 ? "25000000" : "5000000", expiresAt: new Date(Date.now() + 300000).toISOString(), expiresAtSlot: "999999999", identityVerified: false });
    }
    if (url.pathname.endsWith("/recovery")) return answer({ txHash: hash, expiredUnspent: false });
    if (url.pathname.startsWith("/chain/transactions/")) return answer({ txHash: hash, confirmed: state.confirmed });
    if (url.pathname === "/transactions/submit") { state.retries.push(request.postDataJSON()); return answer({ txHash: hash, pending: true }); }
    state.unexpected.push(`${request.method()} ${url.pathname}`);
    return answer({ error: "Private browser QA refuses unrecognized API calls" }, 503);
  });
  return state;
}

async function open(page: Page) {
  await page.goto("/", { waitUntil: "domcontentloaded" });
  await expect(page.locator("html")).toHaveAttribute("data-composition-qa-ready", "true", { timeout: 45_000 });
  await expect(page.getByRole("heading", { name: "Private composition browser QA", exact: true })).toBeVisible();
}
async function fits(page: Page, state: State, drawer: Locator) {
  expect(state.errors).toEqual([]); expect(state.unexpected).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
  expect(await drawer.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
  expect(await drawer.evaluate(node => node.contains(document.activeElement))).toBe(true);
  await page.keyboard.press("Tab");
  expect(await drawer.evaluate(node => node.contains(document.activeElement))).toBe(true);
}
const events = (page: Page) => page.evaluate(() => JSON.parse(sessionStorage.getItem("aggro.composition.qa.events") ?? "[]") as { kind: string; intent: TxIntent }[]);

for (const width of [320, 768, 1440]) {
  test(`explicit compatible subset, rejection, reload and identical retry at ${width}px`, async ({ page }, info) => {
    const state = await prepare(page, width); await open(page);
    await page.getByRole("button", { name: "Add QA purchase sources", exact: true }).click();
    await expect(page.getByTestId("toast")).toHaveCount(0, { timeout: 10_000 });
    const trigger = page.getByRole("button", { name: "Cart, 3 items", exact: true });
    await trigger.focus(); await page.keyboard.press("Enter");
    const drawer = page.getByTestId("cart-drawer"), confirm = page.getByTestId("cart-sign");
    await expect(confirm).toBeDisabled();
    await expect(drawer.getByRole("alert")).toContainText("separate transactions");
    expect(await events(page)).toEqual([]);
    await drawer.getByRole("checkbox", { name: "Select JPG V2 separate purchase" }).uncheck();
    await expect(confirm).toBeEnabled();
    await expect(drawer.getByTestId("order-review")).toHaveCount(2);
    await expect(drawer.getByTestId("tx-breakdown-total")).toContainText("₳49");
    await expect(drawer.getByText("Aggro service fee", { exact: true })).toHaveCount(1);
    await fits(page, state, drawer);
    await drawer.getByTestId("fee-breakdown").evaluate(node => node.scrollIntoView({ block: "start" }));
    await page.screenshot({ path: info.outputPath(`mixed-review-${width}.png`) });
    await confirm.click(); await expect(drawer.getByRole("alert")).toContainText("Mock wallet rejected");
    await expect(drawer.getByTestId("cart-source")).toHaveCount(3);
    await confirm.click(); await expect(drawer.getByTestId("cart-pending")).toContainText(hash);
    const original = await page.evaluate(owner => JSON.parse(sessionStorage.getItem(`aggro.pending.v1:${owner}`) ?? "null"), owner);
    expect(original.request.intent.build.listings).toHaveLength(2);
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(page.locator("html")).toHaveAttribute("data-composition-qa-ready", "true", { timeout: 45_000 });
    await page.getByRole("button", { name: "Cart, 3 items", exact: true }).click();
    await expect(drawer.getByTestId("cart-pending")).toBeVisible();
    await expect(drawer.getByTestId("order-review")).toHaveCount(2);
    await expect(drawer.getByRole("checkbox").first()).toBeDisabled();
    await fits(page, state, drawer);
    await drawer.getByTestId("cart-pending").evaluate(node => node.scrollIntoView({ block: "start" }));
    await page.screenshot({ path: info.outputPath(`pending-subset-${width}.png`) });
    await drawer.getByRole("button", { name: "Retry previous signed transaction", exact: true }).click();
    await expect.poll(() => state.retries.length).toBe(1);
    expect(state.retries[0]).toEqual(original.request);
    expect((await events(page)).filter(event => event.kind === "fake-signature")).toHaveLength(1);
    state.confirmed = true;
    await confirm.click();
    await expect(drawer.getByTestId("cart-source")).toHaveCount(1);
    await expect(drawer.getByTestId("cart-selection")).toContainText("0 of 1");
    expect((await events(page)).filter(event => event.kind === "mock-wallet-attempt")).toHaveLength(2);
    await fits(page, state, drawer);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("button", { name: "Cart, 1 items", exact: true })).toBeFocused();
  });

  test(`listed asset and collection offer reviews, outage and network gates at ${width}px`, async ({ page }, info) => {
    const state = await prepare(page, width); await open(page);
    await page.getByTestId("qa-asset").getByRole("button", { name: "Accept", exact: true }).click();
    const drawer = page.getByTestId("tx-confirm-drawer"), confirm = page.getByTestId("tx-confirm");
    await expect(confirm).toBeEnabled();
    await expect(drawer.getByTestId("order-review")).toHaveCount(2);
    await expect(drawer).toContainText("Sale proceeds₳32.5");
    await expect(drawer).toContainText("Original listing ADA returned₳3");
    await expect(drawer).not.toContainText("Aggro service fee");
    await fits(page, state, drawer);
    await confirm.click(); await expect(page.getByTestId("tx-confirm-error")).toContainText("Mock wallet rejected");
    await page.keyboard.press("Escape");
    const collection = page.getByTestId("qa-collection");
    await collection.getByRole("tab", { name: "Offers", exact: true }).click();
    const picker = collection.getByRole("combobox", { name: "NFT to sell" });
    await picker.selectOption(`ask:${"5".repeat(64)}#0`);
    await expect(collection.getByRole("button", { name: "Accept", exact: true })).toHaveCount(0);
    await expect(collection.getByTestId("offer-source-unavailable")).toContainText("new offer review");
    await collection.screenshot({ path: info.outputPath(`unavailable-offer-${width}.png`) });
    await picker.selectOption(`ask:${"4".repeat(64)}#0`);
    state.failTerms = true;
    await collection.getByRole("button", { name: "Accept", exact: true }).click();
    await expect(confirm).toBeDisabled();
    await expect(page.getByTestId("tx-confirm-error")).toContainText("Private source terms unavailable");
    state.failTerms = false;
    await drawer.getByRole("button", { name: "Refresh transaction and review again", exact: true }).click();
    await expect(confirm).toBeEnabled();
    await fits(page, state, drawer);
    await page.screenshot({ path: info.outputPath(`listed-offer-${width}.png`) });
    expect((await events(page)).filter(event => event.kind === "mock-wallet-attempt")).toHaveLength(1);
    await page.evaluate(address => { sessionStorage.setItem("aggro.composition.qa.wallet", JSON.stringify({ address, networkId: 0 })); window.dispatchEvent(new Event("aggro-composition-qa-change")); }, testnetOwner);
    await expect(confirm).toBeDisabled();
    await expect(page.getByTestId("tx-confirm-error")).toContainText(/network/i);
    expect((await events(page)).filter(event => event.kind === "mock-wallet-attempt")).toHaveLength(1);
    await fits(page, state, drawer);
  });
}
