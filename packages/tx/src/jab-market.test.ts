// @vitest-environment node
import { readFileSync } from "node:fs";
import { Data, DatumHash } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import {
  JAB_INSTANT_BUY_HASH, JAB_OFFER_HASH, JAB_STAKE_HASHES, JAB_TREASURY_HASH, JAB_TREASURY_POLICY,
  decodeJabInstantBuyDatum, decodeJabOfferDatum, jabAddressData, jabAddressFromBech32, jabAddressToBech32,
  jabOrderAddressMatches, jabRedeemer, jabTreasuryAddressIsValid, jabWithdrawalData,
  parseJabInstantBuyDatum, parseJabOfferDatum, planJabAcceptOffer, planJabBuy,
  type JabAddress, type JabInstantBuyDatum, type JabOfferDatum, type JabWithdrawal,
} from "./jab-market.ts";

const c = (index: number, fields: readonly Data.Data[] = []) => new Data.Constr({ index: BigInt(index), fields });
const key = (value: string): JabAddress => ({ payment: { kind: "key", hash: value.repeat(28) }, stake: null });
const token = (value: string, count = 5n): JabWithdrawal => ({ kind: "token", policyId: value.repeat(28), count });
const owner = key("11");
const unit = "aa".repeat(28) + "01";
function datum(price = 10_000_000n): JabInstantBuyDatum {
  return { seller: { ...owner, stake: { kind: "key", hash: "22".repeat(28) } }, listingMarket: token("33"), listingAffiliate: null, price, royalty: null };
}
function data(d = datum()): Data.Constr {
  return c(0, [jabAddressData(d.seller), jabWithdrawalData(d.listingMarket), d.listingAffiliate ? c(0, [jabWithdrawalData(d.listingAffiliate)]) : c(1), d.price, d.royalty ? c(0, [c(0, [d.royalty.bps, jabWithdrawalData(d.royalty.withdrawal)])]) : c(1)]);
}
function offer(d = datum()): JabOfferDatum {
  const { seller: offeror, ...rest } = d;
  return { ...rest, offeror, wanted: { kind: "collection", policyId: "aa".repeat(28) } };
}
function offerData(d = offer()): Data.Constr {
  const source = data({ ...d, seller: d.offeror }).fields;
  const wanted = d.wanted.kind === "collection" ? c(1, [Uint8Array.from(Buffer.from(d.wanted.policyId, "hex"))]) : c(0, [c(0, [Uint8Array.from(Buffer.from(d.wanted.policyId, "hex")), Uint8Array.from(Buffer.from(d.wanted.assetName, "hex"))])]);
  return c(0, [...source.slice(0, 4), wanted, source[4]!]);
}
const buy = (d = datum(), amount = 2_000_000n) => planJabBuy({ datum: d, inputLovelace: amount, inputAssets: [{ unit, quantity: "1" }] });
const fill = (d = offer()) => planJabAcceptOffer({ datum: d, inputLovelace: d.price + 2_000_000n, inputAssets: [], selectedAsset: { policyId: "aa".repeat(28), assetName: "01" }, walletSellerAddress: jabAddressToBech32(key("44")) });

type Witness = { txHash: string; kind: "buy" | "offer"; validContract: boolean; scriptHash: string; datumHash: string; normalizedDatumHash: string; datumCbor: string; redeemerCbor: string; input: { address: string; lovelace: string; assets: { unit: string; quantity: string }[] }; outputs: { address: string; lovelace: string; assets: { unit: string; quantity: string }[] }[] };
const witnesses = (JSON.parse(readFileSync("packages/tx/test-fixtures/jab-mainnet-witnesses.json", "utf8")) as { witnesses: Witness[] }).witnesses;

describe("JOB V2 observed ABI and authenticated datum fixtures", () => {
  it.each(witnesses)("decodes exact mainnet datum $txHash", (w) => {
    expect(w.validContract).toBe(true);
    expect(DatumHash.toHex(Data.hashData(Data.fromCBORHex(w.datumCbor)))).toBe(w.datumHash);
    expect(w.normalizedDatumHash).toBe(w.datumHash);
    expect(jabOrderAddressMatches(w.input.address, w.kind)).toBe(true);
    const decoded = w.kind === "buy" ? decodeJabInstantBuyDatum(w.datumCbor) : decodeJabOfferDatum(w.datumCbor);
    expect(decoded).not.toBeNull();
    expect(w.scriptHash).toBe(w.kind === "buy" ? JAB_INSTANT_BUY_HASH : JAB_OFFER_HASH);
    if (w.kind === "buy" && !w.redeemerCbor.startsWith("d87a")) {
      const plan = planJabBuy({ datum: decoded as JabInstantBuyDatum, inputLovelace: BigInt(w.input.lovelace), inputAssets: w.input.assets });
      expect(w.outputs.some((out) => out.address === plan.sellerAddress && BigInt(out.lovelace) >= plan.sellerLovelace)).toBe(true);
    }
  });
  it("uses Accept C0[[]] and Cancel C1[] instead of generic market redeemers", () => {
    expect(jabRedeemer.accept()).toEqual(c(0, [[]]));
    expect(jabRedeemer.cancel()).toEqual(c(1));
    expect(witnesses.find((w) => w.txHash.startsWith("e4b13f"))?.redeemerCbor).toBe(Data.toCBORHex(jabRedeemer.accept()));
    expect(witnesses.filter((w) => w.redeemerCbor === Data.toCBORHex(jabRedeemer.cancel()))).toHaveLength(2);
  });
});

describe("JOB V2 exact datum decoding", () => {
  it("roundtrips full key and script stake addresses without conflating stake ownership", () => {
    for (const stake of [null, { kind: "key" as const, hash: "22".repeat(28) }, { kind: "script" as const, hash: "33".repeat(28) }]) {
      const d = { ...datum(), seller: { ...owner, stake } };
      const parsed = decodeJabInstantBuyDatum(Data.toCBORHex(data(d)));
      expect(parsed).toEqual(d);
      expect(jabAddressFromBech32(jabAddressToBech32(d.seller))).toEqual(d.seller);
    }
  });
  it.each([
    c(1, data().fields), c(0, data().fields.slice(0, 4)), c(0, [...data().fields, 0n]),
    c(0, [c(0, [c(1, [new Uint8Array(28)]), c(1)]), ...data().fields.slice(1)]),
    c(0, [c(0, [c(0, [new Uint8Array(27)]), c(1)]), ...data().fields.slice(1)]),
    c(0, [c(0, [c(0, [new Uint8Array(28)]), c(0, [c(1, [0x100000000n, 0n, 0n])])]), ...data().fields.slice(1)]),
    c(0, [data().fields[0]!, c(1, [c(0, [new Uint8Array(28), 0n])]), ...data().fields.slice(2)]),
    c(0, [data().fields[0]!, c(1, [c(0, [new Uint8Array(28), -1n])]), ...data().fields.slice(2)]),
    c(0, [data().fields[0]!, c(0, [jabAddressData({ payment: { kind: "script", hash: "33".repeat(28) }, stake: null })]), ...data().fields.slice(2)]),
    c(0, [...data().fields.slice(0, 2), c(1, [0n]), ...data().fields.slice(3)]),
    c(0, [...data().fields.slice(0, 3), 0n, c(1)]),
    c(0, [...data().fields.slice(0, 3), 0x10000000000000000n, c(1)]),
    c(0, [...data().fields.slice(0, 4), c(0, [c(0, [0n, jabWithdrawalData(token("33"))])])]),
    c(0, [...data().fields.slice(0, 4), c(0, [c(0, [10_001n, jabWithdrawalData(token("33"))])])]),
  ])("refuses malformed constructor, lengths, methods, owners and options", (bad) => {
    expect(parseJabInstantBuyDatum(bad)).toBeNull();
    expect(decodeJabInstantBuyDatum(Data.toCBORHex(bad))).toBeNull();
  });
  it("refuses non-CBOR data and trailing CBOR", () => {
    for (const bad of [null, {}, "", " ", "00", "zz", Data.toCBORHex(data()) + "00"]) expect(decodeJabInstantBuyDatum(bad)).toBeNull();
  });
  it("supports asset/collection offers including an empty asset name", () => {
    for (const wanted of [{ kind: "collection" as const, policyId: "aa".repeat(28) }, { kind: "asset" as const, policyId: "aa".repeat(28), assetName: "" }]) {
      const d = { ...offer(), wanted };
      expect(decodeJabOfferDatum(Data.toCBORHex(offerData(d)))).toEqual(d);
    }
    const fields = offerData().fields;
    for (const wanted of [c(2, [new Uint8Array(28)]), c(0, [c(0, [new Uint8Array(28), new Uint8Array(33)])]), c(0, [new Uint8Array(28), new Uint8Array()])]) expect(parseJabOfferDatum(c(0, [...fields.slice(0, 4), wanted, fields[5]!]))).toBeNull();
  });
});

describe("JOB V2 exact settlement", () => {
  it("returns all locked ADA to the full seller address and does not invent an absent affiliate", () => {
    const plan = buy();
    expect(plan.price).toBe(10_000_000n);
    expect(plan.provisionBase).toBe(250_000n);
    expect(plan.sellerLovelace).toBe(11_750_000n);
    expect(plan.sellerAddress).toBe(jabAddressToBech32(datum().seller));
    expect(plan.treasuryLovelace).toBe(150_000n);
    expect(plan.buyerPaymentLovelace).toBe(9_900_000n);
    expect(plan.provisions).toHaveLength(2);
    for (const payment of plan.provisions) expect(jabTreasuryAddressIsValid(payment.address)).toBe(true);
  });
  it("aggregates identical withdrawal datums before constructing new treasuries", () => {
    const job: JabWithdrawal = { kind: "token", policyId: JAB_TREASURY_POLICY, count: 5n };
    const d = { ...datum(), listingMarket: job, listingAffiliate: job, royalty: { bps: 100n, withdrawal: job } };
    const plan = buy(d);
    expect(plan.provisions).toHaveLength(1);
    expect(plan.provisions[0]?.lovelace).toBe(300_000n);
    expect(plan.sellerLovelace).toBe(11_650_000n);
  });
  it("keeps different full withdrawal addresses distinct, even with the same payment key", () => {
    const plan = buy({ ...datum(), listingMarket: { kind: "address", address: key("44") }, listingAffiliate: { kind: "address", address: { ...key("44"), stake: { kind: "key", hash: "55".repeat(28) } } } });
    expect(plan.provisions).toHaveLength(3);
  });
  it("uses payment credential alone for beneficiary self royalties and validates their bounds", () => {
    const self = buy({ ...datum(), royalty: { bps: 600n, withdrawal: { kind: "address", address: owner } } });
    expect(self.royaltyLovelace).toBe(0n);
    expect(self.sellerLovelace).toBe(11_750_000n);
    const external = buy({ ...datum(), royalty: { bps: 600n, withdrawal: { kind: "address", address: key("44") } } });
    expect(external.royaltyLovelace).toBe(600_000n);
    expect(external.sellerLovelace).toBe(11_150_000n);
    expect(() => buy({ ...datum(), royalty: { bps: 9751n, withdrawal: token("55") } })).toThrow(/royalty/);
    expect(() => buy({ ...datum(1_000_001n), royalty: { bps: 1n, withdrawal: token("55") } })).not.toThrow();
  });
  it("uses integer truncation above JS safe integers and the exact 1 ADA boundary", () => {
    expect(() => buy(datum(1_000_000n))).toThrow(/exceed/);
    const edge = buy(datum(1_000_001n));
    expect(edge.provisionBase).toBe(25_000n);
    expect(edge.treasuryLovelace).toBe(105_000n);
    expect(edge.buyerPaymentLovelace).toBe(1_080_001n);
    const large = buy(datum(9_007_199_254_740_993n));
    expect(large.provisionBase).toBe(225_179_981_368_524n);
    expect(large.treasuryLovelace).toBe(67_553_994_410_556n);
    expect(large.sellerLovelace).toBe(8_782_019_275_372_469n);
  });
  it("refuses zero, multiple, fungible or malformed live NFTs and non-mainnet construction", () => {
    for (const inputAssets of [[], [{ unit, quantity: "2" }], [{ unit: "aa", quantity: "1" }], [{ unit, quantity: "1" }, { unit, quantity: "1" }]]) expect(() => planJabBuy({ datum: datum(), inputLovelace: 2_000_000n, inputAssets })).toThrow();
    expect(() => planJabBuy({ datum: datum(), inputLovelace: -1n, inputAssets: [{ unit, quantity: "1" }] })).toThrow();
    expect(() => planJabBuy({ datum: datum(), inputLovelace: 0xffffffffffffffffn, inputAssets: [{ unit, quantity: "1" }] })).toThrow(/coin range/);
    expect(() => planJabBuy({ datum: datum(), inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }], network: "preview" })).toThrow(/mainnet/);
  });
  it("returns the offer principal's entire deposit to the offeror and enforces seller net", () => {
    const plan = fill();
    expect(plan.offerorLovelace).toBe(2_000_000n);
    expect(plan.offerorAddress).toBe(jabAddressToBech32(offer().offeror));
    expect(plan.sellerLovelace).toBe(9_850_000n);
    expect(plan.sellerLovelace + plan.treasuryLovelace + plan.offerorLovelace).toBe(12_000_000n);
  });
  it("applies the deployed offeror self royalty rule, not the filling seller's key", () => {
    const self = fill(offer({ ...datum(), royalty: { bps: 600n, withdrawal: { kind: "address", address: owner } } }));
    expect(self.royaltyLovelace).toBe(0n);
    const sellerRoyalty = fill(offer({ ...datum(), royalty: { bps: 600n, withdrawal: { kind: "address", address: key("44") } } }));
    expect(sellerRoyalty.royaltyLovelace).toBe(600_000n);
    expect(sellerRoyalty.sellerLovelace).toBe(9_250_000n);
  });
  it("validates exact offered policy/name, offer funding and wallet recipient", () => {
    const d = { ...offer(), wanted: { kind: "asset" as const, policyId: "aa".repeat(28), assetName: "02" } };
    expect(() => fill(d)).toThrow(/satisfy/);
    const opts = { datum: offer(), inputLovelace: 1n, inputAssets: [], selectedAsset: { policyId: "aa".repeat(28), assetName: "01" }, walletSellerAddress: jabAddressToBech32(key("44")) };
    expect(() => planJabAcceptOffer(opts)).toThrow(/offered price/);
    expect(() => planJabAcceptOffer({ ...opts, inputLovelace: 12_000_000n, inputAssets: [{ unit, quantity: "1" }] })).toThrow(/native assets/);
    expect(() => planJabAcceptOffer({ ...opts, inputLovelace: 12_000_000n, walletSellerAddress: jabAddressToBech32({ payment: { kind: "script", hash: JAB_INSTANT_BUY_HASH }, stake: null }) })).toThrow(/payment-key/);
  });
  it("pins treasury script and accepted script stake instead of an enterprise discovery address", () => {
    for (const stake of JAB_STAKE_HASHES) expect(jabTreasuryAddressIsValid(jabAddressToBech32({ payment: { kind: "script", hash: JAB_TREASURY_HASH }, stake: { kind: "script", hash: stake } }))).toBe(true);
    for (const stake of [null, { kind: "key" as const, hash: JAB_STAKE_HASHES[0]! }, { kind: "script" as const, hash: "55".repeat(28) }]) expect(jabTreasuryAddressIsValid(jabAddressToBech32({ payment: { kind: "script", hash: JAB_TREASURY_HASH }, stake }))).toBe(false);
    expect(jabOrderAddressMatches(jabAddressToBech32(owner), "buy")).toBe(false);
  });
});
