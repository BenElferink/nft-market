import { Address, Data, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import type { Listing, Offer, MarketOrderManifest, MarketOrderValue } from "@aggro/types";
import { CNFT_AUCTION_HASH, parseCnftAuction, type CnftAuctionPlan, type CnftAuctionSource } from "./cnft-auction.ts";
import { CNFT_BID_POLICY, CNFT_HASHES, parseCnftEscrowDatum, parseCnftValue, type CnftValue } from "./cnft-protocol.ts";
import { authenticateDatum } from "./datum-witness.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId } from "./market-order-manifest.ts";
import { addressFromPaymentStake } from "./scripts.ts";

const wire = (v: CnftValue): MarketOrderValue => ({ lovelace: v.lovelace.toString(), assets: [...v.assets].sort((a, b) => a.unit.localeCompare(b.unit)) });
const address = (key: string) => addressFromPaymentStake(key, null, "mainnet");
function manifest(source: CnftAuctionSource, profile: string, owner: string, offered: MarketOrderManifest["offered"], obligations: MarketOrderManifest["obligations"]): MarketOrderManifest {
  const m: MarketOrderManifest = {
    version: 1, orderId: canonicalMarketOrderId(profile, source.sourceRef), network: "mainnet", profile,
    source: { ref: source.sourceRef, address: source.sourceAddress, datumHash: source.datumHash, value: { lovelace: source.inputLovelace.toString(), assets: [...source.inputAssets].sort((a, b) => a.unit.localeCompare(b.unit)) } },
    makerAuthority: owner, refundAddress: address(owner), offered, obligations,
  };
  assertMarketOrderManifest(m);
  return m;
}
export function cnftAuctionState(source: CnftAuctionSource): NonNullable<Listing["auction"]> {
  const d = parseCnftAuction(source);
  return {
    deadlineMs: d.deadline.toString(), batcherDeadlineMs: d.batcherDeadline.toString(), reserveLovelace: d.minimum.toString(),
    ...(d.highest ? { highest: { ownerKeyHash: d.highest.owner, amountLovelace: d.highest.amount.toString(), bidTimeMs: d.highest.time.toString() } } : {}),
    ...(d.emergencyKey ? { emergencyKeyHash: d.emergencyKey } : {}), advertisedValue: wire(d.value),
  };
}
export function cnftAuctionOrderManifest(source: CnftAuctionSource): MarketOrderManifest {
  const d = parseCnftAuction(source);
  return manifest(source, "cnft-v3-auction", d.seller, [...d.value.assets], []);
}
export function cnftAuctionBidState(source: CnftAuctionSource): NonNullable<Offer["auctionBid"]> {
  const a = Address.fromBech32(source.sourceAddress), d = parseCnftEscrowDatum(authenticateDatum(source.datumCbor, source.datumHash).data);
  if (source.datumType !== "hash" || source.referenceScript || source.network !== "mainnet" || a.networkId !== 1 || a.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(a.paymentCredential) !== CNFT_HASHES["cnft-v3-escrow"] || !d || d.unlockingValidator !== CNFT_AUCTION_HASH || d.witnessPolicy !== CNFT_BID_POLICY || !(d.data instanceof Data.Constr) || d.data.index !== 0n || d.data.fields.length !== 4) throw new Error("Not a bound CNFT auction bid source.");
  const [amount, wanted, start, end] = d.data.fields, value = parseCnftValue(wanted);
  const word = (x: Data.Data | undefined) => typeof x === "bigint" && x >= 0n && x <= 0xffffffffffffffffn;
  if (!word(amount) || amount === 0n || !word(start) || !word(end) || typeof start !== "bigint" || typeof end !== "bigint" || start > end || !value || typeof amount !== "bigint" || source.inputLovelace < amount || source.inputAssets.filter(a => a.unit.startsWith(CNFT_BID_POLICY)).length !== 1 || !source.inputAssets.some(a => a.unit === CNFT_BID_POLICY + CNFT_HASHES["cnft-v3-escrow"] && a.quantity === "1")) throw new Error("CNFT bid original time, complete Value or witness changed.");
  manifest(source, "cnft-v3-escrow", d.owner, [], []);
  return { unlockingValidatorHash: CNFT_AUCTION_HASH, witnessPolicy: CNFT_BID_POLICY, validFromMs: start.toString(), validToMs: end.toString(), wantedValue: wire(value) };
}
export function cnftAuctionBidOrderManifest(source: CnftAuctionSource): MarketOrderManifest {
  const state = cnftAuctionBidState(source), d = parseCnftEscrowDatum(authenticateDatum(source.datumCbor, source.datumHash).data);
  if (!d) throw new Error("Missing bound CNFT bid owner.");
  return manifest(source, "cnft-v3-escrow", d.owner, [], [{ payoutIndex: 0, address: address(d.owner), exact: state.wantedValue }]);
}
export function cnftAuctionPreparedManifests(plan: CnftAuctionPlan, actorAddress: string): Map<string, MarketOrderManifest> {
  const result = new Map<string, MarketOrderManifest>();
  for (const [i, s] of plan.sources.entries()) {
    const m = i === 0 ? cnftAuctionOrderManifest(s.source) : cnftAuctionBidOrderManifest(s.source);
    m.offered = [];
    m.sourceAllocations = plan.allocations.filter(a => a.source.txHash === s.source.sourceRef.txHash && a.source.index === s.source.sourceRef.index).map(a => ({ role: a.role === "maker" && a.address !== m.refundAddress ? "protocol" : a.role, ...(a.address ? { address: a.address } : {}), value: wire(a.value) }));
    // Allocation rows are set-like review data. Datum and output order are preserved.
    m.sourceAllocations.sort((a, b) => {
      const key = (v: typeof a) => JSON.stringify([v.role, v.address ?? "", v.value.lovelace, (v.value.assets ?? []).map(x => [x.unit, x.quantity])]);
      return key(a) < key(b) ? -1 : key(a) > key(b) ? 1 : 0;
    });
    if (i === 0 && plan.action === "close" && plan.economicPrice > 0n) {
      m.offered = [...plan.auction.value.assets];
      if (plan.externalFunding.assets.length) {
        const a = Address.fromBech32(actorAddress);
        if (a.networkId !== 1 || a.paymentCredential._tag !== "KeyHash" || KeyHash.toHex(a.paymentCredential) !== plan.actor) throw new Error("CNFT supplementation actor changed.");
        m.walletFunding = [{ address: actorAddress, value: { lovelace: "0", assets: plan.externalFunding.assets } }];
      }
    }
    assertMarketOrderManifest(m);
    result.set(`${s.source.sourceRef.txHash}#${s.source.sourceRef.index}`, m);
  }
  return result;
}
