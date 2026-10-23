import { Address, Assets, DatumHash, TxOut, type UTxO } from "@evolution-sdk/evolution";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { authenticateDatum, type AuthenticatedDatum } from "./datum-witness.ts";
import { CNFT_FEE_KEY, CNFT_HASHES, decodeCnftOrder, planCnftDirectSpend, planCnftEscrowCancel, planCnftExchange, planCnftLegacySpend, type CnftPlan, type CnftSource, type CnftValue } from "./cnft-protocol.ts";
import { type LegacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { type ForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";
import { bytesToHex } from "./hex.ts";
import type { NetworkId } from "./network.ts";
import { addressFromPaymentStake } from "./scripts.ts";

export type CnftForeignOutput = ForeignOutput & { hashDatum?: AuthenticatedDatum; exactLovelace?: true };
export type CnftSettlement = ForeignSettlement & { cnft: CnftPlan; outputs: CnftForeignOutput[]; nftOutput?: CnftForeignOutput; datums: AuthenticatedDatum[] };
export function cnftSourceFromUtxo(utxo: UTxO.UTxO, witness: AuthenticatedDatum, profile: CnftSource["profile"], network: NetworkId): CnftSource {
  if (utxo.datumOption?._tag !== "DatumHash" || DatumHash.toHex(utxo.datumOption) !== witness.hash) throw new Error("CNFT requires its original hash-datum preimage.");
  return { profile, sourceAddress: Address.toBech32(utxo.address), datumType: "hash", datumCbor: witness.cbor, datumHash: witness.hash, inputLovelace: Assets.lovelaceOf(utxo.assets), inputAssets: Assets.getUnits(utxo.assets).filter(u => u !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(utxo.assets, unit).toString() })), network };
}
function sdkValue(v: CnftValue): Assets.Assets { let out = Assets.fromLovelace(v.lovelace); for (const a of v.assets) out = Assets.merge(out, Assets.fromHexStrings(a.unit.slice(0, 56), a.unit.slice(56), BigInt(a.quantity), 0n)); return out; }
function nativeAssets(v: Assets.Assets) { return Assets.getUnits(v).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(v, unit).toString() })); }
export function normalizeCnftOutput(out: CnftForeignOutput, protocol: ProtocolParameters): CnftForeignOutput {
  if (protocol.coinsPerUtxoByte <= 0n) throw new Error("CNFT protocol output minimum is unavailable.");
  let assets = out.assets;
  for (let attempt = 0; attempt < 8; attempt++) {
    const raw = new TxOut.TransactionOutput({ address: Address.fromBech32(out.address), assets, datumOption: out.hashDatum ? DatumHash.fromHex(out.hashDatum.hash) : undefined });
    const minimum = protocol.coinsPerUtxoByte * (160n + BigInt(TxOut.toCBORBytes(raw).length));
    const current = Assets.lovelaceOf(assets); if (current >= minimum) return { ...out, assets };
    if (out.exactLovelace) throw new Error("CNFT exact positional payout is below ledger minimum ADA.");
    assets = Assets.merge(assets, Assets.fromLovelace(minimum - current));
  }
  throw new Error("CNFT output minimum did not converge.");
}
export function planCnftSettlement(input: { source: CnftSource; actorAddress: string; action: "buy" | "accept-offer" | "unlist" | "cancel-offer"; cnftAction?:"close"|"emergency-close"; protocol: ProtocolParameters; selectedUnit?: string; selectedReceives?: readonly {unit:string;quantity:string}[]; validFromMs?: bigint; validToMs?: bigint; receipt?: LegacyFeeReceipt; counter?: CnftSource }): CnftSettlement {
  const order = decodeCnftOrder(input.source), cancel = input.action === "unlist" || input.action === "cancel-offer";
  if(input.cnftAction&&(!cancel||!order.direct))throw new Error("CNFT configured close requires its original DirectSale exit source.");
  if (order.recoveryOnly && !cancel) throw new Error("This CNFT source permits full-value owner recovery only.");
  let plan: CnftPlan;
  if (order.legacy) plan = planCnftLegacySpend({ source: input.source, actorAddress: input.actorAddress, action: cancel ? "cancel" : "buy", selectedUnit: order.unit,selectedReceives:input.selectedReceives });
  else if (order.direct) plan = planCnftDirectSpend({ source: input.source, actorAddress: input.actorAddress, action: cancel ? input.cnftAction??"cancel" : input.action === "accept-offer" ? "accept" : "buy", selectedUnit: input.selectedUnit ?? order.unit,selectedReceives:input.selectedReceives, validFromMs: input.validFromMs, validToMs: input.validToMs });
  else if (order.escrow && cancel) plan = planCnftEscrowCancel(input.source, input.actorAddress);
  else if (order.exchanger && cancel && input.counter) plan = planCnftExchange({ counter: input.counter, escrows: [input.source], actorAddress: input.actorAddress });
  else throw new Error("CNFT auction bid acceptance requires its bound auction input.");
  if (input.action === "buy" && !input.receipt || input.action !== "buy" && input.receipt) throw new Error("CNFT buys require private fee authorization; recovery and fills remain service-free.");
  const datums = [authenticateDatum(input.source.datumCbor, input.source.datumHash)];
  if (input.counter) datums.push(authenticateDatum(input.counter.datumCbor, input.counter.datumHash));
  const outputs: CnftForeignOutput[] = []; let nftOutput: CnftForeignOutput | undefined;
  for (let index = 0; index < plan.outputs.length; index++) {
    const raw = plan.outputs[index]!; let label = raw.label, assets = sdkValue(raw.value), address = raw.address;
    if (cancel && !input.cnftAction && !raw.datumCbor && Address.fromBech32(raw.address).paymentCredential._tag === "KeyHash" && bytesToHex(Address.fromBech32(raw.address).paymentCredential.hash) === bytesToHex(Address.fromBech32(input.actorAddress).paymentCredential.hash)) address = input.actorAddress;
    const containsNFT = input.action==="buy"?Assets.getUnits(assets).some(u=>u!=="lovelace"):Assets.getByUnit(assets,order.unit)>0n;
    if (input.action === "buy" && raw.address === input.actorAddress && containsNFT || input.action === "buy" && raw.address === Address.toBech32(new Address.Address({ networkId: 1, paymentCredential: Address.fromBech32(input.actorAddress).paymentCredential })) && containsNFT) label = "ADA with your NFT";
    else if (input.action === "accept-offer" && containsNFT) label = "ADA with the offeror's NFT";
    else if (cancel && !raw.datumCbor) label = input.cnftAction?"Returned to original owner":"Returned to you";
    else if (label === "Exact seller payout") label = "Seller";
    else if (label === "Exact venue fee") label = "Venue fee";
    else if (label === "Exact collection royalties") label = "Collection royalties";
    if ((label === "ADA with your NFT" || label === "ADA with the offeror's NFT") && Assets.lovelaceOf(assets) < 2_000_000n) assets = Assets.merge(assets,Assets.fromLovelace(2_000_000n-Assets.lovelaceOf(assets)));
    if (label === "ADA with your NFT" && input.receipt) assets = Assets.merge(assets, Assets.fromHexStrings(input.receipt.policy, input.receipt.unit.slice(56), 1n, 0n));
    const hashDatum = raw.datumCbor ? authenticateDatum(raw.datumCbor, raw.datumHash!) : undefined;
    if (hashDatum) datums.push(hashDatum);
    const out = normalizeCnftOutput({ address, assets, label, ...(hashDatum ? { hashDatum } : {}), ...(index < plan.exactPayoutCount ? { exactLovelace: true } : {}) }, input.protocol);
    if (label === "ADA with your NFT") { if (nftOutput) throw new Error("CNFT NFT delivery is ambiguous."); nftOutput = out; } else outputs.push(out);
  }
  let seller = 0n, royalty = 0n, venueFee = 0n;
  if (order.legacy) { for (const out of outputs) { if (out.label === "Seller") seller += Assets.lovelaceOf(out.assets) - (order.legacy.refundInputAda ? input.source.inputLovelace : 0n); if (out.label === "Venue fee") venueFee += Assets.lovelaceOf(out.assets); if (out.label === "Collection royalties") royalty += Assets.lovelaceOf(out.assets); } }
  else if (input.action === "buy" && order.direct) { for (const p of order.direct.payouts) { if (p.key === order.owner) seller += p.value.lovelace; else if (p.key === "815f778a2ba10aa0fdc4acf1436e701f78d6f717361d4164c95dcfb7") venueFee += p.value.lovelace; else royalty += p.value.lovelace; } }
  else if (input.action === "accept-offer") seller = order.price;
  const nftDeposit = nftOutput ? Assets.lovelaceOf(nftOutput.assets) : outputs.filter(o => o.label === "ADA with the offeror's NFT").reduce((n, o) => n + Assets.lovelaceOf(o.assets), 0n);
  const refund = cancel ? outputs.filter(o => o.label === "Returned to you"||o.label==="Returned to original owner").reduce((n, o) => n + Assets.lovelaceOf(o.assets), 0n) : input.source.inputLovelace;
  const terms = { payouts: outputs.map(o => ({ address: o.address, lovelace: Assets.lovelaceOf(o.assets).toString(), label: o.label, ...(nativeAssets(o.assets).length ? { assets: nativeAssets(o.assets) } : {}) })), sellerLovelace: seller.toString(), royaltyLovelace: royalty.toString(), venueFeeLovelace: venueFee.toString(), depositLovelace: refund.toString(), escrowLovelace: input.source.inputLovelace.toString(), nftDepositLovelace: nftDeposit.toString() };
  return { cnft: plan, outputs, ...(nftOutput ? { nftOutput } : {}), datums, terms, price: order.price, seller, royalty, venueFee, deposit: refund, nftDeposit };
}

/** Economic consideration is distinct from merged ledger payouts and escrow. */
export function cnftPresentation(settlement: CnftSettlement, source: CnftSource, action: "buy" | "accept-offer" | "unlist" | "cancel-offer", actorAddress: string): TxIntent["payouts"] {
  const rows: TxIntent["payouts"] = [], order = decodeCnftOrder(source), cancel = action === "unlist" || action === "cancel-offer";
  const add = (address: string, label: string, side: "credit" | "debit" | "info", lovelace: bigint, assets: CnftValue["assets"] = []) => {
    if (lovelace > 0n || assets.length) rows.push({ address, label, side, lovelace: lovelace.toString(), ...(assets.length ? { assets } : {}) });
  };
  if (!cancel) {
    if (order.legacy) {
      add(addressFromPaymentStake(order.owner, null, "mainnet"), "Seller", "debit", settlement.seller);
      if (settlement.royalty > 0n) add(addressFromPaymentStake(order.legacy.royaltyKey, null, "mainnet"), "Collection royalties", "debit", settlement.royalty);
      add(addressFromPaymentStake(CNFT_FEE_KEY, null, "mainnet"), "Venue fee", "debit", settlement.venueFee);
    } else if (action === "buy" && order.direct) {
      for (const payout of order.direct.payouts) add(addressFromPaymentStake(payout.key, null, "mainnet"), payout.key === order.owner ? "Seller" : payout.key === CNFT_FEE_KEY ? "Venue fee" : "Collection royalties", "debit", payout.value.lovelace, payout.value.assets);
    } else {
      add(addressFromPaymentStake(settlement.cnft.actor, null, "mainnet"), "Seller", "credit", settlement.seller, settlement.cnft.sourceTransfers.find(p=>p.key===settlement.cnft.actor&&p.label==="Source consideration delivered to taker")?.value.assets);
    }
  }
  let total = 0n;
  for (const output of [...settlement.outputs, ...(settlement.nftOutput ? [settlement.nftOutput] : [])]) {
    const coins = Assets.lovelaceOf(output.assets); total += coins;
    const nft = output.label === "ADA with your NFT" || output.label === "ADA with the offeror's NFT";
    add(output.address, cancel && (output.label === "Returned to you"||output.label==="Returned to original owner") || nft ? output.label : `Ledger output: ${output.label}`, nft && action === "buy" ? "debit" : "info", coins, nativeAssets(output.assets));
  }
  add(source.sourceAddress, "Source escrow applied", "info", settlement.cnft.sourceValue.lovelace, settlement.cnft.sourceValue.assets);
  const additional = total - settlement.cnft.sourceValue.lovelace - (action === "buy" ? settlement.price + settlement.nftDeposit : 0n);
  if (additional > 0n) add(actorAddress, "Additional output funding", "debit", additional);
  return rows;
}
export function assertPreparedCnftTerms(order: Listing | Offer, settlement: CnftSettlement): void {
  const normalize = (t: Listing["marketTerms"]) => t ? { payouts: t.payouts.map(p => ({ address: p.address, lovelace: p.lovelace, label: p.label ?? "", assets: [...(p.assets ?? [])].sort((a,b) => a.unit.localeCompare(b.unit)) })), sellerLovelace:t.sellerLovelace,royaltyLovelace:t.royaltyLovelace,venueFeeLovelace:t.venueFeeLovelace,depositLovelace:t.depositLovelace,escrowLovelace:t.escrowLovelace,nftDepositLovelace:t.nftDepositLovelace } : null;
  if (JSON.stringify(normalize(order.marketTerms)) !== JSON.stringify(normalize(settlement.terms))) throw new Error("CNFT recipients, full Values or output funding changed. Refresh and review again.");
}
export function cnftProfile(value: string | undefined): value is keyof typeof CNFT_HASHES { return !!value && Object.hasOwn(CNFT_HASHES, value); }
