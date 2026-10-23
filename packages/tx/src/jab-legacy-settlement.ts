import { Address, Assets, DatumHash, TransactionHash, type UTxO } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { authenticateDatum, type AuthenticatedDatum } from "./datum-witness.ts";
import { normalizeForeignOutput, type ForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";
import { planJabLegacyPurchase, planJabLegacyRecovery, type JabLegacyBuyPlan, type JabLegacyRecoveryPlan, type JabLegacySource } from "./jab-legacy.ts";
import { legacyFeeReceipt, type LegacyFeeReceipt } from "./legacy-fee-authorization.ts";
import type { NetworkId } from "./network.ts";
import { paymentKeyHashHex } from "./scripts.ts";

export type JabLegacySettlement = ForeignSettlement & { plan: JabLegacyBuyPlan | JabLegacyRecoveryPlan; source: JabLegacySource; witness: AuthenticatedDatum; receipt?: LegacyFeeReceipt;minimumFunding:bigint };

/** The source identifier belongs to the native receipt name, while the raw
 * authenticated preimage belongs to the spending datum witness. */
export function jabLegacySourceFromUtxo(utxo: UTxO.UTxO, witness: AuthenticatedDatum, network: NetworkId): JabLegacySource {
  if (utxo.index < 0n || utxo.index > 65535n || utxo.scriptRef || utxo.datumOption?._tag !== "DatumHash" || DatumHash.toHex(utxo.datumOption) !== witness.hash) throw new Error("JOB legacy requires its original hash datum and an ordinary source reference.");
  const authenticated = authenticateDatum(witness.cbor, witness.hash);
  return { sourceAddress: Address.toBech32(utxo.address), datumType: "hash", datumCbor: authenticated.cbor, datumHash: authenticated.hash, network, inputLovelace: Assets.lovelaceOf(utxo.assets), inputAssets: Assets.getUnits(utxo.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(utxo.assets, unit).toString() })) };
}

export function planJabLegacySettlement(input: { utxo: UTxO.UTxO; witness: AuthenticatedDatum; network: NetworkId; actorAddress: string; action: "buy" | "unlist"; protocol: ProtocolParameters; authorizationKey?: string }): JabLegacySettlement {
  const source = jabLegacySourceFromUtxo(input.utxo, input.witness, input.network), actor = Address.fromBech32(input.actorAddress);
  if (actor.networkId !== 1 || actor.paymentCredential._tag !== "KeyHash" || Address.toBech32(actor) !== input.actorAddress) throw new Error("JOB legacy requires an exact mainnet actor payment address.");
  const witness = authenticateDatum(source.datumCbor, source.datumHash);
  if (input.action === "unlist") {
    if (input.authorizationKey !== undefined) throw new Error("JOB legacy owner recovery cannot acquire private fee authority.");
    const plan = planJabLegacyRecovery({ ...source, ownerAddress: input.actorAddress });
    let value = Assets.fromLovelace(plan.inputLovelace);
    for (const asset of plan.inputAssets) value = Assets.merge(value, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
    const output = normalizeForeignOutput({ address: plan.refundAddress, assets: value, label: "Returned to you" }, input.protocol), deposit = Assets.lovelaceOf(output.assets);
    let price = 0n;
    try { price = planJabLegacyPurchase(source).price; } catch { /* Nonstandard source remains recovery-only. */ }
    return { plan, source, witness,minimumFunding:deposit-plan.inputLovelace, outputs: [output], terms: { payouts: [], sellerLovelace: "0", royaltyLovelace: "0", venueFeeLovelace: "0", depositLovelace: deposit.toString(), escrowLovelace: source.inputLovelace.toString(), nftDepositLovelace: "0" }, price, seller: 0n, royalty: 0n, venueFee: 0n, deposit, nftDeposit: 0n };
  }
  const plan = planJabLegacyPurchase(source);
  if (paymentKeyHashHex(input.actorAddress) === plan.datum.owner) throw new Error("The JOB legacy seller cannot buy their own listing.");
  if (!input.authorizationKey || input.authorizationKey === paymentKeyHashHex(input.actorAddress)) throw new Error("JOB legacy buy requires its separate private fee authority.");
  const receipt = legacyFeeReceipt(input.authorizationKey, { txHash: TransactionHash.toHex(input.utxo.transactionId), index: Number(input.utxo.index) });
  const seller = plan.sellerLovelace, royalty = plan.royaltyLovelace, venueFee = plan.venueFeeLovelace;let minimumFunding=0n;
  const outputs: ForeignOutput[] = plan.payouts.map(payout => {
    let value=Assets.fromLovelace(payout.lovelace);if(payout.label==="Seller")for(const a of plan.incidentalAssets)value=Assets.merge(value,Assets.fromHexStrings(a.unit.slice(0,56),a.unit.slice(56),BigInt(a.quantity),0n));
    const out = normalizeForeignOutput({ address: payout.address, assets: value, label: payout.label }, input.protocol), topUp = Assets.lovelaceOf(out.assets) - payout.lovelace;
    minimumFunding+=topUp;
    return out;
  });
  // The exact program counts every output to a required full payout address.
  // A buyer address alias would create a second output and must be rejected.
  if (outputs.some(output => output.address === input.actorAddress)) throw new Error("The JOB legacy NFT delivery address aliases a required payout address.");
  const unit = plan.datum.sale.policyId + plan.datum.sale.assetName;
  const nftOutput = normalizeForeignOutput({ address: input.actorAddress, assets: Assets.merge(Assets.fromHexStrings(unit.slice(0, 56), unit.slice(56), 1n, 2_000_000n), Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), 1n, 0n)), label: "ADA with your NFT" }, input.protocol), nftDeposit = Assets.lovelaceOf(nftOutput.assets);
  const price = plan.nominalPrice, deposit = source.inputLovelace;
  return { plan, source, witness, receipt,minimumFunding, outputs, nftOutput, price, seller, royalty, venueFee, deposit, nftDeposit,
    terms: { payouts: outputs.map(output => ({ address: output.address, lovelace: Assets.lovelaceOf(output.assets).toString(), ...(Assets.getUnits(output.assets).some(u=>u!=="lovelace")?{assets:Assets.getUnits(output.assets).filter(u=>u!=="lovelace").sort().map(unit=>({unit,quantity:Assets.getByUnit(output.assets,unit).toString()}))}:{}),label: output.label })), sellerLovelace: seller.toString(), royaltyLovelace: royalty.toString(), venueFeeLovelace: venueFee.toString(), depositLovelace: deposit.toString(), escrowLovelace: source.inputLovelace.toString(), nftDepositLovelace: nftDeposit.toString() } };
}
