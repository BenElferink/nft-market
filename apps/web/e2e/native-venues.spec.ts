import { expect, test } from "@playwright/test";
import type { TxIntent } from "@aggro/types";
import captured from "./fixtures/public-catalog.json";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { Address, Assets, CBOR, TransactionHash, TransactionInput, TxOut } from "../../../packages/tx/node_modules/@evolution-sdk/evolution";
// Encode genuine CIP-30 rows in the test process. The browser still exercises
// the application's real decoding and exact raw-quantity funding checks.
function nativeWalletFixture() {
    let assets = Assets.fromLovelace(1000000000n);
    for (const [unit, quantity] of [[policy, 9007199254740993n], [policy + "4142", 9007199254740993n], ["ff".repeat(28), 1n]] as const)
        assets = Assets.merge(assets, Assets.fromHexStrings(unit.slice(0, 56), unit.slice(56), quantity, 0n));
    const ref = new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex("88".repeat(32)), index: 0n });
    const output = new TxOut.TransactionOutput({ address: Address.fromBech32(buyer), assets });
    return { address: buyer, networkId: 1, heldUnits: [policy, policy + "4142", "ff".repeat(28)], utxos: [CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(ref)), CBOR.fromCBORHex(TxOut.toCBORHex(output))])] };
}
const policy = "ee".repeat(28);
const buyer = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet");
const alpha = captured.catalog.listings.find(row => row.name === "Alpha")!;
const bravo = captured.catalog.listings.find(row => row.name === "Bravo")!;
const charlie = captured.catalog.listings.find(row => row.name === "Charlie")!;
for (const width of [320, 639, 640, 1023, 1024, 1440])
    test(`native consideration and owner recovery remain explicit at ${width}px`, async ({ page }) => {
        const errors: string[] = [];
        page.on("pageerror", error => errors.push(error.message));
        await page.setViewportSize({ width, height: 1000 });
        await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
        await page.addInitScript(fixture => localStorage.setItem("aggro_venue_qa_wallet", JSON.stringify(fixture)), nativeWalletFixture());
        await page.route("**/transactions/prepare", route => route.fulfill({ status: 503, contentType: "application/json", headers: { "access-control-allow-origin": "*" }, body: JSON.stringify({ error: "Private QA terms unavailable" }) }));
        await page.route("https://va.vercel-scripts.com/**", route => route.abort());
        const fits = async () => {
            expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
            expect(errors).toEqual([]);
        };
        await page.goto(`/asset/cardano/${alpha.asset.unit}`, { waitUntil: "domcontentloaded" });
        await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 45000 });
        await expect(page.locator("html")).toHaveAttribute("data-venue-qa-ready", "true");
        await expect(page.getByTestId("asset-ask")).toContainText("9007199254740993 raw units of a token you choose");
        const select = page.getByRole("combobox", { name: "Payment token" });
        await expect(select).toHaveValue("");
        const actions = page.getByTestId("listing-actions");
        await expect(actions.getByRole("button", { name: "Buy", exact: true })).toBeDisabled();
        await expect(select).toBeDisabled();
        await actions.getByRole("button", { name: "Refresh wallet quantities" }).click();
        await expect(select.locator("option")).toHaveCount(3);
        await select.focus();
        await select.selectOption(policy);
        await expect(select).toHaveValue(policy);
        await fits();
        await page.keyboard.press("Tab");
        await expect(actions.getByRole("button", { name: "Buy", exact: true })).toBeFocused();
        await page.keyboard.press("Enter");
        const drawer = page.getByTestId("tx-confirm-drawer");
        await expect(drawer).toBeVisible();
        await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");
        await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
        await page.keyboard.press("Escape");
        await expect(drawer).toHaveCount(0);
        expect(await page.evaluate(() => (window as unknown as {
            __venueQAAttempts: unknown[];
        }).__venueQAAttempts)).toEqual([]);
    });
// Each document gets a fresh browser context. Every case must hydrate and
// exercise the real page before checking its responsive presentation.
for (const width of [320, 639, 640, 1023, 1024, 1440])
    test(`mixed native consideration remains explicit at ${width}px`, async ({ page }, info) => {
        const errors: string[] = [];
        page.on("pageerror", error => errors.push(error.message));
        await page.setViewportSize({ width, height: 1000 });
        await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
        await page.addInitScript(address => localStorage.setItem("aggro_venue_qa_wallet", JSON.stringify({ address, networkId: 1 })), buyer);
        await page.route("https://va.vercel-scripts.com/**", route => route.abort());
        await page.goto(`/asset/cardano/${bravo.asset.unit}`, { waitUntil: "domcontentloaded" });
        await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 45000 });
        await expect(page.locator("html")).toHaveAttribute("data-venue-qa-ready", "true");
        await expect(page.getByTestId("asset-ask")).toContainText("500 raw units");
        await expect(page.getByTestId("asset-ask")).toContainText("17 raw units of AB");
        await expect(page.getByTestId("asset-ask")).toContainText("₳3 ADA consideration");
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
        expect(errors).toEqual([]);
        if (width === 320 || width === 1440)
            await page.screenshot({ path: info.outputPath("mixed-consideration.png"), animations: "disabled" });
        expect(await page.evaluate(() => (window as unknown as {
            __venueQAAttempts: unknown[];
        }).__venueQAAttempts)).toEqual([]);
    });
for (const width of [320, 639, 640, 1023, 1024, 1440])
    test(`complete owner recovery remains explicit at ${width}px`, async ({ page }, info) => {
        const errors: string[] = [];
        const requests: TxIntent[] = [];
        page.on("pageerror", e => errors.push(e.message));
        await page.setViewportSize({ width, height: 1000 });
        await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
        await page.route("https://va.vercel-scripts.com/**", route => route.abort());
        await page.route("**/transactions/prepare", async route => {
            requests.push((route.request().postDataJSON() as {intent: TxIntent}).intent);
            await route.fulfill({status:503,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify({error:"Private QA terms unavailable"})});
        });
        await page.addInitScript(address => localStorage.setItem("aggro_venue_qa_wallet", JSON.stringify({ address, networkId: 1 })), charlie.seller);
        await page.goto(`/asset/cardano/${charlie.asset.unit}`, { waitUntil: "domcontentloaded" });
        await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 45000 });
        await expect(page.locator("html")).toHaveAttribute("data-venue-qa-ready", "true");
        await expect(page.getByTestId("asset-ask")).toContainText("Recover the complete source value");
        await expect(page.getByRole("button", { name: "Recover assets", exact: true })).toBeEnabled();
        await expect(page.getByRole("button", { name: "Buy", exact: true })).toHaveCount(0);
        const recover=page.getByRole("button",{name:"Recover assets",exact:true});
        await recover.focus(); await page.keyboard.press("Enter");
        const drawer=page.getByTestId("tx-confirm-drawer");
        await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");
        await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
        const request=requests.at(-1)!;
        expect(request.aggroService).toBe(false);
        expect(request.build?.action).toBe("unlist");
        if(request.build?.action!=="unlist")throw new Error("Expected exact source recovery");
        expect(request.build.listings.map(listing=>listing.utxo)).toEqual([charlie.utxo]);
        expect(await drawer.evaluate(n=>n.scrollWidth<=n.clientWidth+1)).toBe(true);
        if(width===320||width===1440)await page.screenshot({path:info.outputPath("complete-recovery-review.png"),animations:"disabled"});
        await page.keyboard.press("Escape");await expect(drawer).toHaveCount(0);
        await expect(recover).toBeFocused();
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
        expect(errors).toEqual([]);
        expect(await page.evaluate(() => (window as unknown as {
            __venueQAAttempts: unknown[];
        }).__venueQAAttempts)).toEqual([]);
    });
