import { addressFromPaymentStake } from "./scripts.ts";
import { Address, Assets, Data, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { MarketOrderManifest, MarketPaymentSelection, Payout } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { authenticateDatum } from "./datum-witness.ts";
import { decodeDatumCbor } from "./datum-codec.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPlutus, JPG_FEE_ADDRESS, JPG_V2_HASH, parseJpgExpectedValue } from "./jpg-market.ts";
import { normalizeForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";
import { jpgValuePaymentKey, type JpgValueSource } from "./jpg-value-ask.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderAssets, resolveMarketOrderPayments, splitMarketOrderPayment } from "./market-order-manifest.ts";

export type JpgGeneralValue = { source: JpgValueSource; manifest: MarketOrderManifest; labels: string[]; price: bigint };
export type JpgGeneralSettlement = ForeignSettlement & { order: JpgGeneralValue; manifest: MarketOrderManifest; payments: ReturnType<typeof resolveMarketOrderPayments>; priceAssets: Array<{ unit: string; quantity: string }>; buyerAddress: string; requiredSigner: string; funding: bigint; minimumFunding: bigint };
const fields = (data: Data.Data | undefined, index: bigint, length: number) => data instanceof Data.Constr && data.index === index && data.fields.length === length ? data.fields : null;
const assetRows = (assets: Assets.Assets) => Assets.getUnits(assets).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(assets, unit).toString() }));

export function parseJpgGeneralValue(source: JpgValueSource): JpgGeneralValue {
  const address = Address.fromBech32(source.sourceAddress);
  if (source.network !== "mainnet" || address.networkId !== 1 || address.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(address.paymentCredential) !== JPG_V2_HASH || source.referenceScript || source.inputAssets.length === 0) throw new Error("JPG Value trade requires its exact existing mainnet source.");
  const digest = bytesToHex(blake2b(hexToBytes(source.datumCbor), { dkLen: 32 }));
  const raw = source.datumType === "hash" ? authenticateDatum(source.datumCbor, source.datumHash ?? "").data : source.datumType === "inline" ? authenticateDatum(source.datumCbor, source.datumHash ?? digest).data : decodeDatumCbor("");
  const datum = fields(raw, 0n, 2), owner = datum?.[0] instanceof Uint8Array ? bytesToHex(datum[0]) : "", rows = datum?.[1];
  if (owner.length !== 56 || !Array.isArray(rows) || rows.length < 1 || rows.length > 80) throw new Error("Invalid complete JPG Value datum.");
  const manifest: MarketOrderManifest = { version: 1, orderId: canonicalMarketOrderId("jpg-v2-swap", source.sourceRef), network: "mainnet", profile: "jpg-v2-swap", source: { ref: { ...source.sourceRef }, address: source.sourceAddress, datumHash: digest, value: { lovelace: source.inputLovelace.toString(), assets: source.inputAssets.map(a => ({ ...a })).sort((a,b) => a.unit.localeCompare(b.unit)) } }, makerAuthority: owner, refundAddress: "", offered: source.inputAssets.map(a => ({ ...a })).sort((a,b) => a.unit.localeCompare(b.unit)), obligations: [] };
  const labels: string[] = [];
  let price = 0n;
  for (const [index, row] of rows.entries()) {
    const payout = fields(row, 0n, 2), recipient = payout ? addressFromPlutus(payout[0]!, "mainnet") : null, expected = payout ? parseJpgExpectedValue(payout[1]!, 256n * 0xffffffffffffffffn) : null;
    if (!recipient || !expected) throw new Error("Invalid complete JPG ExpectedValue obligation.");
    const key = Address.fromBech32(recipient).paymentCredential;
    const label = key._tag === "KeyHash" && KeyHash.toHex(key) === owner ? "Seller" : recipient === JPG_FEE_ADDRESS ? "Venue fee" : "Recipient payout";
    if (label === "Seller" && !manifest.refundAddress) manifest.refundAddress = recipient;
    const assets = [...expected.tokens].sort(([a],[b]) => a.localeCompare(b)).map(([unit, quantity]) => ({ unit, quantity: quantity.toString() }));
    const wildcards = [...expected.wildcards].sort(([a],[b]) => a.localeCompare(b)).map(([policyId, quantity]) => ({ policyId, quantity: quantity.toString() }));
    manifest.obligations.push({ payoutIndex: index, address: recipient, exact: { lovelace: expected.lovelace.toString(), ...(assets.length ? { assets } : {}) }, ...(wildcards.length ? { wildcards } : {}) });
    price += expected.lovelace;
    labels.push(label);
  }
  if (!manifest.refundAddress) manifest.refundAddress = addressFromPaymentStake(owner,null,"mainnet");
  assertMarketOrderManifest(manifest);
  return { source, manifest, labels, price };
}

export function planJpgGeneralValue(source: JpgValueSource, buyerAddress: string, protocol: ProtocolParameters, selections: readonly MarketPaymentSelection[] = []): JpgGeneralSettlement {
  const order = parseJpgGeneralValue(source), requiredSigner = jpgValuePaymentKey(buyerAddress);
  if (!requiredSigner || requiredSigner === order.manifest.makerAuthority || order.manifest.obligations.some(p => jpgValuePaymentKey(p.address) === requiredSigner)) throw new Error("JPG buyer must differ from the maker and every recipient.");
  const manifest: MarketOrderManifest = { ...order.manifest, sourceAllocations: [{ role: "taker", address: buyerAddress, value: { lovelace: "0", assets: order.manifest.offered.map(a => ({ ...a })) } }, { role: "maker", address: order.manifest.refundAddress, value: { lovelace: source.inputLovelace.toString() } }] };
  const payments = resolveMarketOrderPayments(manifest, selections);
  const outputs = payments.flatMap((p,index) => splitMarketOrderPayment(p).map(chunk => normalizeForeignOutput({ address: chunk.address, assets: marketOrderAssets(chunk.value), label: order.labels[index]! }, protocol)));
  if (outputs.length + 3 > 256) throw new Error("JPG payments exceed the transaction output bound.");
  const refund = normalizeForeignOutput({ address: manifest.refundAddress, assets: Assets.fromLovelace(source.inputLovelace), label: "Source escrow returned to owner" }, protocol);
  outputs.push(refund);
  const nftOutput = normalizeForeignOutput({ address: buyerAddress, assets: marketOrderAssets({ lovelace: "2000000", assets: manifest.offered }), label: "Assets delivered to you" }, protocol);
  const deposit = Assets.lovelaceOf(refund.assets), nftDeposit = Assets.lovelaceOf(nftOutput.assets), funding = outputs.reduce((sum,p) => sum + Assets.lovelaceOf(p.assets), nftDeposit) - source.inputLovelace, minimumFunding = funding - order.price - nftDeposit;
  const seller = payments.reduce((sum,p,i) => sum + (order.labels[i] === "Seller" ? BigInt(p.value.lovelace) : 0n), 0n), venueFee = payments.reduce((sum,p,i) => sum + (order.labels[i] === "Venue fee" ? BigInt(p.value.lovelace) : 0n), 0n);
  const native = new Map<string, bigint>();
  for (const p of payments) for (const a of p.value.assets ?? []) native.set(a.unit, (native.get(a.unit) ?? 0n) + BigInt(a.quantity));
  const priceAssets = [...native].sort(([a],[b]) => a.localeCompare(b)).map(([unit,quantity]) => ({ unit, quantity: quantity.toString() }));
  return { order, manifest, payments, priceAssets, buyerAddress, requiredSigner, outputs, nftOutput, price: order.price, seller, royalty: 0n, venueFee, deposit, nftDeposit, funding, minimumFunding, terms: { payouts: outputs.map(p => ({ address: p.address, lovelace: Assets.lovelaceOf(p.assets).toString(), ...(assetRows(p.assets).length ? { assets: assetRows(p.assets) } : {}), label: p.label })), sellerLovelace: seller.toString(), royaltyLovelace: "0", venueFeeLovelace: venueFee.toString(), depositLovelace: deposit.toString(), escrowLovelace: source.inputLovelace.toString(), nftDepositLovelace: nftDeposit.toString() } };
}

export function jpgGeneralPresentation(plan: JpgGeneralSettlement): Payout[] {
  const rows: Payout[] = plan.payments.map((p,i) => ({ address: p.address, lovelace: p.value.lovelace, ...(p.value.assets?.length ? { assets: p.value.assets } : {}), label: plan.order.labels[i], side: "debit" }));
  rows.push({ address: plan.manifest.refundAddress, lovelace: plan.deposit.toString(), label: "Source escrow returned to owner", side: "info" });
  if (plan.minimumFunding > 0n) rows.push({ address: plan.buyerAddress, lovelace: plan.minimumFunding.toString(), label: "Additional output funding", side: "debit" });
  rows.push({ address: plan.buyerAddress, lovelace: plan.nftDeposit.toString(), label: "ADA with received assets", side: "debit" }, { address: plan.buyerAddress, lovelace: "0", assets: plan.manifest.offered, label: "Assets delivered to you", side: "credit" });
  return rows;
}
