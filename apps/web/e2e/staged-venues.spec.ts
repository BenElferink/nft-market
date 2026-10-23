import { expect, test, type Locator, type Page } from "@playwright/test";
import { VENUE_ADDRESSES, type Listing, type TxIntent } from "@aggro/types";
import { cardanoHexToBech32 } from "../../../packages/tx/src/address";

test.skip(process.env.NFT_MARKET_PRIVATE_STAGED_BROWSER_QA !== "true", "Requires the disposable staged-venues QA app; production wallets are never used.");
const apiURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_STAGED_API_PORT ?? 43240)}`;
const webURL = `http://127.0.0.1:${Number(process.env.PLAYWRIGHT_STAGED_WEB_PORT ?? 43241)}`;
const hash = "61a607895fc9b372926204acfdd01c4b44ba51a507de30f182ec928ad7823438";
const unit = "aa".repeat(28) + "41";
const owner = cardanoHexToBech32("01" + "11".repeat(28) + "77".repeat(28))!;
const storageKey = `aggro.staged-migration.v1:mainnet:${unit}`;
type Entry = { kind: string; step?: string; hash?: string; cbor?: string; intent?: TxIntent };
type Prepared = { intent: TxIntent; wallet: { changeAddress: string; addresses: string[] } };
type NodeState = { live: boolean; royalty: string; service: string; prepares: Prepared[]; quotes: Prepared[]; retries: unknown[]; refs: unknown[]; unexpected: string[]; errors: string[] };

async function prepare(page: Page, width: number): Promise<NodeState> {
  const state: NodeState = { live: false, royalty: "500", service: "5000000", prepares: [], quotes: [], retries: [], refs: [], unexpected: [], errors: [] };
  page.on("pageerror", error => state.errors.push(error.message));
  await page.setViewportSize({ width, height: 900 });
  await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
  await page.addInitScript(({ owner }) => {
    if (!sessionStorage.getItem("aggro.staged.qa.initialized")) {
      sessionStorage.setItem("aggro.staged.qa.wallet", JSON.stringify({ address: owner, networkId: 1 }));
      sessionStorage.setItem("aggro.staged.qa.results", JSON.stringify(["reject", "pending", "reject"]));
      sessionStorage.setItem("aggro.staged.qa.events", "[]");
      sessionStorage.setItem("aggro.staged.qa.initialized", "true");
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
      return answer(input.intent.build?.action === "list" ? { ...input.intent, build: { ...input.intent.build, items: input.intent.build.items.map(item => ({ ...item, maxRoyaltyBps: state.royalty })) } } : input.intent);
    }
    if (url.pathname === "/loyalty/quote") {
      const input = request.postDataJSON() as Prepared;
      state.quotes.push(input);
      return answer({ id: `mock-current-quote-${state.quotes.length}`, programId: "qa-program", network: "mainnet", releaseId: "qa-release", changeAddress: input.wallet.changeAddress, action: input.intent.build?.action ?? input.intent.kind, assetCount: 1, confirmedCount: state.service === "4000000" ? 100 : 0, tier: state.service === "4000000" ? 1 : 0, serviceLovelace: state.service, expiresAt: new Date(Date.now() + 300000).toISOString(), expiresAtSlot: "999999999", identityVerified: state.service === "4000000" });
    }
    if (url.pathname === "/chain/utxos") {
      state.refs.push(request.postDataJSON());
      return answer(state.live ? [{ txHash: hash, index: 0, address: owner, lovelace: "3000000", assets: [{ unit, quantity: "1" }] }] : []);
    }
    if (url.pathname.endsWith("/recovery")) return answer({ txHash: url.pathname.split("/").at(-2), expiredUnspent: false });
    if (url.pathname.startsWith("/chain/transactions/")) return answer({ txHash: url.pathname.split("/").at(-1), confirmed: false });
    if (url.pathname === "/transactions/submit") {
      const input = request.postDataJSON() as { bodyHash: string };
      state.retries.push(input);
      return answer({ txHash: input.bodyHash, pending: true });
    }
    state.unexpected.push(`${request.method()} ${url.pathname}`);
    return answer({ error: "Private browser QA refuses unrecognized API calls." }, 503);
  });
  return state;
}

async function open(page: Page) {
  await page.goto(webURL, { waitUntil: "domcontentloaded" });
  await expect(page.locator("html")).toHaveAttribute("data-staged-qa-ready", "true", { timeout: 45_000 });
  await expect(page.getByRole("heading", { name: "Staged recovery browser QA", exact: true })).toBeVisible();
}
const events = (page: Page) => page.evaluate(() => JSON.parse(sessionStorage.getItem("aggro.staged.qa.events") ?? "[]") as Entry[]);
const record = (page: Page) => page.evaluate(key => JSON.parse(sessionStorage.getItem(key) ?? "null"), storageKey);
async function flags(page: Page, values: Record<string, string>) {
  await page.evaluate(values => { for (const [key, value] of Object.entries(values)) sessionStorage.setItem(key, value); window.dispatchEvent(new Event("aggro-staged-qa-change")); }, values);
}
async function fits(page: Page, state: NodeState, surface?: Locator) {
  expect(state.errors).toEqual([]); expect(state.unexpected).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
  if (surface) {
    expect(await surface.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
    expect(await surface.evaluate(node => getComputedStyle(node).position)).toBe("fixed");
    const box = await surface.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.x).toBeGreaterThanOrEqual(-1);
    expect(box!.x + box!.width).toBeLessThanOrEqual(page.viewportSize()!.width + 1);
    expect(box!.height).toBeGreaterThanOrEqual(page.viewportSize()!.height - 1);
  }
}
async function focusWithin(page: Page, drawer: Locator) {
  expect(await drawer.evaluate(node => node.contains(document.activeElement))).toBe(true);
  await page.keyboard.press("Tab");
  expect(await drawer.evaluate(node => node.contains(document.activeElement))).toBe(true);
}

for (const width of [320, 639, 640, 1023, 1024, 1440]) {
  test(`separate recovery, durable retry and current Aggro review retain user intent at ${width}px`, async ({ page }, info) => {
    const state = await prepare(page, width); await open(page);
    const trigger = page.getByTestId("qa-eligible").getByRole("button", { name: "Migrate in two steps", exact: true });
    await expect(trigger).toBeEnabled();
    await expect(page.getByTestId("qa-disabled").getByTestId("staged-migration-control")).toHaveCount(0);
    await trigger.focus(); await page.keyboard.press("Enter");
    const progress = page.getByTestId("staged-migration-drawer");
    await expect(progress).toBeVisible(); await focusWithin(page, progress);
    await progress.getByLabel("New Aggro price (ADA)").fill("72.500001");
    await progress.getByLabel("New Aggro price (ADA)").focus(); await page.keyboard.press("Tab");
    await expect(progress.getByRole("button", { name: "Review recovery", exact: true })).toBeFocused();
    await page.keyboard.press("Enter");
    const review = page.getByTestId("tx-confirm-drawer"), confirm = page.getByTestId("tx-confirm");
    await expect(confirm).toBeEnabled(); await expect(confirm).toHaveText("Confirm recovery");
    expect(await events(page)).toEqual([]); expect(state.quotes).toEqual([]);
    await fits(page, state, review); await focusWithin(page, review);
    await confirm.click(); await expect(page.getByTestId("tx-confirm-error")).toContainText("Mock wallet rejected recovery signature");
    expect((await record(page)).recovery).toBeUndefined();
    await page.keyboard.press("Escape"); await expect(progress).toBeVisible();
    await progress.getByRole("button", { name: "Review recovery", exact: true }).click();
    await expect(confirm).toBeEnabled(); await confirm.click();
    await expect(review).toContainText("Mock signed recovery pending; ledger outcome is unknown.");
    const original = await page.evaluate(owner => JSON.parse(sessionStorage.getItem(`aggro.pending.v1:${owner}`) ?? "null"), owner);
    expect(original.hash).toBe(hash); expect(original.request.witnesses).toBe("00");
    expect((await record(page)).priceLovelace).toBe("72500001");
    await page.keyboard.press("Escape"); await expect(progress).toBeVisible();
    await expect(progress.getByRole("button", { name: "Review recovery", exact: true })).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("button", { name: "Resume Aggro migration", exact: true })).toBeFocused();
    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(page.locator("html")).toHaveAttribute("data-staged-qa-ready", "true", { timeout: 45_000 });
    await page.getByRole("button", { name: "Resume Aggro migration", exact: true }).click();
    await expect(progress).toContainText("another recovery will not be signed");
    await progress.getByRole("button", { name: "Retry saved signed transaction", exact: true }).click();
    await expect.poll(() => state.retries.length).toBe(1);
    expect(state.retries[0]).toEqual(original.request);
    expect((await events(page)).filter(row => row.kind === "fake-signature")).toHaveLength(1);
    expect((await events(page)).filter(row => row.kind === "mock-wallet-attempt")).toHaveLength(2);

    state.live = true;
    await progress.getByRole("button", { name: "Check recovery and wallet", exact: true }).click();
    await expect(progress.getByRole("alert")).toContainText("original recovered NFT output is missing");
    await expect(progress.getByRole("button", { name: "Review Aggro listing", exact: true })).toHaveCount(0);
    expect(state.quotes).toEqual([]);
    await flags(page, { "aggro.staged.qa.wallet-live": "true", "aggro.staged.qa.unlisted": "true" });
    await progress.getByRole("button", { name: "Check recovery and wallet", exact: true }).click();
    await expect(progress.getByRole("button", { name: "Review Aggro listing", exact: true })).toBeEnabled();
    await expect(progress).toContainText("exact returned output is confirmed and refreshed in your wallet");
    expect((await record(page)).recovered).toBe(true);
    expect(await page.evaluate(owner => sessionStorage.getItem(`aggro.pending.v1:${owner}`), owner)).toBeNull();
    expect(state.refs.every(value => JSON.stringify(value) === JSON.stringify({ refs: [{ txHash: hash, index: 0 }] }))).toBe(true);
    await expect(page.getByTestId("qa-eligible").getByLabel("List price")).toHaveCount(0);
    await progress.getByLabel("New Aggro price (ADA)").fill("83.125001");
    await progress.getByRole("button", { name: "Review Aggro listing", exact: true }).click();
    await expect(confirm).toBeEnabled(); await expect(confirm).toHaveText("Confirm Aggro listing");
    await expect(page.getByTestId("staged-list-terms")).toContainText(`${hash}#0`);
    await expect(page.getByTestId("staged-list-terms")).toContainText("Royalty ceiling: 5%");
    await expect(page.getByTestId("fee-breakdown")).toContainText("₳83.125001");
    await expect(page.getByTestId("tx-breakdown-total")).toContainText("₳5");
    expect(state.quotes).toHaveLength(1);
    expect(state.quotes[0]?.intent).toMatchObject({ kind: "list", venue: "aggro", build: { action: "list", items: [{ priceLovelace: "83125001", sourceUtxo: { txHash: hash, index: 0 }, maxRoyaltyBps: "500" }] } });
    expect((await events(page)).filter(row => row.kind === "mock-wallet-attempt")).toHaveLength(2);
    await fits(page, state, review); await focusWithin(page, review);
    await page.screenshot({ path: info.outputPath(`separate-list-review-${width}.png`), fullPage: true });
    await confirm.click(); await expect(page.getByTestId("tx-confirm-error")).toContainText("Mock wallet rejected listing signature");
    expect(await record(page)).toMatchObject({ recovered: true, complete: false, recovery: { hash } });
    expect((await record(page)).listing).toBeUndefined();
    await page.keyboard.press("Escape"); await expect(progress).toBeVisible();
    state.royalty = "750"; state.service = "4000000";
    await progress.getByRole("button", { name: "Review Aggro listing", exact: true }).click();
    await expect(confirm).toBeEnabled();
    await expect(page.getByTestId("staged-list-terms")).toContainText("Royalty ceiling: 7.5%");
    await expect(page.getByTestId("tx-breakdown-total")).toContainText("₳4");
    expect(state.quotes).toHaveLength(2);
    expect((await events(page)).filter(row => row.kind === "mock-wallet-attempt")).toHaveLength(3);
    expect((await events(page)).filter(row => row.kind === "fake-signature")).toHaveLength(1);
    await fits(page, state, review);
    await page.screenshot({ path: info.outputPath(`refreshed-list-review-${width}.png`), fullPage: true });
    await page.keyboard.press("Escape"); await expect(progress).toBeVisible();
    await progress.getByRole("button", { name: "Keep NFT in my wallet", exact: true }).click();
    await expect(progress).toHaveCount(0);
    expect(await record(page)).toBeNull();
    await expect(page.getByTestId("qa-eligible").getByLabel("List price")).toBeVisible();
    expect((await events(page)).filter(row => row.kind === "fake-signature")).toHaveLength(1);
    expect(state.retries).toHaveLength(1); await fits(page, state);
  });

  test(`native source requires an explicit positive Aggro ADA price after reload at ${width}px`, async ({ page }) => {
    const state = await prepare(page, width);
    const source: Listing = { id: "native-price-browser-source", venue: "flipr", chain: "cardano", marketProfile: "flipr-v2", marketAddress: VENUE_ADDRESSES["flipr-v2"], marketOwnerKey: "11".repeat(28), seller: owner, utxo: { txHash: "cc".repeat(32), index: 0 }, asset: { unit, policyId: unit.slice(0, 56), assetName: unit.slice(56), quantity: "1" }, name: "Native-priced source recovery", image: "", priceLovelace: "0", nativePrice: { policyId: "bb".repeat(28), assetName: "", quantity: "3", anyToken: false } };
    await page.addInitScript(({ source, key }) => {
      if (!sessionStorage.getItem(key)) sessionStorage.setItem(key, JSON.stringify({ version: 1, id: "native-price-browser-qa", revision: 0, network: "mainnet", source, priceLovelace: "", recovered: false, complete: false }));
    }, { source, key: storageKey });
    await open(page);
    await page.getByTestId("qa-eligible").getByRole("button", { name: "Resume Aggro migration", exact: true }).click();
    let progress = page.getByTestId("staged-migration-drawer");
    await expect(progress.getByLabel("New Aggro price (ADA)")).toHaveValue("");
    await expect(progress.getByRole("button", { name: "Review recovery", exact: true })).toBeDisabled();
    await page.reload();
    await page.getByTestId("qa-eligible").getByRole("button", { name: "Resume Aggro migration", exact: true }).click();
    progress = page.getByTestId("staged-migration-drawer");
    const price = progress.getByLabel("New Aggro price (ADA)"), review = progress.getByRole("button", { name: "Review recovery", exact: true });
    await expect(price).toHaveValue("");
    await price.fill("0"); await expect(review).toBeDisabled();
    await price.fill("19.500001"); await expect(review).toBeEnabled();
    await fits(page, state, progress); await review.click();
    await expect(page.getByTestId("tx-confirm")).toBeEnabled();
    await fits(page, state, page.getByTestId("tx-confirm-drawer"));
    expect((await record(page)).priceLovelace).toBe("19500001");
    expect(state.prepares.at(-1)?.intent.build).toMatchObject({ action: "unlist", listings: [{ marketProfile: "flipr-v2", priceLovelace: "0", nativePrice: source.nativePrice }] });
    expect(await events(page)).toEqual([]); expect(state.quotes).toEqual([]); expect(state.retries).toEqual([]);
  });

  test(`disabled venue, guest, shared-stake and wrong-network recovery stay disabled at ${width}px`, async ({ page }) => {
    const state = await prepare(page, width); await open(page);
    await expect(page.getByTestId("qa-eligible").getByRole("button", { name: "Migrate in two steps", exact: true })).toBeEnabled();
    await expect(page.getByTestId("qa-disabled").getByTestId("staged-migration-control")).toHaveCount(0);
    for (const wallet of [
      { address: null, networkId: 1 },
      { address: cardanoHexToBech32("01" + "22".repeat(28) + "77".repeat(28)), networkId: 1 },
      { address: cardanoHexToBech32("00" + "11".repeat(28) + "77".repeat(28)), networkId: 0 },
    ]) {
      await flags(page, { "aggro.staged.qa.wallet": JSON.stringify(wallet) });
      await expect(page.getByTestId("staged-migration-control")).toHaveCount(0);
      await expect(page.getByRole("button", { name: "Migrate to Aggro", exact: true })).toHaveCount(0);
      await fits(page, state);
    }
    expect(await events(page)).toEqual([]); expect(state.prepares).toEqual([]); expect(state.quotes).toEqual([]); expect(state.retries).toEqual([]);
  });
}
