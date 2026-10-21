import { Address, Assets, Data, InlineDatum, KeyHash, TransactionHash, TxOut, type UTxO } from "@evolution-sdk/evolution";
import type { Listing, Offer } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { JPG_FEE_ADDRESS, jpgMarketplaceFee, jpgPayoutTag, type JpgOrder } from "./jpg-market.ts";
import type { ResolvedVenueOrder } from "./venue-spend.ts";
import { planJabBuy, planJabAcceptOffer, type JabSettlementPlan } from "./jab-market.ts";

export type ForeignOutput = { address: string; assets: Assets.Assets; datum?: Data.Data; label: string };
export type ForeignTerms = NonNullable<Listing["marketTerms"]>;
export type ForeignSettlement = { outputs: ForeignOutput[]; terms: ForeignTerms; price: bigint; seller: bigint; royalty: bigint; venueFee: bigint; deposit: bigint; nftDeposit: bigint };

/** Current ledger minimum, converged after lovelace's CBOR width changes. */
export function normalizeForeignOutput(output: ForeignOutput, protocol: ProtocolParameters): ForeignOutput {
  if (protocol.coinsPerUtxoByte <= 0n) throw new Error("Protocol minimum UTxO cost is unavailable.");
  let assets = output.assets;
  for (let attempt = 0; attempt < 8; attempt++) {
    const txOut = new TxOut.TransactionOutput({ address: Address.fromBech32(output.address), assets, datumOption: output.datum === undefined ? undefined : new InlineDatum.InlineDatum({ data: output.datum }) });
    const minimum = protocol.coinsPerUtxoByte * (160n + BigInt(TxOut.toCBORBytes(txOut).length));
    const current = Assets.lovelaceOf(assets);
    if (current >= minimum) return { ...output, assets };
    assets = Assets.merge(assets, Assets.fromLovelace(minimum - current));
  }
  throw new Error("Marketplace output minimum did not converge.");
}

function ownerAddress(order: JpgOrder): string {
  const found = order.payouts.find(payout => { const key = Address.fromBech32(payout.address).paymentCredential; return key._tag === "KeyHash" && KeyHash.toHex(key) === order.owner; });
  if (!found) throw new Error("JPG datum has no exact owner payout address.");
  return found.address;
}

function label(address: string, owner: string): string {
  const credential = Address.fromBech32(address).paymentCredential;
  return address === JPG_FEE_ADDRESS ? "Venue fee" : credential._tag === "KeyHash" && KeyHash.toHex(credential) === owner ? "Seller" : "Collection royalties";
}

function summary(outputs: ForeignOutput[], deposit: bigint, nftDeposit = 0n, escrow = 0n): ForeignSettlement {
  const total = (wanted: string) => outputs.filter(output => output.label === wanted).reduce((sum, output) => sum + Assets.lovelaceOf(output.assets), 0n);
  const seller = total("Seller"), royalty = total("Collection royalties"), venueFee = total("Venue fee");
  const terms: ForeignTerms = { payouts: outputs.filter(output => output.label !== "Source escrow returned to owner").map(output => ({ address: output.address, lovelace: Assets.lovelaceOf(output.assets).toString(), label: output.label })), sellerLovelace: seller.toString(), royaltyLovelace: royalty.toString(), venueFeeLovelace: venueFee.toString(), depositLovelace: deposit.toString(), escrowLovelace: escrow.toString(), nftDepositLovelace: nftDeposit.toString() };
  return { outputs, terms, seller, royalty, venueFee, price: seller + royalty + venueFee, deposit, nftDeposit };
}

export function planForeignJpgBuy(resolved: ResolvedVenueOrder, utxo: UTxO.UTxO, protocol: ProtocolParameters, buyerAddress: string): ForeignSettlement {
  const order = resolved.jpg;
  if (!order || order.kind !== "ask") throw new Error("A single-NFT JPG listing is required.");
  const outputs: ForeignOutput[] = [];
  if (order.abi === "jpg-v3-ask") outputs.push(normalizeForeignOutput({ address: JPG_FEE_ADDRESS, assets: Assets.fromLovelace(jpgMarketplaceFee(order)), datum: jpgPayoutTag({ txHash: TransactionHash.toHex(utxo.transactionId), index: Number(utxo.index) }), label: "Venue fee" }, protocol));
  for (const payout of order.payouts) outputs.push(normalizeForeignOutput({ address: payout.address, assets: Assets.fromLovelace(payout.lovelace), label: label(payout.address, order.owner) }, protocol));
  const refund = normalizeForeignOutput({ address: ownerAddress(order), assets: Assets.fromLovelace(Assets.lovelaceOf(utxo.assets)), label: "Source escrow returned to owner" }, protocol);
  outputs.push(refund);
  const delivery = normalizeForeignOutput({ address: buyerAddress, assets: Assets.fromHexStrings(order.unit.slice(0, 56), order.unit.slice(56), 1n, 2_000_000n), label: "ADA with your NFT" }, protocol);
  return summary(outputs, Assets.lovelaceOf(refund.assets), Assets.lovelaceOf(delivery.assets), Assets.lovelaceOf(utxo.assets));
}

export function planForeignJpgOffer(resolved: ResolvedVenueOrder, utxo: UTxO.UTxO, selectedUnit: string, seller: string, protocol: ProtocolParameters): ForeignSettlement {
  const order = resolved.jpg;
  if (!order || order.kind !== "offer" || selectedUnit.slice(0, 56) !== order.target.policyId || (order.target.kind === "asset" && selectedUnit.slice(56) !== order.target.assetName)) throw new Error("The selected NFT does not satisfy this JPG offer.");
  const outputs: ForeignOutput[] = [];
  let nftDeposit = 0n;
  for (const payout of order.payouts) {
    const wantsNft = payout.tokens.size > 0 || payout.wildcards.size > 0;
    const assets = wantsNft ? Assets.fromHexStrings(selectedUnit.slice(0, 56), selectedUnit.slice(56), 1n, payout.lovelace > 2_000_000n ? payout.lovelace : 2_000_000n) : Assets.fromLovelace(payout.lovelace);
    const output = normalizeForeignOutput({ address: payout.address, assets, label: wantsNft ? "ADA with the offeror's NFT" : label(payout.address, order.owner) }, protocol);
    if (wantsNft) nftDeposit += Assets.lovelaceOf(output.assets);
    outputs.push(output);
  }
  outputs.push(normalizeForeignOutput({ address: seller, assets: Assets.fromLovelace(order.sellerLovelace), label: "Seller" }, protocol));
  return summary(outputs, 0n, nftDeposit, Assets.lovelaceOf(utxo.assets));
}

function jabSettlement(plan: JabSettlementPlan, protocol: ProtocolParameters, buyerAddress?: string): ForeignSettlement {
  const outputs: ForeignOutput[] = [];
  outputs.push(normalizeForeignOutput({ address: plan.sellerAddress, assets: Assets.fromLovelace(plan.sellerLovelace), label: "Seller" }, protocol));
  let treasury = 0n;
  for (const provision of plan.provisions) {
    const output = normalizeForeignOutput({ address: provision.address, assets: Assets.fromLovelace(provision.lovelace), datum: Data.fromCBORHex(provision.datumCbor), label: provision.royaltyLovelace > 0n ? provision.venueFeeLovelace > 0n ? "Venue fee and royalties" : "Collection royalties" : "Venue fee" }, protocol);
    treasury += Assets.lovelaceOf(output.assets);
    outputs.push(output);
  }
  let nftDeposit = 0n;
  if (plan.kind === "buy") {
    if (!buyerAddress) throw new Error("JOB buy requires its exact NFT delivery address.");
    nftDeposit = Assets.lovelaceOf(normalizeForeignOutput({ address: buyerAddress, assets: Assets.fromHexStrings(plan.asset.policyId, plan.asset.assetName, 1n, 2_000_000n), label: "ADA with your NFT" }, protocol).assets);
  }
  if (plan.offerorAddress) {
    const output = normalizeForeignOutput({ address: plan.offerorAddress, assets: Assets.fromHexStrings(plan.asset.policyId, plan.asset.assetName, 1n, plan.offerorLovelace > 2_000_000n ? plan.offerorLovelace : 2_000_000n), label: "ADA with the offeror's NFT" }, protocol);
    nftDeposit = Assets.lovelaceOf(output.assets);
    outputs.push(output);
  }
  const deposit = plan.kind === "buy" ? plan.inputLovelace : plan.offerorLovelace;
  const seller = Assets.lovelaceOf(outputs[0]!.assets) - (plan.kind === "buy" ? plan.inputLovelace : 0n), royalty = plan.royaltyLovelace, venueFee = treasury - royalty;
  const terms: ForeignTerms = { payouts: outputs.map(output => ({ address: output.address, lovelace: Assets.lovelaceOf(output.assets).toString(), label: output.label })), sellerLovelace: seller.toString(), royaltyLovelace: royalty.toString(), venueFeeLovelace: venueFee.toString(), depositLovelace: deposit.toString(), escrowLovelace: plan.inputLovelace.toString(), nftDepositLovelace: nftDeposit.toString() };
  return { outputs, terms, seller, royalty, venueFee, price: seller + royalty + venueFee, deposit, nftDeposit };
}

export function planForeignJabBuy(resolved: ResolvedVenueOrder, utxo: UTxO.UTxO, protocol: ProtocolParameters, buyerAddress: string): ForeignSettlement {
  if (!resolved.jabAsk) throw new Error("A pinned JOB instant-buy datum is required.");
  return jabSettlement(planJabBuy({ datum: resolved.jabAsk, inputLovelace: Assets.lovelaceOf(utxo.assets), inputAssets: Assets.getUnits(utxo.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(utxo.assets, unit) })) }), protocol, buyerAddress);
}

export function planForeignJabOffer(resolved: ResolvedVenueOrder, utxo: UTxO.UTxO, selectedUnit: string, seller: string, protocol: ProtocolParameters): ForeignSettlement {
  if (!resolved.jabOffer) throw new Error("A pinned existing JOB offer datum is required.");
  return jabSettlement(planJabAcceptOffer({ datum: resolved.jabOffer, inputLovelace: Assets.lovelaceOf(utxo.assets), inputAssets: Assets.getUnits(utxo.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(utxo.assets, unit) })), selectedAsset: { policyId: selectedUnit.slice(0, 56), assetName: selectedUnit.slice(56) }, walletSellerAddress: seller }), protocol);
}

/** Compare the complete current recipient/value plan to the preconfirmation response. */
export function assertPreparedForeignTerms(order: Listing | Offer, settlement: ForeignSettlement): void {
  const prepared = order.marketTerms;
  if (!prepared) throw new Error("Refresh this venue transaction to review its live payouts before signing.");
  const encode = (terms: ForeignTerms) => JSON.stringify({ payouts: terms.payouts.map(payout => ({ address: payout.address, lovelace: payout.lovelace, label: payout.label ?? "" })), sellerLovelace: terms.sellerLovelace, royaltyLovelace: terms.royaltyLovelace, venueFeeLovelace: terms.venueFeeLovelace, depositLovelace: terms.depositLovelace, escrowLovelace: terms.escrowLovelace, nftDepositLovelace: terms.nftDepositLovelace });
  if (encode(prepared) !== encode(settlement.terms)) throw new Error("Marketplace payouts or minimum UTxO funding changed. Refresh and review the transaction again.");
  if ("priceLovelace" in order && BigInt(order.priceLovelace) !== settlement.price) throw new Error("Marketplace total changed. Refresh and review the transaction again.");
}
