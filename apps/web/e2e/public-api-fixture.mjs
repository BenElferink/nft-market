/** Loopback-only public API fixture for storefront reads and outage QA.
 * It contains captured public catalog data, never calls chain providers, and
 * deliberately rejects transaction and signed-write requests. */
import { createServer } from "node:http";
import { readFile } from "node:fs/promises";

const port = Number(process.env.PLAYWRIGHT_API_PORT ?? 43110);
const origin = `http://127.0.0.1:${port}`;
const captured = JSON.parse(await readFile(new URL("./fixtures/public-catalog.json", import.meta.url), "utf8"));
const delta = Date.now() - Date.parse(captured.capturedAt);
function rebase(value, key) {
  if (Array.isArray(value)) return value.map(item => rebase(item));
  if (value && typeof value === "object") return Object.fromEntries(Object.entries(value).map(([name, item]) => [name, rebase(item, name)]));
  if (key === "at" && typeof value === "number") return value + delta;
  if (["listedAt", "soldAt"].includes(key) && typeof value === "string") return new Date(Date.parse(value) + delta).toISOString();
  return value;
}
const fixture = rebase(captured);
const { catalog, activity, assets } = fixture;
const seller = catalog.collections[0].ownerAddress;
const stake = catalog.collections[0].ownerStakeKey;
// A raw holding exercises the API boundary's name derivation independently of
// the captured asks. Every asset in the captured market is currently listed.
const holding = { unit: `${catalog.collections[0].policyId}48656c64`, policyId: catalog.collections[0].policyId, assetName: "48656c64", quantity: "1" };
let failures = [];
let releaseVisible = false;
let policyMode = "captured";
let largeCatalog = false;
let activityMode = "captured";
let mediaEnabled = false;
let assetCardStressEnabled = false;
let mediaFilenameQuery = false;
let mediaInteractiveIpfs = false;
let mediaIpfsEverywhere = false;
let mediaVideoFirst = false;
const mediaCid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const mediaUnit = catalog.listings.find(row => row.name === "Alpha").asset.unit;
const nativeValueQA = process.env.NFT_MARKET_PRIVATE_NATIVE_VALUE_QA === "true";
// Source-backed fungible order exercises the actual /asset route. This is a
// presentation fixture; exact deployed-program acceptance has separate tests.
const rawOrderUnit = "fa".repeat(28) + "525741";
const rawOfferUnit = "fb".repeat(28) + "52574f";
const rawPeerUnits = [];
const ownerCancel = nativeValueQA ? JSON.parse(await readFile(new URL("./fixtures/jpg-owner-cancel-batch-orders.json", import.meta.url), "utf8")) : null;
if (nativeValueQA) {
  const ref = { txHash: "a9".repeat(32), index: 0 }, address = JSON.parse(await readFile(new URL("../../../backend/registry/venues.json", import.meta.url), "utf8")).find(row => row.venue === "jpg-v3" && row.address.startsWith("addr1w")).address;
  const source = { ref, address, datumHash: "b9".repeat(32), value: { lovelace: "3000000", assets: [{ unit: rawOrderUnit, quantity: "7" }] } };
  const marketOrder = { version: 1, orderId: "jpg-v3-ask:" + ref.txHash + "#0", network: "mainnet", profile: "jpg-v3-ask", source, makerAuthority: "11".repeat(28), refundAddress: seller, offered: source.value.assets, obligations: [{ payoutIndex: 0, address: seller, exact: { lovelace: "50000000" } }] };
  const listing = { id: marketOrder.orderId, chain: "cardano", venue: "jpg-v3", marketProfile: "jpg-v3-ask", marketAddress: address, marketOrder, marketOwnerKey: marketOrder.makerAuthority, utxo: ref, seller, priceLovelace: "50000000", name: "Raw source route", image: "", asset: { unit: rawOrderUnit, policyId: rawOrderUnit.slice(0, 56), assetName: rawOrderUnit.slice(56), quantity: "7" }, collectionPolicyId: rawOrderUnit.slice(0, 56) };
  assets[rawOrderUnit] = { catalog: { listings: [listing], offers: [], sales: [], collections: [] }, resolved: { listing, listed: true }, story: { events: [], headline: "One complete raw source order" } };
  const offerRef={txHash:"e9".repeat(32),index:0},offerAddress=JSON.parse(await readFile(new URL("../../../backend/registry/venues.json",import.meta.url),"utf8")).find(row=>row.venue==="jpg-v2"&&row.address.startsWith("addr1w")).address;
  const offerOrder={version:1,orderId:"jpg-v2-swap:"+offerRef.txHash+"#0",network:"mainnet",profile:"jpg-v2-swap",source:{ref:offerRef,address:offerAddress,datumHash:"f9".repeat(32),value:{lovelace:"100000000"}},makerAuthority:"11".repeat(28),refundAddress:seller,offered:[],obligations:[{payoutIndex:0,address:seller,exact:{lovelace:"0",assets:[{unit:rawOfferUnit,quantity:"7"}]}}]};
  const offer={id:offerOrder.orderId,chain:"cardano",venue:"jpg-v2",marketProfile:"jpg-v2-swap",marketAddress:offerAddress,utxo:offerRef,kind:"asset",policyId:rawOfferUnit.slice(0,56),assetName:rawOfferUnit.slice(56),offeror:seller,amountLovelace:"100000000",marketOrder:offerOrder};
  const target={id:"asset:"+rawOfferUnit,chain:"cardano",venue:"aggro",utxo:{txHash:"0".repeat(64),index:0},asset:{unit:rawOfferUnit,policyId:rawOfferUnit.slice(0,56),assetName:rawOfferUnit.slice(56)},collectionPolicyId:rawOfferUnit.slice(0,56),name:"Raw offer target",image:"",seller:"",priceLovelace:"0"};
  assets[rawOfferUnit]={catalog:{listings:[target],offers:[offer],sales:[],collections:[]},resolved:{listing:target,listed:false},story:{events:[{id:"qa-unpriced-jpg-accept",kind:"accept",chain:"cardano",venue:"jpg-v2",at:new Date().toISOString(),ago:"Just now",txHash:"d9".repeat(32),unit:rawOfferUnit,policyId:rawOfferUnit.slice(0,56),offerKind:"asset",orderId:offerOrder.orderId,marketOrder:offerOrder,priceScope:"order",members:[{unit:rawOfferUnit,quantity:"7"}],label:"Accepted asset offer; settlement price unavailable",href:"/asset/cardano/"+rawOfferUnit}],headline:"Existing raw request with unknown global supply"}};
  const peer=JSON.parse(await readFile(new URL("./fixtures/tokenriot-raw-peer-orders.json",import.meta.url),"utf8"));
  rawPeerUnits.push(peer.unit,peer.historicalUnit);
  assets[peer.unit]={catalog:{listings:[peer.stub],offers:[peer.offer],sales:[],collections:[]},resolved:{listing:peer.stub,listed:false},story:{events:[],headline:"Existing native Offering with an original ADA peer"}};
  assets[peer.historicalUnit]={catalog:{listings:[peer.historicalStub],offers:[],sales:[],collections:[]},resolved:{listing:peer.historicalStub,listed:false},story:{events:[peer.event],headline:"Recorded native exchange; no current offer"}};


}


// Read-only UI fixtures are synthetic order variants. They never authorize
// transaction construction or make claims about deployed-contract acceptance.
function nativeValueResponse(value) {
  if (!nativeValueQA) return value;
  const copy = structuredClone(value), policy = "ee".repeat(28);
  function decorate(item) {
    if (!item || typeof item !== "object") return;
    if (item.seller && item.name === "Alpha") Object.assign(item, { venue: "tokenriot", marketProfile: "tokenriot-market", marketAddress: "addr1wyu8w45g3uqpdk7d7ksaw7qk4j58uenqqgr4eu3zrfsje0cu7alse", priceLovelace: "0", nativePrice: { policyId: policy, assetName: "", quantity: "9007199254740993", anyToken: true } });
    if (item.seller && item.name === "Bravo") Object.assign(item, { venue: "cnftio", marketProfile: "cnft-v3-direct", marketAddress: "addr1w89s3lfv7gkugker5llecq6x3k2vjvfnvp4692laeqe6w6s93vj3j", priceLovelace: "3000000", priceAssets: [{ unit: policy, quantity: "500" }, { unit: policy + "4142", quantity: "17" }] });
    if (item.seller && item.name === "Charlie") Object.assign(item, { venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: "addr1wxgx3far7qygq0k6epa0zcvcvrevmn0ypsnfsue94nsn3tgdf3chh", priceLovelace: "0", recoveryOnly: true });
    if (item.soldAt && item.asset) Object.assign(item, { priceLovelace: "2000000", priceAssets: [{ unit: policy + "4142", quantity: "9007199254740993" }] });
    if (item.kind === "list" && item.unit === mediaUnit) Object.assign(item, { amountLovelace: "0", nativePrice: { policyId: policy, assetName: "", quantity: "100", anyToken: true } });
    if (item.kind === "sale" && item.unit) Object.assign(item, { amountLovelace: "2000000", amountAssets: [{ unit: policy + "4142", quantity: "9007199254740993" }] });
    if (item.offeror && !item.marketOrder) Object.assign(item, { amountLovelace: "2000000", amountAssets: [{ unit: policy + "4142", quantity: "500" }] });
    for (const nested of Object.values(item)) decorate(nested);
  }
  decorate(copy);
  return copy;
}

// Decorate a response copy so opt-in media QA never modifies the captured data
// consumed by the remaining public API browser tests.
function mediaResponse(value) {
  const copy = structuredClone(value);
  function decorate(item) {
    if (!item || typeof item !== "object") return;
    if ((item.asset?.unit === mediaUnit && item.name === "Alpha") || (item.unit === mediaUnit && item.title === "Alpha")) {
      const query = mediaFilenameQuery ? "?filename=Art%20One.png" : "";
      item.image = `ipfs://${mediaCid}/one.png${query}`;
      if (Array.isArray(item.files)) item.files = item.files.map((file, index) => index === 0 ? { ...file, src: `ipfs://${mediaCid}/two.png`, mime: "image/png" } : file);
      if (mediaVideoFirst) {
        // Main media is a video: image is derived from files[0], as the indexer does without an image field.
        item.image = `ipfs://${mediaCid}/clip.mp4`;
        item.files = [{ src: item.image, mime: "video/mp4", name: "Clip" }];
      } else if (mediaInteractiveIpfs && Array.isArray(item.files)) {
        item.files[1] = { src: `ipfs://${mediaCid}/interactive.html`, mime: "text/html", name: "Interactive" };
        item.files.push({ src: `ipfs://${mediaCid}/model.glb`, mime: "model/gltf-binary", name: "Model" });
        item.files.push({ src: `ipfs://${mediaCid}/file.bin`, mime: "application/octet-stream", name: "File" });
      }
    }
    if (mediaIpfsEverywhere) {
      const [locked, derived] = catalog.collections;
      const unitOf = row => `${row.policyId}416c706861`;
      // Every stored media form is an IPFS reference; only the catalogue units may load it.
      if (item.policyId === locked.policyId && typeof item.title === "string" && !item.asset && !item.kind) Object.assign(item, { logo: `ipfs://${mediaCid}/logo.png`, banner: `ipfs://${mediaCid}/banner.png`, logoUnit: unitOf(locked), bannerUnit: unitOf(locked), mediaOwnerSet: true });
      if (item.policyId === derived.policyId && typeof item.title === "string" && !item.asset && !item.kind) Object.assign(item, { logo: "", banner: "", mediaOwnerSet: false, latestMintImage: `ipfs://${mediaCid}/mint.png` });
      // The stored head has no latestMintUnit yet: only the desk's live lookup carries it (see the desk response).
      if (item.kind === "bid" && item.policyId === locked.policyId && typeof item.label === "string") Object.assign(item, { offerKind: "collection", collectionTitle: locked.title, collectionLogoUnit: unitOf(locked), image: `ipfs://${mediaCid}/logo.png` });
    }
    for (const nested of Object.values(item)) decorate(nested);
  }
  decorate(copy);
  return copy;
}
// Opt-in adversarial presentation variants deliberately decorate response copies
// after NFT catalog filtering, so shared-card token/burned adapters remain testable.
function assetCardStressResponse(value) {
  const copy = structuredClone(value);
  const policy = catalog.collections[0].policyId;
  const alpha = `${policy}416c706861`, bravo = `${policy}427261766f`, delta = `${policy}44656c7461`;
  function decorate(item) {
    if (!item || typeof item !== "object") return;
    if (item.asset?.unit === alpha || (item.asset?.unit === delta && typeof item.soldAt === "string")) item.asset.quantity = "123456789".repeat(8);
    if (item.asset?.unit === bravo) item.asset.quantity = "0";
    for (const nested of Object.values(item)) decorate(nested);
  }
  decorate(copy);
  return copy;
}
const nft = row => row.asset.quantity === "1" && !row.asset.assetName.startsWith("000643b0");
const listed = row => row.priceLovelace !== "0" && Boolean(row.seller);
const missing = { catalog: { listings: [], offers: [], collections: [], sales: [] }, resolved: null, story: { events: [], headline: "No recorded market activity yet." } };
// Isolated read-only fixture: hostile metadata keys must remain ordinary labels.
const traitPolicy = "f".repeat(54) + "42";
const traitCollection = { ...catalog.collections[0], policyId: traitPolicy, title: "Metadata traits", nftCount: 2, assetCount: 2 };
const traitListings = catalog.listings.slice(0, 2).map((row, index) => ({
  ...row, id: `trait-fixture-${index}`, collectionPolicyId: traitPolicy,
  name: index ? "Trait Scout" : "Trait Captain",
  asset: { ...row.asset, policyId: traitPolicy, unit: traitPolicy + row.asset.assetName },
  traits: ["__proto__", "constructor", "toString"].map(trait => ({ trait, value: index ? "Scout" : "Captain" })),
}));

// Opt-in pagination cursor / collection for long virtual-scroll browser QA.
// Keep the normal captured catalog unchanged for the other storefront tests.
const scrollCursor = "d".repeat(56);
const scrollCollections = Array.from({ length: 220 }, (_, index) => ({
  ...catalog.collections[0], policyId: "e".repeat(52) + index.toString(16).padStart(4, "0"),
  title: `Scroll collection ${String(index).padStart(3, "0")}`,
  volumeLovelace: String(1000 - index),
  policyLocked: index < 200,
}));
const scrollCollection = scrollCollections[0];
const scrollListings = Array.from({ length: 125 }, (_, index) => ({
  ...catalog.listings[0], id: `scroll-${index}`, collectionPolicyId: scrollCollection.policyId,
  name: `Scroll asset ${String(index).padStart(3, "0")}`,
  priceLovelace: String((index + 1) * 1_000_000),
  venue: index < 100 ? "aggro" : "tokhun",
  traits: [{ trait: "Rank", value: index < 100 ? "Common" : "Rare" }, { trait: "__proto__", value: "Safe" }],
  asset: { ...catalog.listings[0].asset, policyId: scrollCollection.policyId,
    assetName: index.toString(16).padStart(4, "0"), unit: scrollCollection.policyId + index.toString(16).padStart(4, "0") },
}));
const scrollOffers = Array.from({ length: 125 }, (_, index) => ({
  ...catalog.offers[0], id: `scroll-offer-${index}`, policyId: scrollCollection.policyId,
  amountLovelace: String((1000 - index) * 1_000_000),
  venue: index < 100 ? "aggro" : "tokhun",
}));
// Opt-in 1,500-row desk (30+ pages of 48) for the window feed's DOM and Back budgets.
const longListings = [...scrollListings, ...Array.from({ length: 1375 }, (_, offset) => {
  const index = 125 + offset;
  return {
    ...scrollListings[0], id: `scroll-${index}`, name: `Scroll asset ${String(index).padStart(3, "0")}`,
    priceLovelace: String((index + 1) * 1_000_000), venue: "aggro",
    asset: { ...scrollListings[0].asset, assetName: index.toString(16).padStart(4, "0"), unit: scrollCollection.policyId + index.toString(16).padStart(4, "0") },
  };
})];
const longOffers = [...scrollOffers, ...Array.from({ length: 1375 }, (_, offset) => ({
  ...scrollOffers[0], id: `scroll-offer-${125 + offset}`, amountLovelace: String((2000 - 125 - offset) * 100_000), venue: "aggro",
}))];
// Opt-in 1,500 collections for the all-collections feed (the `long` browse mode).
const longCollections = [...scrollCollections, ...Array.from({ length: 1280 }, (_, offset) => {
  const index = 220 + offset;
  return {
    ...scrollCollections[0], policyId: "e".repeat(52) + index.toString(16).padStart(4, "0"),
    title: `Scroll collection ${String(index).padStart(3, "0")}`, volumeLovelace: String(2000 - index), policyLocked: false,
  };
})];
// Opt-in 1,000 unlisted holdings and 1,000 asks for one wallet page (the `wallet` browse mode).
const walletPolicy = "9".repeat(52) + "aaaa";
const walletUnit = index => walletPolicy + index.toString(16).padStart(4, "0");
const longHoldings = Array.from({ length: 1000 }, (_, index) => ({ unit: walletUnit(index), policyId: walletPolicy, assetName: index.toString(16).padStart(4, "0"), name: `Held asset ${String(index).padStart(3, "0")}`, quantity: "1" }));
const longWalletListings = Array.from({ length: 1000 }, (_, index) => ({
  ...catalog.listings[0], id: `wallet-ask-${index}`, utxo: { txHash: (index + 1).toString(16).padStart(64, "0"), index: 0 }, seller, name: `Wallet ask ${String(index).padStart(3, "0")}`,
  priceLovelace: String((index + 1) * 1_000_000), venue: "aggro",
  asset: { ...catalog.listings[0].asset, policyId: walletPolicy, assetName: index.toString(16).padStart(4, "0") + "00", unit: walletUnit(index) + "00" },
}));
// Favorites: any unit in this policy resolves to an ask, so a test can save the book's maximum.
const favoritePolicy = "8".repeat(56);
const favoriteListing = unit => ({
  ...catalog.listings[0], id: `favorite-${unit.slice(56)}`, name: `Favorite ${unit.slice(56)}`, collectionPolicyId: favoritePolicy,
  asset: { ...catalog.listings[0].asset, policyId: favoritePolicy, assetName: unit.slice(56), unit },
});
let longDesk = false;
let longWallet = false;

// Cursor pages exercise the same public card contract without changing the
// captured legacy drawer response. Opt-in long history spans more than 200 rows.
function activityCard(row) {
  const collection = catalog.collections.find(item => item.policyId === row.policyId);
  const asset = catalog.listings.find(item => item.asset.unit === row.unit);
  const amount = row.label.match(/₳([\d.]+)/)?.[1];
  return { ...row, title: asset?.name ?? collection?.title ?? "Unknown asset",
    collectionTitle: collection?.title ?? "", offerKind: row.unit ? "asset" : "collection",
    amountLovelace: amount ? String(Math.round(Number(amount) * 1_000_000)) : undefined };
}
const activityKinds = ["list", "sale", "update-price", "unlist", "bid", "accept", "reject", "cancel"];
const historyAt = Date.now();
const buildHistory = length => Array.from({ length }, (_, index) => {
  const source = activityCard(activity[index % activity.length]);
  const collectionOffer = index % 8 === 4;
  const listing = catalog.listings[index % catalog.listings.length];
  return { ...source, id: `history-${String(index).padStart(4, "0")}`, kind: activityKinds[index % 8],
    label: collectionOffer ? "Collection offer ₳123.456789" : `History asset ${index}`,
    at: historyAt - Math.floor(index / 2) * 60_000, title: collectionOffer ? "Aggro Heroes" : `History asset ${index}`,
    collectionTitle: "Aggro Heroes", policyId: catalog.collections[0].policyId,
    offerKind: collectionOffer ? "collection" : "asset", unit: collectionOffer ? undefined : listing.asset.unit,
    href: collectionOffer ? `/collections/cardano/${catalog.collections[0].policyId}` : `/asset/cardano/${listing.asset.unit}`,
    amountLovelace: "123456789", previousAmountLovelace: index % 8 === 2 ? "234567891" : undefined,
    venue: ["aggro", "jpg-v2", "jpg-v3", "tokhun"][index % 4], image: index === 7 ? "" : source.image };
});
const historyActivity = buildHistory(245);
// 30 pages of 48 and then some, for window-feed budgets.
const longActivity = buildHistory(1_500);
function activityPage(query) {
  const chain = query.get("chain");
  const venue = query.get("venue");
  const limit = Number(query.get("limit") ?? 36);
  if ((chain && !["cardano", "midnight"].includes(chain)) || (venue && !["aggro", "jpg-v2", "jpg-v3", "tokhun", "wayup", "crashr", "jamonbread", "cnftio", "genesishouse", "flipr", "tokenriot", "spacebudz"].includes(venue)) || !Number.isInteger(limit) || limit < 1 || limit > 100) throw new Error("Invalid activity filter.");
  const rows = (activityMode === "empty" ? [] : activityMode === "history" ? historyActivity : activityMode === "long" ? longActivity : activity.map(activityCard))
    .filter(row => (!chain || (row.chain ?? "cardano") === chain) && sameVenue(row.venue, venue))
    .sort((a, b) => b.at - a.at || a.id.localeCompare(b.id));
  let cursor;
  if (query.has("cursor")) {
    cursor = JSON.parse(Buffer.from(query.get("cursor"), "base64url").toString("utf8"));
    if (!Number.isFinite(cursor.at) || typeof cursor.id !== "string" || cursor.chain !== chain || cursor.venue !== venue) throw new Error("Invalid cursor.");
  }
  const rest = cursor ? rows.filter(row => row.at < cursor.at || (row.at === cursor.at && row.id > cursor.id)) : rows;
  const items = rest.slice(0, limit);
  const last = items.at(-1);
  return { items, nextCursor: rest.length > limit ? Buffer.from(JSON.stringify({ at: last.at, id: last.id, chain, venue })).toString("base64url") : null };
}

const sameVenue = (value, venue) => !venue || value === venue || (["jpg-v2", "jpg-v3"].includes(value) && ["jpg-v2", "jpg-v3"].includes(venue));
const money = (a, b) => BigInt(a ?? "0") < BigInt(b ?? "0") ? -1 : BigInt(a ?? "0") > BigInt(b ?? "0") ? 1 : 0;
function browseCollections(rows, query) {
  const needle = (query.get("q") ?? "").trim().toLowerCase();
  const policy = query.get("policy") ?? "all";
  const sign = query.get("dir") === "asc" ? 1 : -1;
  const sort = query.get("sort") ?? "volume";
  return rows.filter(row => (!needle || [row.title, row.description, row.policyId].some(value => value?.toLowerCase().includes(needle))) &&
    (policy === "all" || row.policyLocked === (policy === "locked")))
    .sort((a, b) => (sort === "title" ? a.title.localeCompare(b.title) : money(sort === "floor" ? a.floorLovelace : a.volumeLovelace, sort === "floor" ? b.floorLovelace : b.volumeLovelace)) * sign || a.policyId.localeCompare(b.policyId));
}
function browseAssets(rows, query) {
  const needle = (query.get("q") ?? "").trim().toLowerCase();
  const traits = JSON.parse(query.get("traits") || "[]");
  const sign = query.get("dir") === "desc" ? -1 : 1;
  const sort = query.get("sort") ?? "price";
  return rows.filter(row => sameVenue(row.venue, query.get("venue")) && (!needle || [row.name, row.venue, row.asset.unit, row.asset.assetName].some(value => value.toLowerCase().includes(needle))) && traits.every(trait => row.traits?.some(t => t.trait === trait.trait && t.value === trait.value)))
    .sort((a, b) => (sort === "name" ? a.name.localeCompare(b.name) : money(a.priceLovelace, b.priceLovelace)) * sign || a.id.localeCompare(b.id));
}

/** Realistic protocol facts: a live tip with large slots, a merged JPG Store pair and two disabled venues. */
function protocolOverview() {
  const sales = (count, ada) => ({ count, volumeLovelace: String(BigInt(ada) * 1_000_000n) });
  const liquidity = (listingCount, d1, d7, d30) => ({ listingCount, sales: { "1d": d1, "7d": d7, "30d": d30 } });
  const none = sales(0, 0);
  const profile = (id, role, paymentHash, actions) => ({ id, role, paymentHash, actions });
  const venue = (name, status, actions, profiles, liquidityRow) => ({ venue: name, status, actions, profiles, liquidity: liquidityRow });
  const observedAt = new Date(Date.now() - 12_000).toISOString();
  // 24 h of 15-minute samples: coverage climbs with a few catch-up bursts; a handful of samples are missing.
  const history = Array.from({ length: 96 }, (_, i) => {
    const at = new Date(Date.now() - (95 - i) * 900_000).toISOString();
    if ([20, 21, 22, 57, 71].includes(i)) return { at, observedSlot: null, coveredSlot: null, stableTargetSlot: null, distanceSlots: null };
    const target = 163_448_752 - (95 - i) * 900;
    const distance = Math.round(1752 + 2600 * Math.abs(Math.sin(i / 9)) * (i < 60 ? 1 : 0.35) + (i % 7) * 40);
    return { at, observedSlot: String(target + 2160), coveredSlot: String(target - distance), stableTargetSlot: String(target), distanceSlots: String(distance) };
  });
  return {
    generatedAt: new Date().toISOString(),
    chains: [{
      chain: "cardano",
      network: "mainnet",
      tip: { status: "ok", observedSlot: "163450912", observedAt, stableTargetSlot: "163448752", coveredSlot: "163447000", distanceSlots: "1752", stabilitySlots: 2160, history },
      venues: [
        venue("aggro", "pending", [], [], liquidity(42, sales(1, 120), sales(6, 900), sales(21, 4200))),
        venue("jpg-v2", "pending", ["buy", "unlist", "migrate"], [profile("jpg-v2-ask", "ask", "a".repeat(56), ["buy", "unlist", "migrate"])], liquidity(5000, sales(40, 6000), sales(260, 41000), sales(900, 160000))),
        venue("jpg-v3", "pending", ["buy", "unlist"], [profile("jpg-v3-ask", "ask", "b".repeat(56), ["buy", "unlist"])], liquidity(1200, sales(12, 900), sales(80, 7000), sales(300, 28000))),
        venue("wayup", "pending", ["buy", "unlist", "acceptOffer"], [profile("wayup-ask", "ask", "c".repeat(56), ["buy", "unlist", "acceptOffer"])], liquidity(310, none, sales(4, 300), sales(18, 1500))),
        venue("flipr", "pending", ["buy"], [profile("flipr-v2-ask", "ask", "d".repeat(56), ["buy"])], liquidity(20, none, none, sales(2, 90))),
        venue("jamonbread", "pending", ["buy", "cancelOffer"], [profile("jamonbread-ib", "ask", "e".repeat(56), ["buy"])], liquidity(15, none, sales(1, 40), sales(3, 120))),
        venue("crashr", "disabled", [], [profile("crashr-ask", "ask", "f".repeat(56), [])], liquidity(0, none, none, none)),
        venue("tokhun", "disabled", [], [profile("tokhun-ask", "ask", "1".repeat(56), [])], liquidity(0, none, none, none)),
        venue("cnftio", "pending", ["buy"], [profile("cnftio-v3", "ask", "2".repeat(56), ["buy"])], liquidity(8, none, none, sales(1, 55))),
        venue("genesishouse", "pending", ["buy"], [profile("genesishouse-v4", "ask", "3".repeat(56), ["buy"])], liquidity(3, none, none, none)),
        venue("tokenriot", "pending", ["buy"], [profile("tokenriot-market", "market", "4".repeat(56), ["buy"])], liquidity(2, none, none, none)),
      ],
    }],
  };
}

function fixtureRelease() {
  const script = (fill, address) => ({ cbor: "", hash: fill.repeat(56), address, language: "PlutusV3" });
  return {
    id: "release-2026-11",
    network: "mainnet",
    seed: "seed",
    blueprintSha256: "9".repeat(64),
    serviceAddress: "addr1service",
    scripts: { ask: script("7", "addr1ask"), bid: script("8", "addr1bid"), registry: script("6", "addr1registry") },
  };
}

function send(res, status, body) {
  res.writeHead(status, { "content-type": "application/json", "cache-control": "no-store" });
  const decorated = mediaEnabled ? mediaResponse(body) : body;
  res.end(JSON.stringify(nativeValueResponse(assetCardStressEnabled ? assetCardStressResponse(decorated) : decorated)));
}
async function body(req) {
  let value = "";
  for await (const chunk of req) { value += chunk; if (value.length > 1_000_000) throw new Error("Fixture request exceeds its limit."); }
  return value ? JSON.parse(value) : {};
}

const server = createServer(async (req, res) => {
  res.setHeader("Access-Control-Allow-Origin", req.headers.origin ?? "*");
  res.setHeader("Access-Control-Allow-Methods", "GET, POST, OPTIONS");
  res.setHeader("Access-Control-Allow-Headers", "Content-Type, Accept");
  if (req.method === "OPTIONS") { res.writeHead(204); res.end(); return; }
  try {
    const url = new URL(req.url, origin);
    const path = decodeURIComponent(url.pathname);
    const parts = path.split("/").filter(Boolean);
    if (path === "/healthz") return send(res, 200, { ok: true, fixture: true });
    if (path === "/__fixture/asset-card-stress" && req.method === "POST") {
      assetCardStressEnabled = (await body(req)).enabled === true;
      return send(res, 200, { enabled: assetCardStressEnabled });
    }
    if (path === "/__fixture/policy" && req.method === "POST") {
      const input = await body(req);
      if (!["captured", "locked", "open", "scheduled", "unknown"].includes(input.mode)) {
        return send(res, 400, { error: "Invalid fixture policy mode." });
      }
      policyMode = input.mode;
      return send(res, 200, { mode: policyMode });
    }
    if (path === "/__fixture/failures" && req.method === "POST") {
      const input = await body(req);
      failures = Array.isArray(input.paths) ? input.paths.filter(item => typeof item === "string" && item.startsWith("/")).slice(0, 20) : [];
      return send(res, 200, { paths: failures });
    }
    if (path === "/__fixture/release" && req.method === "POST") {
      releaseVisible = (await body(req)).visible === true;
      return send(res, 200, { visible: releaseVisible });
    }
    if (path === "/__fixture/browse" && req.method === "POST") {
      const input = await body(req);
      largeCatalog = input.large === true;
      longDesk = input.long === true;
      longWallet = input.wallet === true;
      return send(res, 200, { large: largeCatalog, long: longDesk, wallet: longWallet });
    }
    if (path === "/__fixture/activity" && req.method === "POST") {
      const input = await body(req);
      activityMode = ["history", "long", "empty"].includes(input.mode) ? input.mode : "captured";
      return send(res, 200, { mode: activityMode });
    }
    if (path === "/__fixture/media" && req.method === "POST") {
      const input = await body(req);
      mediaEnabled = input.enabled === true;
      mediaFilenameQuery = mediaEnabled && input.filenameQuery === true;
      mediaInteractiveIpfs = mediaEnabled && input.interactiveIpfs === true;
      mediaIpfsEverywhere = mediaEnabled && input.ipfsEverywhere === true;
      mediaVideoFirst = mediaEnabled && input.videoFirst === true;
      return send(res, 200, { enabled: mediaEnabled });
    }
    const assetFile = path.match(/^\/ipfs\/asset\/([0-9a-f]+)\/files\/(\d+)(\/.*)?$/);
    if (assetFile) {
      // Mirrors the API files route for the media QA asset: files are addressed by their catalogue position.
      if (assetFile[1] !== mediaUnit) { res.writeHead(404, { "cache-control": "no-store" }); return res.end(); }
      const demo = (mediaVideoFirst ? { 0: ["tone.wav", "audio/wav"] } : { 1: ["interactive.html", "text/html"], 2: ["tone.wav", "audio/wav"] })[assetFile[2]];
      if (demo && (assetFile[2] === "2" ? assetFile[3] === undefined : true)) {
        res.writeHead(200, { "content-type": demo[1], "cache-control": "public, max-age=60", "access-control-allow-origin": "*" });
        return res.end(await readFile(new URL(`../public/demo/${demo[0]}`, import.meta.url)));
      }
      res.writeHead(200, { "content-type": "image/svg+xml", "cache-control": "public, max-age=60", "access-control-allow-origin": "*" });
      return res.end(`<svg xmlns="http://www.w3.org/2000/svg" width="384" height="384"><rect width="384" height="384" fill="#0ea5e9"/></svg>`);
    }
    const assetMedia = path.match(/^\/ipfs\/asset\/([0-9a-f]+)\/(thumb256|thumb512|large|still|original)$/);
    if (assetMedia) {
      // Mirrors the API route: catalogued image units serve bytes, everything else is a no-store 404.
      if (!mediaEnabled || (assetMedia[1] !== mediaUnit && !(mediaIpfsEverywhere && catalog.collections.some(row => assetMedia[1] === `${row.policyId}416c706861`)))) { res.writeHead(404, { "cache-control": "no-store", "access-control-allow-origin": "https://aggro.pro" }); return res.end(); }
      res.writeHead(200, { "content-type": "image/svg+xml", "cache-control": "public, max-age=60", "access-control-allow-origin": "https://aggro.pro" });
      return res.end(`<svg xmlns="http://www.w3.org/2000/svg" width="384" height="384"><rect width="384" height="384" fill="#7c3aed"/><text x="12" y="40" fill="#fff">${assetMedia[2]}</text></svg>`);
    }
    if (failures.some(prefix => path.startsWith(prefix))) return send(res, 503, { error: "Public API fixture is temporarily unavailable." });
    if (path === "/config") return send(res, 200, { network: "mainnet", networkMagic: 764824073, storefrontOrigin: "https://aggro.pro", apiOrigin: origin, tradingAvailable: false, release: releaseVisible ? fixtureRelease() : null });
    if (path === "/protocol") return send(res, 200, protocolOverview());
    if (path === "/home") return send(res, 200, catalog);
    const sitemapKeys = [...new Set([...catalog.collections.map(row => `collection:${row.policyId}`), ...catalog.listings.filter(nft).map(row => `asset:${row.asset.unit}`)])].sort();
    if (path === "/sitemap/ranges") return send(res, 200, { ranges: ["asset:", "collection:"].flatMap(prefix => {
      const keys = sitemapKeys.filter(key => key.startsWith(prefix));
      return keys.length ? [{ after: "", through: keys.at(-1) }] : [];
    }) });
    if (path === "/sitemap/page") return send(res, 200, { entries: sitemapKeys.filter(key => key.split(":")[0] === url.searchParams.get("through")?.split(":")[0] && key > (url.searchParams.get("after") ?? "") && key <= url.searchParams.get("through")).map(key => ({ key })) });
    if (path === "/listings/page" || path === "/sales/page") {
      const query = url.searchParams;
      const sale = path === "/sales/page";
      const asOf = Number(query.get("asOf") || Date.now());
      const from = Number(query.get("from") || 0);
      const needle = (query.get("q") || "").trim().toLowerCase();
      const venue = query.get("venue");
      const time = row => Date.parse(sale ? row.soldAt : row.listedAt) || 0;
      const rows = (query.get("chain") === "midnight" ? [] : sale ? catalog.sales : catalog.listings.filter(listed).filter(nft))
        .filter(row => time(row) >= from && time(row) <= asOf)
        .filter(row => !venue || row.venue === venue || (["jpg-v2", "jpg-v3"].includes(venue) && ["jpg-v2", "jpg-v3"].includes(row.venue)))
        .filter(row => !needle || [row.id, row.name, row.asset.unit, row.collectionPolicyId].some(value => value?.toLowerCase().includes(needle)))
        .sort((a, b) => time(b) - time(a) || a.id.localeCompare(b.id));
      // Offset tokens here belong only to the loopback UI fixture; production
      // keyset semantics and scope validation have PostgreSQL integration tests.
      const offset = Number(query.get("cursor") || 0);
      const limit = Math.min(100, Number(query.get("limit") || 36));
      const nextCursor = rows.length > offset + limit ? String(offset + limit) : null;
      return send(res, 200, { items: rows.slice(offset, offset + limit), nextCursor, hasMore: nextCursor !== null, asOf });
    }
    if (path === "/listings") return send(res, 200, catalog.listings.filter(listed).filter(nft));
    if (path === "/offers") return send(res, 200, catalog.offers);
    if (path === "/rates/ada-usd") return send(res, 200, { usdPerAda: 0.5 });
    if (path === "/activity/page") return send(res, 200, activityPage(url.searchParams));
    if (path === "/activity") return send(res, 200, (activityMode === "history" ? historyActivity : activityMode === "empty" ? [] : activity).filter(row => (!url.searchParams.get("unit") || row.unit === url.searchParams.get("unit")) && (!url.searchParams.get("policy") || row.policyId === url.searchParams.get("policy"))));
    if (path === "/collections" && req.method === "GET") {
      const after = url.searchParams.get("after") ?? "";
      const limit = Math.min(500, Math.max(1, Number(url.searchParams.get("limit") ?? 100)));
      if (url.searchParams.has("sort")) {
        const rows = browseCollections(longDesk ? longCollections : largeCatalog ? scrollCollections : catalog.collections, url.searchParams);
        const offset = Number(url.searchParams.get("offset") ?? 0);
        return send(res, 200, rows.slice(offset, offset + limit));
      }
      if (after === scrollCursor) return send(res, 200, scrollCollections.slice(0, limit));
      return send(res, 200, catalog.collections.filter(row => row.policyId > after).sort((a, b) => a.policyId.localeCompare(b.policyId)).slice(0, limit));
    }
    if (path === "/collections/batch" && req.method === "POST") {
      const input = await body(req);
      return send(res, 200, { collections: catalog.collections.filter(row => input.policyIds?.includes(row.policyId)) });
    }
    if (parts[0] === "collections" && parts[1] === "cardano" && req.method === "GET") {
      let collection = parts[2] === scrollCollection.policyId ? scrollCollection : parts[2] === traitPolicy ? traitCollection : catalog.collections.find(row => row.policyId === parts[2]);
      if (!collection) return send(res, 200, parts[3] === "desk" ? { collection: null, listings: [], offers: [], sales: [], latestMintImage: "", hasMore: false } : { policyId: parts[2], chain: "cardano", title: "", description: "", logo: "", banner: "", socials: {}, ownerAddress: "", nftCount: 0, royaltyBps: 0, revision: 0 });
      // Only the captured Heroes header changes; catalog defaults reset between tests.
      if (collection.policyId === catalog.collections[0].policyId && policyMode !== "captured") {
        collection = {
          ...collection,
          policyLocked: policyMode === "unknown" ? undefined : policyMode === "locked",
          policyExpiresAt: policyMode === "scheduled" ? "2099-07-18T14:23:45Z" : undefined,
        };
      }
      if (parts[3] === "mint-image") return send(res, 200, { image: "" });
      if (parts[3] === "desk") {
        const allRows = (parts[2] === scrollCollection.policyId ? (longDesk ? longListings : scrollListings) : parts[2] === traitPolicy ? traitListings : catalog.listings.filter(row => row.collectionPolicyId === parts[2])).filter(nft);
        const rows = url.searchParams.has("view") ? browseAssets([...allRows], url.searchParams) : allRows;
        const offers = (parts[2] === scrollCollection.policyId ? (longDesk ? longOffers : scrollOffers) : catalog.offers.filter(row => row.policyId === parts[2])).filter(row => row.kind === "collection" && sameVenue(row.venue, url.searchParams.get("venue")));
        // Assets page by an opaque keyset cursor as the Go desk does (#267); offers by offset.
        const cursor = url.searchParams.get("cursor");
        if (cursor !== null && (url.searchParams.has("offset") || !/^k[0-9a-z]+$/.test(cursor))) return send(res, 400, { error: "Invalid desk cursor." });
        const offset = cursor !== null ? parseInt(cursor.slice(1), 36) : Number(url.searchParams.get("offset") ?? 0);
        const limit = Number(url.searchParams.get("limit") ?? 50);
        const facets = new Map();
        for (const row of allRows) for (const trait of row.traits ?? []) {
          if (["Collection", "Name", "Policy"].includes(trait.trait) || !trait.value) continue;
          if (!facets.has(trait.trait)) facets.set(trait.trait, new Set());
          facets.get(trait.trait).add(trait.value);
        }
        return send(res, 200, { collection, listings: rows.slice(offset, offset + limit), offers: offers.slice(offset, offset + limit), sales: catalog.sales.filter(row => row.collectionPolicyId === parts[2]), ...(mediaIpfsEverywhere && parts[2] === catalog.collections[1].policyId ? { latestMintImage: `ipfs://${mediaCid}/mint.png`, latestMintUnit: `${parts[2]}416c706861` } : { latestMintImage: "" }), hasMore: rows.length > offset + limit || offers.length > offset + limit,
          hasMoreAssets: rows.length > offset + limit, hasMoreOffers: offers.length > offset + limit,
          ...(rows.length > offset + limit ? { nextAssetCursor: `k${(offset + limit).toString(36)}` } : {}),
          facets: [...facets].map(([trait, values]) => ({ trait, values: [...values].sort() })).sort((a, b) => a.trait.localeCompare(b.trait)) });
      }
      return send(res, 200, collection);
    }
    if (path === "/assets/batch" && req.method === "POST") {
      const input = await body(req);
      const rows = (input.assets ?? []).flatMap(ref => ref.chain === "cardano" && ref.unit?.startsWith(favoritePolicy) ? [favoriteListing(ref.unit)] : ref.chain === "cardano" && assets[ref.unit]?.resolved ? [assets[ref.unit].resolved.listing] : []);
      const policies = new Set(rows.map(row => row.collectionPolicyId));
      return send(res, 200, { listings: rows, collections: catalog.collections.filter(row => policies.has(row.policyId)) });
    }
    if (parts[0] === "assets" && parts[1] === "cardano") {
      if (parts[3] === "owner" && nativeValueQA && [rawOrderUnit,rawOfferUnit,...rawPeerUnits].includes(parts[2])) return send(res, 200, { address: null, stakeAddress: null });
      if (parts[3] === "owner") return send(res, 200, assets[parts[2]]?.resolved ? { address: seller, stakeAddress: stake } : { address: null, stakeAddress: null });
      return send(res, 200, assets[parts[2]] ?? missing);
    }
    if (parts[0] === "wallet" && parts[1] === "cardano") {
      if (ownerCancel && url.searchParams.get("address") === ownerCancel.owner) {
        if (parts[2] === "listings") return send(res, 200, ownerCancel.listings);
        if (parts[2] === "offers") return send(res, 200, ownerCancel.offers);
        if (parts[2] === "holdings") return send(res, 200, { assets: [], addresses: [ownerCancel.owner], stakeAddress: null });
      }
      if (parts[2] === "offers") return send(res, 200, []);
      if (parts[2] === "listings") return send(res, 200, longWallet ? longWalletListings : catalog.listings.filter(listed).filter(nft).filter(row => row.seller === seller));
      if (parts[2] === "holdings") return send(res, 200, { assets: longWallet ? longHoldings : [holding], addresses: [seller], stakeAddress: stake });
    }
    if (path === "/search") {
      const needle = (url.searchParams.get("q") ?? "").trim().toLowerCase();
      const collections = catalog.collections.filter(row => row.title.toLowerCase().includes(needle) || row.policyId.includes(needle)).map(row => ({ kind: "collection", title: row.title, hint: row.policyId.slice(0, 8), href: `/collections/cardano/${row.policyId}` }));
      const listings = catalog.listings.filter(nft).filter(row => row.name.toLowerCase().includes(needle) || row.asset.unit.includes(needle)).map(row => ({ kind: "asset", title: row.name, hint: row.asset.unit.slice(-8), href: `/asset/cardano/${row.asset.unit}` }));
      return send(res, 200, [...collections, ...listings].slice(0, 12));
    }
    if (parts[0] === "transactions" || parts[0] === "chain") return send(res, 503, { error: "Transaction tests require the real Go API." });
    return send(res, 404, { error: "Fixture route is unavailable." });
  } catch {
    send(res, 400, { error: "Invalid fixture request." });
  }
});
server.listen(port, "127.0.0.1", () => console.log(`Public API fixture listening at ${origin}`));
for (const signal of ["SIGTERM", "SIGINT"]) process.on(signal, () => server.close(() => process.exit(0)));
