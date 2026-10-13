import { Data } from "@evolution-sdk/evolution";
import { hexToBytes } from "./hex.ts";
import { normalizeMarketDatum } from "./market-datum.ts";
import { describe, expect, it } from "vitest";
import {
  askDatum,
  askRedeemer,
  bidDatum,
  bidRedeemer,
  decodeEscrowListingDatum,
  parseAskDatum,
  parseBidDatum,
  parseEscrowListingDatum,
  marketRedeemer,
  cnftioRedeemer,
} from "./plutus-data.ts";

const seller = "aa".repeat(28);
const policy = "bb".repeat(28);
const name = "416c706861";

describe("Aggro Plutus datums", () => {
  it("round-trips an Ask datum", () => {
    const encoded = askDatum({
      sellerVkh: seller,
      policyId: policy,
      assetName: name,
      price: 88_000_000n,
      stakeHex: null,
    });
    const hex = Data.toCBORHex(encoded);
    const parsed = parseAskDatum(Data.fromCBORHex(hex));
    expect(parsed).toMatchObject({
      sellerVkh: seller,
      policyId: policy,
      assetName: name,
      price: 88_000_000n,
      stakeHex: null,
    });
  });

  it("round-trips asset and collection Bid datums", () => {
    const asset = bidDatum({
      offerorVkh: seller,
      amount: 70_000_000n,
      kind: "asset",
      policyId: policy,
      assetName: name,
      stakeHex: null,
    });
    expect(parseBidDatum(asset)).toMatchObject({ kind: "asset", assetName: name, amount: 70_000_000n });
    const collection = bidDatum({
      offerorVkh: seller,
      amount: 35_000_000n,
      kind: "collection",
      policyId: policy,
      stakeHex: null,
    });
    expect(parseBidDatum(collection)).toMatchObject({ kind: "collection", policyId: policy });
  });

  it("uses Aiken constructor indices for redeemers", () => {
    expect(askRedeemer.cancel().index).toBe(0n);
    expect(askRedeemer.update(1n).index).toBe(1n);
    expect(askRedeemer.buy(seller, null).index).toBe(2n);
    expect(bidRedeemer.cancel().index).toBe(0n);
    expect(bidRedeemer.reject().index).toBe(1n);
    expect(bidRedeemer.accept().index).toBe(2n);
    expect(marketRedeemer.cancel().index).toBe(0n);
    expect(marketRedeemer.buy().index).toBe(1n);
    expect(cnftioRedeemer.buy().index).toBe(0n);
  });
});

describe("marketplace CBOR datums", () => {
  it("maps a payout constructor onto listing price JSON", () => {
    const payout = new Data.Constr({
      index: 0n,
      fields: [hexToBytes(seller), 42_000_000n],
    });
    const encoded = new Data.Constr({
      index: 0n,
      fields: [[payout], hexToBytes(seller)],
    });
    const mapped = normalizeMarketDatum(Data.toCBORHex(encoded));
    expect(mapped.price).toBe("42000000");
    expect(mapped.payouts?.[0]?.amount).toBe("42000000");
    expect(mapped.owner).toMatch(/^addr/);
  });

  it("round-trips Flipr / CNFT.io escrow listing datums", () => {
    const encoded = new Data.Constr({
      index: 0n,
      fields: [
        hexToBytes(seller),
        33_000_000n,
        hexToBytes(policy),
        hexToBytes(name),
        hexToBytes(seller),
        0n,
      ],
    });
    const hex = Data.toCBORHex(encoded);
    expect(parseEscrowListingDatum(Data.fromCBORHex(hex))).toEqual({
      sellerVkh: seller,
      price: 33_000_000n,
      policyId: policy,
      assetName: name,
    });
    expect(decodeEscrowListingDatum(hex)?.price).toBe(33_000_000n);
  });
});
