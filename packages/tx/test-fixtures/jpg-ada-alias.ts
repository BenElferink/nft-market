import { Data, DatumHash, KeyHash, PrivateKey, ScriptHash } from "@evolution-sdk/evolution";
import type { Listing, MarketPaymentSelection, Offer, TxIntent } from "@aggro/types";
import type { PublicUTxO } from "@aggro/api";
import rawProtocol from "./mainnet-protocol-2026-10-14.json";
import type {ProtocolParameters} from "@evolution-sdk/evolution/sdk/provider/Provider";
export const aliasProtocol: ProtocolParameters = {...rawProtocol,keyDeposit:BigInt(rawProtocol.keyDeposit),poolDeposit:BigInt(rawProtocol.poolDeposit),drepDeposit:BigInt(rawProtocol.drepDeposit),govActionDeposit:BigInt(rawProtocol.govActionDeposit),maxTxExMem:BigInt(rawProtocol.maxTxExMem),maxTxExSteps:BigInt(rawProtocol.maxTxExSteps),coinsPerUtxoByte:BigInt(rawProtocol.coinsPerUtxoByte)};
import { authenticateDatum } from "../src/datum-witness.ts";
import { JPG_FEE_ADDRESS, JPG_V2_HASH, plutusAddress } from "../src/jpg-market.ts";
import { jpgValueSourceFromUtxo } from "../src/jpg-value-ask.ts";
import { parseJpgValueOffer, planJpgValueOffer } from "../src/jpg-value-offer.ts";
import { parseJpgPairedSource, planJpgPairedValue } from "../src/jpg-paired-value.ts";
import { valueOfferIntent } from "../src/value-offer-intent.ts";
import { jpgPairedValueIntent } from "../src/jpg-paired-value-intent.ts";
import { hexToBytes } from "../src/hex.ts";
import { decodeUTxO } from "../src/public-provider.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "../src/scripts.ts";

export const aliasSeed = "11".repeat(32);
export const aliasActorKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(aliasSeed)));
export const aliasWallet = addressFromPaymentStake(aliasActorKey, "77".repeat(28), "mainnet");
export const aliasSecondKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("12".repeat(32))));
export const aliasSecondWallet = addressFromPaymentStake(aliasSecondKey, "88".repeat(28), "mainnet");
export const aliasMakerKey = "22".repeat(28);
export const aliasMaker = addressFromPaymentStake(aliasMakerKey, "44".repeat(28), "mainnet");
export const aliasUnit = "aa".repeat(28), aliasUnused = "cc".repeat(28) + "42";
const sourceAddress = scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH), "mainnet");
const c = (...fields: Data.Data[]) => new Data.Constr({index: 0n, fields});
const expected = (ada: bigint, native = false, wildcard = false) => new Map<Data.Data, Data.Data>([
  ...(ada ? [[new Uint8Array(), c(0n, new Map<Data.Data, Data.Data>([[new Uint8Array(), ada]]))] as [Data.Data, Data.Data]] : []),
  ...(native ? [[hexToBytes(aliasUnit), c(wildcard ? 3n : 0n, new Map<Data.Data, Data.Data>([[new Uint8Array(), 7n]]))] as [Data.Data, Data.Data]] : []),
]);
export type AliasOptions = {paired?: boolean; secondKey?: boolean; wildcard?: boolean; nativeAlias?: boolean; inline?: boolean; sameAddress?: boolean};

export function jpgAdaAliasFixture(options: AliasOptions = {}) {
  const addresses = [aliasWallet, ...(options.secondKey ? [aliasSecondWallet] : [])];
  const firstAlias = options.sameAddress ? aliasWallet : addressFromPaymentStake(options.secondKey ? aliasSecondKey : aliasActorKey, "55".repeat(28), "mainnet");
  const secondAlias = addressFromPaymentStake(aliasActorKey, "66".repeat(28), "mainnet");
  const raw = Data.toCBORHex(c(hexToBytes(aliasMakerKey), [
    c(plutusAddress(options.nativeAlias ? firstAlias : aliasMaker), expected(7_000_000n, true, options.wildcard)),
    c(plutusAddress(firstAlias), expected(5_000_000n)),
    c(plutusAddress(secondAlias), expected(3_000_000n)),
    c(plutusAddress(JPG_FEE_ADDRESS), expected(1_000_000n)),
  ]));
  const source: PublicUTxO = {txHash: "88".repeat(32), index: 1, address: sourceAddress, lovelace: "100000000", assets: [], datumType: options.inline ? "inline" : "hash", datum: raw, datumHash: DatumHash.toHex(Data.toDatumHash(Data.fromCBORHex(raw)))};
  const sourceView = jpgValueSourceFromUtxo(decodeUTxO(source), options.inline ? undefined : authenticateDatum(raw, source.datumHash!));
  const order = parseJpgValueOffer(sourceView);
  const selected: MarketPaymentSelection[] = options.wildcard ? [{payoutIndex: 0, policyId: aliasUnit, assets: [{unit: aliasUnit, quantity: "3"}]}] : [];
  const offer: Offer = {id: "jpg-v2-offer:" + source.txHash + "#1", venue: "jpg-v2", chain: "cardano", utxo: {txHash: source.txHash, index: source.index}, marketProfile: "jpg-v2-swap", marketAddress: sourceAddress, marketOrder: order.manifest, kind: order.kind, policyId: order.policyId, assetName: order.assetName, offeror: order.manifest.refundAddress, amountLovelace: order.price.toString()};
  const askRaw = Data.toCBORHex(c(hexToBytes(aliasActorKey), [c(plutusAddress(aliasWallet), expected(100_000_000n))]));
  const ask: PublicUTxO = {txHash: "a0".repeat(32), index: 0, address: sourceAddress, lovelace: "4000000", assets: [{unit: aliasUnit, quantity: "4"}, {unit: aliasUnused, quantity: "9"}], datumType: "hash", datum: askRaw, datumHash: DatumHash.toHex(Data.toDatumHash(Data.fromCBORHex(askRaw)))};
  const askView = jpgValueSourceFromUtxo(decodeUTxO(ask), authenticateDatum(askRaw, ask.datumHash!));
  const askOrder = parseJpgPairedSource(askView);
  const listing: Listing = {id: "jpg-v2:" + ask.txHash + "#0", venue: "jpg-v2", chain: "cardano", utxo: {txHash: ask.txHash, index: ask.index}, marketProfile: "jpg-v2-swap", marketAddress: sourceAddress, marketOwnerKey: aliasActorKey, marketOrder: askOrder.manifest, seller: askOrder.manifest.refundAddress, priceLovelace: askOrder.price.toString(), name: "Original JPG source", image: "", asset: {unit: aliasUnit, policyId: aliasUnit, assetName: "", quantity: "4"}, collectionPolicyId: aliasUnit};
  const rows: PublicUTxO[] = [source, ...(options.paired ? [ask] : []),
    {txHash: "b0".repeat(32), index: 0, address: options.secondKey ? aliasSecondWallet : aliasWallet, lovelace: "50000000", assets: [{unit: aliasUnit, quantity: "25"}, {unit: aliasUnused, quantity: "1"}]},
    {txHash: "b1".repeat(32), index: 0, address: aliasWallet, lovelace: "60000000", assets: []},
    {txHash: "b2".repeat(32), index: 0, address: aliasWallet, lovelace: "60000000", assets: []},
  ];
  const intent: TxIntent = options.nativeAlias ? {kind: "accept-offer", chain: "cardano", venue: "jpg-v2", aggroService: false, description: "Reject a native recipient alias", notes: [], payouts: [], build: {action: "accept-offer", offer, ...(options.paired ? {listing} : {}), selectedPayments: selected}} : options.paired ? jpgPairedValueIntent(offer, listing, aliasWallet, selected, addresses) : valueOfferIntent(offer, "accept-offer", aliasWallet, selected, addresses);
  const prepared = () => {
    const paired = options.paired ? planJpgPairedValue(askView, sourceView, aliasWallet, aliasProtocol, selected, addresses) : undefined;
    const settlement = paired ?? planJpgValueOffer(sourceView, "accept-offer", aliasWallet, aliasProtocol, selected, addresses);
    const result = structuredClone(intent);
    if (result.build?.action !== "accept-offer") throw new Error("Missing offer action.");
    result.build.offer.marketOrder = settlement.manifest;
    result.build.offer.marketTerms = settlement.terms;
    if (paired && result.build.listing) {
      result.build.listing.marketOrder = paired.askManifest;
      result.build.listing.marketTerms = {payouts: [], sellerLovelace: "0", royaltyLovelace: "0", venueFeeLovelace: "0", depositLovelace: ask.lovelace, escrowLovelace: ask.lovelace, nftDepositLovelace: "0"};
    }
    result.payouts = settlement.presentation;
    return {intent: result, settlement};
  };
  return {options, addresses, firstAlias, secondAlias, raw, source, sourceView, order, offer, askRaw, ask, askView, listing, selected, rows, intent, prepared};
}
