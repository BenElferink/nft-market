import { describe, expect, it } from "vitest";
import { VENUE_ADDRESSES, type Listing, type Offer, type TxIntent } from "@aggro/types";
import { acceptOfferIntent, buyIntent, escrowContribution, intentSettlementAmounts, unlistIntent } from "./intents.ts";

const aggro: Listing = { id: "aggro", chain: "cardano", venue: "aggro", utxo: { txHash: "aa".repeat(32), index: 0 }, name: "Aggro NFT", image: "", seller: "seller", priceLovelace: "100000000", asset: { unit: "ab".repeat(28) + "41", policyId: "ab".repeat(28), assetName: "41", quantity: "1" }, collectionPolicyId: "ab".repeat(28) };
const terms = (seller: string, royalty: string, escrow: string) => ({ payouts: [], sellerLovelace: seller, royaltyLovelace: royalty, venueFeeLovelace: "0", depositLovelace: escrow, escrowLovelace: escrow, nftDepositLovelace: "2000000" });
const jpg: Listing = { ...aggro, id: "jpg", venue: "jpg-v3", marketProfile: "jpg-v3-ask", marketAddress: VENUE_ADDRESSES["jpg-v3"], marketTerms: terms("93000000", "5000000", "3000000") };
const offer: Offer = { id: "offer", chain: "cardano", venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"], utxo: { txHash: "bb".repeat(32), index: 0 }, offeror: "offeror", policyId: aggro.asset.policyId, kind: "asset", assetName: "41", amountLovelace: "100000000" };

describe("atomic market intent accounting", () => {
  it("counts every prepared source escrow and proceeds in a mixed review", () => {
    const intent = buyIntent([{ ...aggro, marketTerms: terms("95000000", "5000000", "4000000") }, jpg]);
    expect(escrowContribution(intent)).toBe(7_000_000n);
    expect(intentSettlementAmounts(intent)).toEqual({ seller: 188_000_000n, royalty: 10_000_000n, venueFee: 0n, nftDeposit: 4_000_000n });
    expect(intent.payouts.filter(row => row.label === "Aggro service fee")).toHaveLength(1);
  });
  it("requires all mixed sources to be prepared before aggregating financial components", () => {
    expect(() => intentSettlementAmounts(buyIntent([aggro, jpg]))).toThrow(/review its live settlement/);
  });
  it("drops stale prepared terms when a cart returns to pure Aggro", () => {
    const stale = { ...aggro, marketTerms: terms("1", "2", "3") };
    const buy = buyIntent([stale]);
    expect(escrowContribution(buy)).toBe(0n);
    expect(intentSettlementAmounts(buy).seller).toBe(100_000_000n);
    expect(buy.build?.action === "buy" && buy.build.listings[0]!.marketTerms).toBeUndefined();
    const unlist = unlistIntent([stale]);
    expect(unlist.build?.action === "unlist" && unlist.build.listings[0]!.marketTerms).toBeUndefined();
    expect(stale.marketTerms).toBeDefined();
  });
  it("keeps an owned same-script JPG source separate from net offer proceeds", () => {
    const source: Listing = { ...aggro, venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"], marketTerms: { ...terms("0", "0", "3000000"), nftDepositLovelace: "0" } };
    const preparedOffer = { ...offer, marketTerms: terms("93000000", "5000000", "100000000") };
    const intent = acceptOfferIntent(preparedOffer, { listing: source });
    expect(intent.aggroService).toBe(false);
    expect(escrowContribution(intent)).toBe(103_000_000n);
    expect(intentSettlementAmounts(intent)).toEqual({ seller: 93_000_000n, royalty: 5_000_000n, venueFee: 0n, nftDeposit: 2_000_000n });
    expect(intent.payouts.some(row => row.label === "Aggro service fee")).toBe(false);
    expect(() => acceptOfferIntent(preparedOffer, { listing: aggro })).toThrow(/cannot be filled together/);
    const aggroOffer = { ...offer, venue: "aggro" as const, marketProfile: undefined };
    expect(() => acceptOfferIntent(aggroOffer, { listing: source })).toThrow(/cannot be filled together/);
  });
  it("preserves pure foreign cancellation as service-free", () => {
    expect(unlistIntent([jpg]).aggroService).toBe(false);
    const mixed = unlistIntent([aggro, jpg]);
    expect(mixed.aggroService).toBe(true);
    expect(mixed.payouts.filter(row => row.label === "Aggro service fee")).toHaveLength(1);
    expect(escrowContribution(mixed as TxIntent)).toBe(0n);
  });
});
