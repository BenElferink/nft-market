import vectors from "../../../backend/testdata/parity/settlement-minimums.json";
import { Address, Assets, InlineDatum, TxOut, Data } from "@evolution-sdk/evolution";
import { hexToBytes } from "./hex.ts";
import { normalizeMarketDatum } from "./market-datum.ts";
import { describe, expect, it } from "vitest";
import {
  payTag,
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
  it("preserves a valid empty asset name in Aggro ask and asset-bid datums", () => {
    const ask = askDatum({ sellerVkh: seller, policyId: policy, assetName: "", price: 88_000_000n, stakeHex: null });
    expect(parseAskDatum(Data.fromCBORHex(Data.toCBORHex(ask)))?.assetName).toBe("");
    const bid = bidDatum({ offerorVkh: seller, amount: 88_000_000n, kind: "asset", policyId: policy, assetName: "", stakeHex: null });
    expect(parseBidDatum(Data.fromCBORHex(Data.toCBORHex(bid)))).toMatchObject({ kind: "asset", policyId: policy, assetName: "" });
  });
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

describe("settlement payment reference encoding", () => {
  it.each([0,1,2,3,4,5])("binds the complete nested reference to role %i", role => {
    const encoded=Data.fromCBORHex(Data.toCBORHex(payTag("ac".repeat(32),65535,role)));
    expect(encoded).toEqual(new Data.Constr({index:0n,fields:[new Data.Constr({index:0n,fields:[hexToBytes("ac".repeat(32)),65535n]}),new Data.Constr({index:BigInt(role),fields:[]})]}));
  });
  it.each([["ac",0,0],["ac".repeat(32),-1,0],["ac".repeat(32),65536,0],["ac".repeat(32),0.5,0],["ac".repeat(32),0,-1],["ac".repeat(32),0,6]])("rejects an invalid payment tag", (hash,index,role)=>{
    expect(()=>payTag(String(hash),Number(index),Number(role))).toThrow(/Invalid settlement/);
  });
});

it("keeps the Go settlement minimum vectors equal to actual browser output bytes",()=>{
 for(const vector of vectors) {
  const out=new TxOut.TransactionOutput({address:Address.fromBech32(vector.address),assets:Assets.fromLovelace(BigInt(vector.lovelace)),datumOption:new InlineDatum.InlineDatum({data:payTag("00".repeat(32),65535,vector.role)})});
  expect(TxOut.toCBORHex(out)).toBe(vector.cbor);
  expect((4310n*(160n+BigInt(TxOut.toCBORBytes(out).length))).toString()).toBe(vector.minimum);
 }
});
