import { expect, test } from "@playwright/test";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { Address, Assets, CBOR, TransactionHash, TransactionInput, TxOut } from "../../../packages/tx/node_modules/@evolution-sdk/evolution";
import type { CNFTExchangeCounter, MarketOrderManifest, Offer, TxIntent } from "@aggro/types";
import { cardanoHexToBech32 } from "@aggro/tx/address";
import jpgPair from "./fixtures/jpg-paired-value-orders.json";
import rawPeer from "./fixtures/tokenriot-raw-peer-orders.json";
import jpgBatch from "./fixtures/jpg-batch-orders.json";
import ownerCancel from "./fixtures/jpg-owner-cancel-batch-orders.json";
const actor = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet"), policy = "ee".repeat(28);
function wallet(address = actor) { let assets = Assets.fromLovelace(1000000000n); for (const name of ["", "4142"])
    assets = Assets.merge(assets, Assets.fromHexStrings(policy, name, 9007199254740993n, 0n)); assets=Assets.merge(assets,Assets.fromHexStrings("fb".repeat(28),"52574f",7n,0n)); return { address, networkId: 1, heldUnits: [], utxos: [CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex("88".repeat(32)), index: 0n }))), CBOR.fromCBORHex(TxOut.toCBORHex(new TxOut.TransactionOutput({ address: Address.fromBech32(address), assets })))])] }; }
for (const width of [320, 1440])
    test(`complete basket, CNFT selections and escrow source review at ${width}px`, async ({ page }, info) => {
        const errors: string[] = [], requests: TxIntent[] = [];
        page.on("pageerror", e => errors.push(e.message));
        await page.setViewportSize({ width, height: 1000 });
        await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
        await page.addInitScript(value => localStorage.setItem("aggro_venue_qa_wallet", JSON.stringify(value)), wallet());
        await page.route("https://va.vercel-scripts.com/**", r => r.abort());
        await page.route("**/transactions/prepare", async (route) => { const intent = (route.request().postDataJSON() as {
            intent: TxIntent;
        }).intent; requests.push(intent); if (intent.build?.action === "cancel-offer" && intent.build.offers?.length) {
            const prepared = structuredClone(intent);
            prepared.payouts = intent.build.offers.map(o => ({ address: o.marketOrder!.refundAddress, lovelace: o.marketOrder!.source.value.lovelace, assets: [{ unit: policy, quantity: "7" }], label: "Returned to you", side: "info" }));
            await route.fulfill({ status: 200, contentType: "application/json", headers: { "access-control-allow-origin": "*" }, body: JSON.stringify(prepared) });
        }
        else
            await route.fulfill({ status: 503, contentType: "application/json", headers: { "access-control-allow-origin": "*" }, body: JSON.stringify({ error: "Private QA terms unavailable" }) }); });
        await page.goto("/venue-value-qa", { waitUntil: "domcontentloaded" });
        await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 45000 });
        await expect(page.locator("html")).toHaveAttribute("data-venue-qa-ready", "true");
        const basket = page.getByTestId("qa-complete-basket");
        await expect(basket).toContainText("Complete order · 3 asset types");
        await expect(basket.getByText("₳50 ADA consideration", { exact: true })).toHaveCount(1);
        await expect(basket).toContainText("9007199254740993 raw units");
        await basket.getByRole("button", { name: "Buy", exact: true }).focus();
        await page.keyboard.press("Enter");
        let drawer = page.getByTestId("tx-confirm-drawer");
        await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");
        await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
        await page.keyboard.press("Escape");
        await expect(drawer).toHaveCount(0);
        const cnft = page.getByTestId("qa-cnft-value"), review = cnft.getByRole("button", { name: "Review selected purchase" });
        await expect(review).toBeDisabled();
        await cnft.getByRole("button", { name: "Refresh wallet quantities" }).click();
        const chosen = cnft.getByRole("checkbox", { name: /Empty asset name · up to 7 raw units/ });
        await chosen.check();
        const quantity = cnft.getByRole("textbox", { name: "Raw quantity to receive" });
        await quantity.fill("3");
        await expect(review).toBeEnabled();
        await review.focus();
        await page.keyboard.press("Enter");
        drawer = page.getByTestId("tx-confirm-drawer");
        await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");
        const selected = requests.at(-1)!.build;
        expect(selected?.action === "buy" && selected.selectedReceives).toEqual([{ unit: policy, quantity: "3" }]);
        await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
        await page.keyboard.press("Escape");
        const escrows = page.getByTestId("qa-cnft-escrows");
        for (const checkbox of await escrows.getByRole("checkbox").all())
            await checkbox.check();
        await escrows.getByRole("button", { name: "Review selected cancellations" }).focus();
        await page.keyboard.press("Enter");
        drawer = page.getByTestId("tx-confirm-drawer");
        await expect(drawer.getByTestId("cnft-escrow-source-review")).toBeVisible();
        for (const index of [0, 1]) {
            await expect(drawer).toContainText(`Source: ${"34".repeat(32)}#${index}`);
            await expect(drawer.getByRole("list", { name: `Source ${index} burn assets` })).toContainText("1 raw units");
            await expect(drawer.getByRole("list", { name: `Source ${index} maker assets` })).toContainText("7 raw units");
        }
        await expect(drawer.getByTestId("tx-confirm")).toBeEnabled();
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
        expect(await drawer.evaluate(n => n.scrollWidth <= n.clientWidth + 1)).toBe(true);
        await page.screenshot({ path: info.outputPath("complete-value-source-review.png"), animations: "disabled" });
        await page.keyboard.press("Escape");
        await expect(drawer).toHaveCount(0);
        expect(errors).toEqual([]);
        expect(await page.evaluate(() => (window as unknown as {
            __venueQAAttempts: unknown[];
        }).__venueQAAttempts)).toEqual([]);
    });
for (const width of [320, 1440])
    test(`Token Riot bound Value and legacy CNFT Activity recovery at ${width}px`, async ({ page }, info) => {
        const errors: string[] = [], requests: TxIntent[] = [];
        page.on("pageerror", e => errors.push(e.message));
        await page.setViewportSize({ width, height: 1000 });
        await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
        const owner = addressFromPaymentStake("11".repeat(28), null, "mainnet");
        await page.addInitScript(value => localStorage.setItem("aggro_venue_qa_wallet", JSON.stringify(value)), wallet(owner));
        await page.route("https://va.vercel-scripts.com/**", r => r.abort());
        await page.route("**/transactions/prepare", async (route) => { requests.push((route.request().postDataJSON() as {
            intent: TxIntent;
        }).intent); await route.fulfill({ status: 503, contentType: "application/json", headers: { "access-control-allow-origin": "*" }, body: JSON.stringify({ error: "Private QA terms unavailable" }) }); });
        await page.goto("/venue-value-qa", { waitUntil: "domcontentloaded" });
        await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 45000 });
        await expect(page.locator("html")).toHaveAttribute("data-venue-qa-ready", "true");
        const tr = page.getByTestId("qa-tokenriot-complete"), accept = tr.getByRole("button", { name: "Review complete bound offer" });
        await expect(tr).toContainText("18446744073709551615 raw units");
        await expect(accept).toBeDisabled();
        await tr.getByRole("button", { name: "Refresh wallet quantities" }).click();
        await expect(accept).toBeEnabled();
        await accept.focus();
        await page.keyboard.press("Enter");
        let drawer = page.getByTestId("tx-confirm-drawer");
        await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");
        await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
        expect(requests.at(-1)?.aggroService).toBe(false);
        const accepted = requests.at(-1)?.build;
        expect(accepted?.action).toBe("accept-offer");
        if (accepted?.action !== "accept-offer")
            throw new Error("Expected a bound offer intent");
        expect(accepted.listing?.utxo).toEqual(accepted.offer.targetListing);
        await page.keyboard.press("Escape");
        await expect(drawer).toHaveCount(0);
        const exchange = page.getByTestId("qa-cnft-exchanger");
        await expect(exchange).toContainText("3 raw units");
        await expect(exchange).toContainText("5 raw units");
        await exchange.getByRole("button", { name: "Cancel", exact: true }).focus();
        await page.keyboard.press("Enter");
        drawer = page.getByTestId("tx-confirm-drawer");
        await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");
        await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
        const cancelled = requests.at(-1)!;
        expect(cancelled.aggroService).toBe(false);
        expect(cancelled.build?.action).toBe("cancel-offer");
        if (cancelled.build?.action !== "cancel-offer")
            throw new Error("Expected an Activity escrow intent");
        expect(cancelled.build.offer?.marketProfile).toBe("cnft-v3-exchanger");
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
        expect(await drawer.evaluate(n => n.scrollWidth <= n.clientWidth + 1)).toBe(true);
        await page.screenshot({ path: info.outputPath("bound-offer-activity-redemption.png"), animations: "disabled" });
        await page.keyboard.press("Escape");
        await expect(drawer).toHaveCount(0);
        expect(errors).toEqual([]);
        expect(await page.evaluate(() => (window as unknown as {
            __venueQAAttempts: unknown[];
        }).__venueQAAttempts)).toEqual([]);
    });

for (const width of [320,1440]) test(`real fungible source asset route at ${width}px`,async({page})=>{
 const errors:string[]=[];page.on("pageerror",e=>errors.push(e.message));
 await page.setViewportSize({width,height:1000});await page.emulateMedia({colorScheme:"dark",reducedMotion:"reduce"});
 await page.addInitScript(value=>localStorage.setItem("aggro_venue_qa_wallet",JSON.stringify(value)),wallet());
 await page.route("https://va.vercel-scripts.com/**",r=>r.abort());
 await page.route("**/transactions/prepare",r=>r.fulfill({status:503,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify({error:"Private QA terms unavailable"})}));
 await page.goto("/asset/cardano/"+"fa".repeat(28)+"525741",{waitUntil:"domcontentloaded"});
 await expect(page.locator("header")).toHaveAttribute("data-ready","true",{timeout:45000});
 await expect(page.getByRole("heading",{name:"Raw source route"})).toBeVisible();
 await expect(page.getByTestId("raw-source-order-label")).toHaveText("Raw source order");
 await expect(page.getByTestId("asset-ask")).toContainText("7 raw units");
 const buy=page.getByTestId("listing-actions").getByRole("button",{name:"Buy",exact:true});await expect(buy).toBeEnabled();await buy.focus();await page.keyboard.press("Enter");
 const drawer=page.getByTestId("tx-confirm-drawer");await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);expect(errors).toEqual([]);
 await page.keyboard.press("Escape");await expect(drawer).toHaveCount(0);
 expect(await page.evaluate(()=>(window as unknown as {__venueQAAttempts:unknown[]}).__venueQAAttempts)).toEqual([]);
});

for(const width of [320,1440])test(`public mixed-owner Activity redemption at ${width}px`,async({page},info)=>{
 const errors:string[]=[],requests:TxIntent[]=[];page.on("pageerror",e=>errors.push(e.message));
 await page.setViewportSize({width,height:1000});await page.emulateMedia({colorScheme:"dark",reducedMotion:"reduce"});
 await page.addInitScript(value=>localStorage.setItem("aggro_venue_qa_wallet",JSON.stringify(value)),wallet());
 await page.route("https://va.vercel-scripts.com/**",r=>r.abort());
 const activity="9902279d9e834859a5fca5b9a334d070aa1ae686be2f49407aae5ea9"+"4143544956495459",reward="6cfbfedd8c8ea23d264f5ae3ef039217100c210bb66de8711f21c903434e4654",script=cardanoHexToBech32("71"+"438a0728b3fa87565f2afd0d97e3eba82471d98da138cdffb5fe9121")!;
 const escrows:Offer[]=[0,1].map(index=>{const ref={txHash:"da".repeat(32),index},owner=addressFromPaymentStake((index?"11":"22").repeat(28),null,"mainnet"),id=`cnft-v3-exchanger:${ref.txHash}#${index}`;return{id,chain:"cardano",venue:"cnftio",marketProfile:"cnft-v3-exchanger",marketAddress:script,utxo:ref,kind:"asset",policyId:activity.slice(0,56),assetName:activity.slice(56),offeror:owner,amountLovelace:"0",marketOrder:{version:1,orderId:id,network:"mainnet",profile:"cnft-v3-exchanger",source:{ref,address:script,datumHash:"db".repeat(32),value:{lovelace:"3000000",assets:[{unit:activity,quantity:"7"},{unit:policy,quantity:"13"}]}},makerAuthority:(index?"11":"22").repeat(28),refundAddress:owner,offered:[],obligations:[]}};});
 const counter:CNFTExchangeCounter={source:{ref:{txHash:"dc".repeat(32),index:0},address:script,datumHash:"dd".repeat(32),value:{lovelace:"5000000",assets:[{unit:reward,quantity:"1000"}]}},count:"17",activityUnit:activity,rewardUnit:reward,rewardRate:"1",burnQuantity:"0",nextCount:"17",continuationValue:{lovelace:"5000000",assets:[{unit:reward,quantity:"1000"}]},rewards:[]};
 await page.route("**/market/activity-escrows*",r=>r.fulfill({status:200,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify({escrows,counter,hasMore:false})}));
 await page.route("**/transactions/prepare",r=>{requests.push((r.request().postDataJSON() as {intent:TxIntent}).intent);return r.fulfill({status:503,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify({error:"Private QA terms unavailable"})});});
 await page.goto("/market/activity-redemption",{waitUntil:"domcontentloaded"});await expect(page.locator("header")).toHaveAttribute("data-ready","true",{timeout:45000});
 await expect(page.getByRole("heading",{name:"Activity redemptions"})).toBeVisible();
 const choices=page.getByTestId("cnft-activity-redemption"),review=choices.getByRole("button",{name:"Review owner redemptions (0)"});await expect(review).toBeDisabled();
 await choices.getByRole("button",{name:"Load activity escrows",exact:true}).focus();await page.keyboard.press("Enter");
 await expect(choices.getByRole("checkbox")).toHaveCount(2);
 for(const checkbox of await choices.getByRole("checkbox").all()){await checkbox.focus();await page.keyboard.press("Space");}
 await expect(choices.getByLabel("Complete native owner remainder").first()).toContainText("13 raw units");await expect(choices.getByLabel("Raw reward for this owner").first()).toContainText("7 raw units");
 const selected=choices.getByRole("button",{name:"Review owner redemptions (2)"});await expect(selected).toBeEnabled();await selected.focus();await page.keyboard.press("Enter");
 const drawer=page.getByTestId("tx-confirm-drawer");await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
 const requested=requests.at(-1)!;expect(requested.kind).toBe("redeem-activity");expect(requested.aggroService).toBe(false);expect(requested.build?.action==="redeem-activity"&&requested.build.escrows.map(o=>o.marketOrder!.refundAddress)).toEqual(escrows.map(o=>o.marketOrder!.refundAddress));
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);expect(await drawer.evaluate(n=>n.scrollWidth<=n.clientWidth+1)).toBe(true);expect(errors).toEqual([]);
 await page.screenshot({path:info.outputPath("public-activity-redemption.png"),animations:"disabled"});await page.keyboard.press("Escape");await expect(drawer).toHaveCount(0);expect(await page.evaluate(()=>(window as unknown as {__venueQAAttempts:unknown[]}).__venueQAAttempts)).toEqual([]);
});

for(const width of [320,1440])test(`existing raw offer without known global supply at ${width}px`,async({page},info)=>{
 const errors:string[]=[],requests:TxIntent[]=[];page.on("pageerror",e=>errors.push(e.message));
 await page.setViewportSize({width,height:1000});await page.emulateMedia({colorScheme:"dark",reducedMotion:"reduce"});await page.addInitScript(value=>localStorage.setItem("aggro_venue_qa_wallet",JSON.stringify(value)),wallet());
 await page.route("https://va.vercel-scripts.com/**",r=>r.abort());await page.route("**/transactions/prepare",r=>{requests.push((r.request().postDataJSON() as {intent:TxIntent}).intent);return r.fulfill({status:503,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify({error:"Private QA terms unavailable"})});});
 await page.goto("/asset/cardano/"+"fb".repeat(28)+"52574f",{waitUntil:"domcontentloaded"});await expect(page.locator("header")).toHaveAttribute("data-ready","true",{timeout:45000});await expect(page.getByRole("heading",{name:"Raw offer target",exact:true})).toBeVisible();
 await expect(page.getByTestId("raw-offer-target-label")).toHaveText("Raw offer target");await expect(page.getByTestId("raw-offer-target-details")).toContainText("Global supply unavailable.");await expect(page.getByLabel("Exact requested target quantity")).toContainText("7 raw units");await expect(page.getByTestId("market-activity")).toContainText("Accepted asset offer; settlement price unavailable");await expect(page.getByTestId("market-activity").getByTestId("activity-kind")).toHaveText("Offer accepted");
 await expect(page.getByTestId("asset-ask")).toHaveCount(0);await expect(page.getByText("This asset is burned",{exact:false})).toHaveCount(0);await expect(page.getByRole("textbox",{name:"Offer amount",exact:true})).toHaveCount(0);
 const controls=page.getByTestId("value-offer-actions"),review=controls.getByRole("button",{name:"Review complete offer",exact:true});await expect(review).toBeDisabled();await controls.getByRole("button",{name:"Refresh wallet quantities",exact:true}).click();await expect(review).toBeEnabled();
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);await page.screenshot({path:info.outputPath("raw-offer-target-unknown-supply.png"),animations:"disabled"});await review.focus();await page.keyboard.press("Enter");
 const drawer=page.getByTestId("tx-confirm-drawer");await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();const request=requests.at(-1)!;expect(request.kind).toBe("accept-offer");expect(request.aggroService).toBe(false);expect(request.build?.action==="accept-offer"&&request.build.listing).toBeUndefined();expect(errors).toEqual([]);
 await page.keyboard.press("Escape");await expect(drawer).toHaveCount(0);expect(await page.evaluate(()=>(window as unknown as {__venueQAAttempts:unknown[]}).__venueQAAttempts)).toEqual([]);
});

for(const width of [320,1440])test(`existing JPG paired Value source and wallet supplement at ${width}px`,async({page},info)=>{
 const errors:string[]=[],requests:TxIntent[]=[];page.on("pageerror",e=>errors.push(e.message));
 await page.setViewportSize({width,height:1000});await page.emulateMedia({colorScheme:"dark",reducedMotion:"reduce"});
 const state=wallet(jpgPair.actor);let assets=Assets.fromLovelace(1000000000n);assets=Assets.merge(assets,Assets.fromHexStrings(jpgPair.policy,"",3n,0n));
 state.utxos=[CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex("98".repeat(32)),index:0n}))),CBOR.fromCBORHex(TxOut.toCBORHex(new TxOut.TransactionOutput({address:Address.fromBech32(jpgPair.actor),assets})))])];
 await page.addInitScript(value=>localStorage.setItem("aggro_venue_qa_wallet",JSON.stringify(value)),state);
 await page.route("https://va.vercel-scripts.com/**",r=>r.abort());
 await page.route("**/chain/utxos",r=>r.fulfill({status:200,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify([jpgPair.row])}));
 await page.route("**/chain/datum/**",r=>r.fulfill({status:200,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify({cbor:jpgPair.row.datum})}));
 await page.route("**/transactions/prepare",r=>{requests.push((r.request().postDataJSON() as {intent:TxIntent}).intent);return r.fulfill({status:503,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify({error:"Private QA terms unavailable"})});});
 await page.goto("/venue-value-qa",{waitUntil:"domcontentloaded"});await expect(page.locator("header")).toHaveAttribute("data-ready","true",{timeout:45000});await expect(page.locator("html")).toHaveAttribute("data-venue-qa-ready","true");
 const controls=page.getByTestId("qa-jpg-paired-value").getByRole("region",{name:"Listed JPG source for existing offer"}),review=controls.getByRole("button",{name:"Review offer with listed source",exact:true});
 await expect(review).toBeDisabled();await controls.getByRole("button",{name:"Refresh listed source and wallet",exact:true}).focus();await page.keyboard.press("Enter");
 await expect(controls.getByLabel("Complete original source native assets")).toContainText("18446744073709551615 raw units");await expect(controls).toContainText("Original source "+jpgPair.listing.utxo.txHash+"#0");
 await controls.getByRole("textbox",{name:/Raw quantity of empty name/}).fill("3");await expect(review).toBeDisabled();
 const explicit=controls.getByRole("checkbox",{name:"Use this listed source and ordinary wallet supplements"});await explicit.focus();await page.keyboard.press("Space");await expect(review).toBeEnabled();
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);await page.screenshot({path:info.outputPath("jpg-paired-source-wallet-supplement.png"),animations:"disabled"});await review.focus();await page.keyboard.press("Enter");
 const drawer=page.getByTestId("tx-confirm-drawer");await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
 const requested=requests.at(-1)!;expect(requested.aggroService).toBe(false);expect(requested.build?.action==="accept-offer"&&requested.build.listing?.utxo).toEqual(jpgPair.listing.utxo);expect(requested.build?.action==="accept-offer"&&requested.build.selectedPayments).toEqual([{payoutIndex:0,policyId:jpgPair.policy,assets:[{unit:jpgPair.unit,quantity:"3"}]}]);
 expect(await drawer.evaluate(n=>n.scrollWidth<=n.clientWidth+1)).toBe(true);expect(errors).toEqual([]);await page.keyboard.press("Escape");await expect(drawer).toHaveCount(0);expect(await page.evaluate(()=>(window as unknown as {__venueQAAttempts:unknown[]}).__venueQAAttempts)).toEqual([]);
});

for(const width of [320,1440])for(const historical of [false,true])test(`real Token Riot raw exchange route ${historical?"recorded":"live"} at ${width}px`,async({page},info)=>{
 const errors:string[]=[],requests:TxIntent[]=[];page.on("pageerror",e=>errors.push(e.message));await page.setViewportSize({width,height:1000});await page.emulateMedia({colorScheme:"dark",reducedMotion:"reduce"});
 await page.addInitScript(value=>localStorage.setItem("aggro_venue_qa_wallet",JSON.stringify(value)),wallet(rawPeer.actor));await page.route("https://va.vercel-scripts.com/**",r=>r.abort());
 await page.route("**/transactions/prepare",r=>{requests.push((r.request().postDataJSON() as {intent:TxIntent}).intent);return r.fulfill({status:503,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify({error:"Private QA terms unavailable"})});});
 await page.goto("/asset/cardano/"+(historical?rawPeer.historicalUnit:rawPeer.unit),{waitUntil:"domcontentloaded"});await expect(page.locator("header")).toHaveAttribute("data-ready","true",{timeout:45000});
 await expect(page.getByTestId(historical?"recorded-raw-order-label":"raw-peer-offering-label")).toHaveText(historical?"Recorded raw order":"Raw bound exchange");await expect(page.getByTestId("asset-ask")).toHaveCount(0);await expect(page.getByRole("textbox",{name:"Offer amount",exact:true})).toHaveCount(0);
 if(historical){await expect(page.getByRole("region",{name:"Recorded raw order"})).toContainText("No current offer is available. The original recorded order is read-only.");await expect(page.getByTestId("tokenriot-raw-peer-actions")).toHaveCount(0);expect(requests).toEqual([]);}
 else{
 const controls=page.getByTestId("tokenriot-raw-peer-actions"),review=controls.getByRole("button",{name:"Review original raw exchange",exact:true});await expect(controls.getByLabel("Complete native Offering value")).toContainText("5 raw units");await expect(review).toBeDisabled();await controls.getByRole("button",{name:"Refresh wallet funding",exact:true}).focus();await page.keyboard.press("Enter");await expect(review).toBeEnabled();await expect(controls).toContainText("Original peer: "+rawPeer.offer.targetListing.txHash+"#"+rawPeer.offer.targetListing.index);expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);await page.screenshot({path:info.outputPath("raw-exchange-original-source.png"),animations:"disabled"});await review.focus();await page.keyboard.press("Enter");
 const drawer=page.getByTestId("tx-confirm-drawer");await expect(drawer.getByTestId("tx-confirm-error")).toContainText("Private QA terms unavailable");await expect(drawer.getByTestId("tx-confirm")).toBeDisabled();
 const requested=requests.at(-1)!;expect(requested.aggroService).toBe(false);expect(requested.build?.action==="accept-offer"&&requested.build.sourceOrder?.source.ref).toEqual(rawPeer.offer.targetListing);expect(requested.build?.action==="accept-offer"&&requested.build.listing).toBeUndefined();expect(await drawer.evaluate(n=>n.scrollWidth<=n.clientWidth+1)).toBe(true);
 }
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);expect(errors).toEqual([]);await page.screenshot({path:info.outputPath(`raw-exchange-${historical?"recorded":"live"}.png`),animations:"disabled"});if(!historical){await page.keyboard.press("Escape");await expect(page.getByTestId("tx-confirm-drawer")).toHaveCount(0);}expect(await page.evaluate(()=>(window as unknown as {__venueQAAttempts:unknown[]}).__venueQAAttempts)).toEqual([]);
});

for(const width of [320,1440])test(`actual cart combines two JPG source prices and wildcard choices at ${width}px`,async({page},info)=>{
 const errors:string[]=[],requests:TxIntent[]=[];page.on("pageerror",e=>errors.push(e.message));await page.setViewportSize({width,height:1000});await page.emulateMedia({colorScheme:"dark",reducedMotion:"reduce"});
 const state=wallet(jpgBatch.actor),assets=Assets.fromHexStrings(jpgBatch.unit.slice(0,56),jpgBatch.unit.slice(56),20n,1000000000n);state.utxos=[CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex("98".repeat(32)),index:0n}))),CBOR.fromCBORHex(TxOut.toCBORHex(new TxOut.TransactionOutput({address:Address.fromBech32(jpgBatch.actor),assets})))])];
 await page.addInitScript(value=>localStorage.setItem("aggro_venue_qa_wallet",JSON.stringify(value)),state);await page.route("https://va.vercel-scripts.com/**",r=>r.abort());await page.route("**/transactions/prepare",r=>{requests.push((r.request().postDataJSON() as {intent:TxIntent}).intent);return r.fulfill({status:503,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify({error:"Private QA terms unavailable"})});});
 await page.goto("/venue-value-qa",{waitUntil:"domcontentloaded"});await expect(page.locator("header")).toHaveAttribute("data-ready","true",{timeout:45000});const entry=page.getByTestId("qa-jpg-batch-cart");await expect(entry.getByRole("button",{name:"Add to cart",exact:true})).toHaveCount(2);for(const add of await entry.getByTestId("add-to-cart").all())await add.click();await entry.getByRole("button",{name:"Cart, 2 items",exact:true}).click();
 const drawer=page.getByTestId("cart-drawer");await expect(drawer.getByTestId("cart-selection")).toContainText("2 of 2 sources selected");const choices=drawer.getByTestId("jpg-batch-payment-choices");await choices.getByRole("button",{name:"Refresh batch wallet quantities",exact:true}).focus();await page.keyboard.press("Enter");await expect(choices.getByRole("textbox",{name:/Raw quantity of empty name/})).toHaveCount(2);expect(requests).toEqual([]);
 for(const choice of await choices.getByRole("textbox",{name:/Raw quantity of empty name/}).all())await choice.fill("3");await expect(drawer.getByRole("alert")).toContainText("Private QA terms unavailable");await expect(drawer.getByTestId("cart-sign")).toBeDisabled();
 const requested=requests.at(-1)!;expect(requested.build?.action==="buy"&&requested.build.listings.map(l=>l.utxo)).toEqual(jpgBatch.listings.map(l=>l.utxo));expect(requested.build?.action==="buy"&&requested.build.selectedPayments).toEqual([0,1].map(payoutIndex=>({payoutIndex,policyId:jpgBatch.unit.slice(0,56),assets:[{unit:jpgBatch.unit,quantity:"3"}]})));expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);expect(await drawer.evaluate(n=>n.scrollWidth<=n.clientWidth+1)).toBe(true);expect(errors).toEqual([]);await page.screenshot({path:info.outputPath("jpg-two-source-cart-choices.png"),animations:"disabled"});await page.keyboard.press("Escape");await expect(drawer).toHaveCount(0);expect(await page.evaluate(()=>(window as unknown as {__venueQAAttempts:unknown[]}).__venueQAAttempts)).toEqual([]);
});

for(const width of [320,1440])test(`two JPG owner sources retain separate full refunds at ${width}px`,async({page},info)=>{
 const errors:string[]=[],requests:TxIntent[]=[];page.on("pageerror",e=>errors.push(e.message));await page.setViewportSize({width,height:1000});await page.emulateMedia({colorScheme:"dark",reducedMotion:"reduce"});await page.addInitScript(value=>localStorage.setItem("aggro_venue_qa_wallet",JSON.stringify(value)),wallet(jpgBatch.maker));await page.route("https://va.vercel-scripts.com/**",r=>r.abort());
 await page.route("**/transactions/prepare",r=>{const intent=(r.request().postDataJSON() as {intent:TxIntent}).intent;requests.push(intent);if(intent.build?.action!=="unlist")throw new Error("Expected source recoveries");const prepared=structuredClone(intent);if(prepared.build?.action!=="unlist")throw new Error("Expected recoveries");prepared.payouts=[];for(const l of prepared.build.listings){const m=l.marketOrder!;m.offered=[];m.obligations=[];m.refundAddress=jpgBatch.maker;m.sourceAllocations=[{role:"maker",address:jpgBatch.maker,value:structuredClone(m.source.value)}];l.marketTerms={payouts:[],sellerLovelace:"0",royaltyLovelace:"0",venueFeeLovelace:"0",depositLovelace:m.source.value.lovelace,escrowLovelace:m.source.value.lovelace,nftDepositLovelace:"0"};prepared.payouts.push({address:jpgBatch.maker,lovelace:m.source.value.lovelace,assets:m.source.value.assets,label:"Returned to you",side:"info"},{address:"",lovelace:l.priceLovelace,label:"Ask",side:"info"});}return r.fulfill({status:200,contentType:"application/json",headers:{"access-control-allow-origin":"*"},body:JSON.stringify(prepared)});});
 await page.goto("/venue-value-qa",{waitUntil:"domcontentloaded"});await expect(page.locator("header")).toHaveAttribute("data-ready","true",{timeout:45000});const choices=page.getByTestId("jpg-batch-cancel");await expect(choices.getByRole("button",{name:"Review two source recoveries"})).toBeDisabled();for(const checkbox of await choices.getByRole("checkbox").all()){await checkbox.focus();await page.keyboard.press("Space");}await choices.getByRole("button",{name:"Review two source recoveries"}).click();
 const drawer=page.getByTestId("tx-confirm-drawer");await expect(drawer.getByTestId("tx-confirm")).toBeEnabled();await expect(drawer.getByTestId("order-review")).toHaveCount(2);for(const l of jpgBatch.listings)await expect(drawer).toContainText("Source: "+l.utxo.txHash+"#"+l.utxo.index);await expect(drawer.getByTestId("native-transfers")).toContainText("18446744073709551615 raw units");expect(requests.at(-1)?.aggroService).toBe(false);expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);expect(await drawer.evaluate(n=>n.scrollWidth<=n.clientWidth+1)).toBe(true);expect(errors).toEqual([]);await page.screenshot({path:info.outputPath("jpg-two-source-owner-returns.png"),animations:"disabled"});await page.keyboard.press("Escape");await expect(drawer).toHaveCount(0);expect(await page.evaluate(()=>(window as unknown as {__venueQAAttempts:unknown[]}).__venueQAAttempts)).toEqual([]);
});


for (const width of [320, 1440]) for (const mixed of [false, true])
  test(`wallet discovers existing JPG ${mixed ? "mixed source and offer" : "two ADA offers"} returns at ${width}px`, async ({ page }, info) => {
    const errors: string[] = [], requests: TxIntent[] = [];
    page.on("pageerror", e => errors.push(e.message));
    await page.setViewportSize({ width, height: 1000 });
    await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
    await page.addInitScript(value => localStorage.setItem("aggro_venue_qa_wallet", JSON.stringify(value)), wallet(ownerCancel.owner));
    await page.route("https://va.vercel-scripts.com/**", r => r.abort());
    await page.route("**/transactions/prepare", route => {
      const intent = (route.request().postDataJSON() as { intent: TxIntent }).intent;
      requests.push(intent);
      const prepared = structuredClone(intent);
      if (prepared.build?.action !== "cancel-offer") throw new Error("Expected existing-source owner cancellation");
      const build = prepared.build;
      prepared.payouts = [];
      const recover = (manifest: MarketOrderManifest) => {
        manifest.offered = []; manifest.obligations = []; manifest.refundAddress = ownerCancel.owner;
        manifest.sourceAllocations = [{ role: "maker", address: ownerCancel.owner, value: structuredClone(manifest.source.value) }];
        prepared.payouts.push({ address: ownerCancel.owner, lovelace: manifest.source.value.lovelace, assets: manifest.source.value.assets, label: "Returned to you", side: "info" });
      };
      for (const offer of build.offers ?? [build.offer]) recover(offer.marketOrder!);
      if (build.offers) build.offer = build.offers[0]!;
      if (build.jpgCancelSource) recover(build.jpgCancelSource);
      return route.fulfill({ status: 200, contentType: "application/json", headers: { "access-control-allow-origin": "*" }, body: JSON.stringify(prepared) });
    });
    await page.goto("/wallet/cardano/" + ownerCancel.owner, { waitUntil: "domcontentloaded" });
    await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 45_000 });
    const choices = page.getByTestId("jpg-batch-cancel");
    await expect(choices.getByRole("checkbox")).toHaveCount(3);
    await expect(choices).toContainText("Existing ADA offer");
    const offers = mixed ? ownerCancel.offers.slice(0, 1) : ownerCancel.offers;
    const refs = offers.map(o => o.utxo);
    if (mixed) refs.push(ownerCancel.listings[0]!.utxo);
    for (const ref of refs) {
      const choice = choices.getByRole("checkbox", { name: new RegExp(ref.txHash + "#" + ref.index) });
      await choice.focus(); await page.keyboard.press("Space");
    }
    await choices.getByRole("button", { name: "Review two source recoveries", exact: true }).click();
    const drawer = page.getByTestId("tx-confirm-drawer");
    await expect(drawer.getByTestId("tx-confirm")).toBeEnabled();
    await expect(drawer.getByTestId("jpg-owner-cancel-source")).toHaveCount(2);
    await expect(drawer.getByTestId("cnft-escrow-source-review")).toHaveCount(0);
    for (const ref of refs) await expect(drawer).toContainText("Source: " + ref.txHash + "#" + ref.index);
    const requested = requests.at(-1)!;
    expect(requested.aggroService).toBe(false);
    if (requested.build?.action !== "cancel-offer") throw new Error("Wrong owner recovery action");
    expect(requested.build.listing).toBeUndefined();
    expect(requested.build.sourceOrder).toBeUndefined();
    if (mixed) {
      expect(requested.build.offers).toBeUndefined();
      expect(requested.build.jpgCancelSource?.source.ref).toEqual(ownerCancel.listings[0]!.utxo);
      await expect(drawer.getByTestId("native-transfers")).toContainText("18446744073709551615 raw units");
    } else {
      expect(requested.build.offers?.map(o => o.utxo)).toEqual(ownerCancel.offers.map(o => o.utxo));
      expect(requested.build.jpgCancelSource).toBeUndefined();
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
    expect(await drawer.evaluate(n => n.scrollWidth <= n.clientWidth + 1)).toBe(true);
    expect(errors).toEqual([]);
    await page.screenshot({ path: info.outputPath(`wallet-jpg-owner-${mixed ? "mixed" : "two-offers"}.png`), animations: "disabled" });
    await page.keyboard.press("Escape"); await expect(drawer).toHaveCount(0);
    expect(await page.evaluate(() => (window as unknown as { __venueQAAttempts: unknown[] }).__venueQAAttempts)).toEqual([]);
  });
