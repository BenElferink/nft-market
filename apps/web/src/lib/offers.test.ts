import { describe, expect, it } from "vitest";
import type { Offer } from "@aggro/types";
import {VENUE_ADDRESSES} from "@aggro/types";
import { assetOfferMatches, assetUnit, offersForAsset, offersForCollection } from "./offers";

const policy = "a".repeat(56);

const offer = (overrides: Partial<Offer> = {}): Offer => ({
  id: "o1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  kind: "asset",
  policyId: policy,
  assetName: "416c706861",
  amountLovelace: "70000000",
  offeror: "addr_offeror",
  ...overrides,
});

describe("offersForAsset", () => {
  const asset = { policyId: policy, assetName: "416c706861" };

  it("keeps only matching asset bids and sorts high to low", () => {
    const rows = offersForAsset(
      [
        offer({ id: "low", amountLovelace: "1000000" }),
        offer({ id: "col", kind: "collection", assetName: undefined }),
        offer({ id: "other", assetName: "01" }),
        offer({ id: "high", amountLovelace: "90000000" }),
      ],
      asset,
    );
    expect(rows.map((row) => row.id)).toEqual(["high", "low"]);
  });

  it("does not treat a collection bid as an asset bid", () => {
    expect(assetOfferMatches(offer({ kind: "collection" }), asset)).toBe(false);
    expect(assetUnit(policy, "416c706861")).toBe(`${policy}416c706861`);
  });
});

describe("offersForCollection", () => {
  it("keeps collection bids for one policy, highest first", () => {
    const rows = offersForCollection(
      [
        offer({ id: "asset", kind: "asset", amountLovelace: "90000000" }),
        offer({ id: "low", kind: "collection", assetName: undefined, amountLovelace: "10000000" }),
        offer({
          id: "other",
          kind: "collection",
          assetName: undefined,
          policyId: "b".repeat(56),
          amountLovelace: "80000000",
        }),
        offer({ id: "high", kind: "collection", assetName: undefined, amountLovelace: "35000000" }),
      ],
      policy,
    );
    expect(rows.map((row) => row.id)).toEqual(["high", "low"]);
  });
});


describe("complete Value offer projections",()=>{
 const ref={txHash:"dd".repeat(32),index:0},unit=policy+"41";
 const value:Offer={...offer({kind:"collection",assetName:undefined,marketProfile:"jpg-v2-swap",marketAddress:VENUE_ADDRESSES["jpg-v2"],venue:"jpg-v2",utxo:ref}),marketOrder:{version:1,orderId:"jpg-v2-swap:"+ref.txHash+"#0",network:"mainnet",profile:"jpg-v2-swap",source:{ref,address:VENUE_ADDRESSES["jpg-v2"],datumHash:"ee".repeat(32),value:{lovelace:"10000000"}},makerAuthority:"11".repeat(28),refundAddress:"maker",offered:[],obligations:[{payoutIndex:0,address:"maker",exact:{lovelace:"0",assets:[{unit,quantity:"7"}]},wildcards:[{policyId:policy,quantity:"3"}]}]}};
 it("shows a matching wildcard/raw target on the real asset and collection offer views once per source",()=>{expect(offersForAsset([value,{...value,projectionId:"other"}],{policyId:policy,assetName:"41"})).toHaveLength(1);expect(offersForAsset([value],{policyId:policy,assetName:"42"})).toHaveLength(1);expect(offersForCollection([{...value,kind:"asset",assetName:"41"},value],policy)).toHaveLength(1);});
 it("keeps unrelated policies and changed source identities out of Value matching",()=>{expect(offersForAsset([value],{policyId:"ff".repeat(28),assetName:"41"})).toEqual([]);expect(offersForAsset([{...value,utxo:{...ref,index:1}}],{policyId:policy,assetName:"42"})).toEqual([]);});
});
