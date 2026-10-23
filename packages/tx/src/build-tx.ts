import { isJpgOwnerCancelBatchBuild, buildJpgOwnerCancelBatchOperation } from "./jpg-owner-cancel-batch.ts";
import { isJpgGeneralBatchBuild } from "./jpg-general-batch.ts";
import { buildJpgGeneralBatchOperation } from "./jpg-general-batch-browser-flow.ts";
import { isTokenRiotCompleteBuild, buildTokenRiotCompleteOperation } from "./tokenriot-complete-browser-flow.ts";
import {isCnftEscrowBatch,buildCnftEscrowBatch} from "./cnft-escrow-batch.ts";
import { checkComposableValueWallet, planComposableValueBasket, composableValueRedeemer, prepareComposedValueFinal, assertComposedValueFinal } from "./composable-value-basket.ts";
import { isLegacyJpgValueBuild, buildLegacyJpgValueOperation } from "./legacy-jpg-value-browser-flow.ts";
import { isJpgValueOfferBuild, buildJpgValueOfferOperation } from "./jpg-value-offer-browser-flow.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderManifestKey, marketOrderSource } from "./market-order-manifest.ts";
import { isVenueValueBuild, buildVenueValueOperation } from "./venue-value-browser-flow.ts";
import { isJpgValueAskBuild, buildJpgValueAskOperation } from "./jpg-value-ask-browser-flow.ts";
import { isJpgGeneralBuild, buildJpgGeneralOperation } from "./jpg-general-browser-flow.ts";
import { isJpgV3BasketBuild, buildJpgV3BasketOperation } from "./jpg-v3-basket-browser-flow.ts";
import {
  Address,
  Assets,
  Data,
  DatumHash,
  Ed25519Signature,
  InlineDatum,
  KeyHash,
  Mint,
  NativeScripts,
  ScriptHash,
  Time,
  Transaction,
  TransactionBody,
  TransactionHash,
  TransactionInput,
  TransactionWitnessSet,
  TxOut,
  VKey,
  mainnet,
  type UTxO,
} from "@evolution-sdk/evolution";
import type {
  Listing,
  Offer,
  TxBuildSpec,
  TxIntent,
  Venue,
} from "@aggro/types";
import { SERVICE_ADDRESS, TX_SERVICE_FEE, NFT_OUTPUT_LOVELACE, VENUE_LABEL, BULK_TX_ASSET_CAP, venueCan, marketComposition, sourceOfferCompatibility } from "@aggro/types";
import { aggroServiceFee, feeOperationAssetCount, feeQuoteServiceFee, type FeeQuote, royaltyAmount, sellerProceeds } from "./fees.ts";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import { type ChainClient } from "./evolution.ts";
import { bytesToHex, splitUnit } from "./hex.ts";
import type { NetworkId } from "./network.ts";
import {
  PayRole,
  askDatum,
  askRedeemer,
  bidDatum,
  bidRedeemer,
  parseAskDatum,
  parseBidDatum,
  parseRegistryDatum,
  payTag,
  serviceTag,
  type BidDatumFields,
} from "./plutus-data.ts";
import {
  addressFromPaymentStake,
  aggroScripts,
  contractRelease,
  paymentKeyHashHex,
  stakeKeyHex,
  serviceAddressForNetwork,
  type AggroScripts,
} from "./scripts.ts";
import {
  listingFieldsFrom,
  resolveVenueOrder,
  resolveTokenRiotConfiguration,
  tokenRiotInputFromUtxo,
  venueOrderOwner,
  type ListingFields,
  type ResolvedVenueOrder,
  type VenueScriptCache,
} from "./venue-spend.ts";
import { assertEvaluationBudgets, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, serializeWalletWitnessTransaction, transactionRedeemers, withDatumWitnesses, type AuthenticatedDatum } from "./datum-witness.ts";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { jpgRedeemer } from "./jpg-market.ts";
import { jabRedeemer } from "./jab-market.ts";
import { wayupCancellationAuthority, wayupRedeemer } from "./wayup-market.ts";
import { assertTokenRiotInputComposition, authenticateTokenRiotOrder, tokenRiotPayToFromAddress, tokenRiotRedeemer, type TokenRiotAuthenticatedOrder, type TokenRiotValidity } from "./tokenriot-market.ts";
import { sameWallet } from "./address.ts";
import { assertPreparedForeignTerms, planForeignJpgBuy, planForeignLegacyBuy, planForeignJpgOffer, planForeignJabBuy, planForeignJabOffer, planForeignWayupBuy, planForeignTokenRiotBuy, planForeignTokenRiotRemove, normalizeForeignOutput, type ForeignOutput } from "./foreign-settlement.ts";
import { intentSettlementAmounts } from "./intents.ts";
import { legacyMarketRedeemer, planLegacyRecovery } from "./legacy-market.ts";
import { assertLegacyFeeReceipt, legacyFeeReceipt, type LegacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { legacyFeePolicy } from "./legacy-fee-policy.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { isTokenRiotBuild, buildTokenRiotOperation } from "./tokenriot-browser-flow.ts";
import { buildCnftExchangeOperation, isCnftExchangeBuild } from "./cnft-exchange-browser.ts";
import { buildCnftAuctionOperation, isCnftAuctionBuild } from "./cnft-auction-browser.ts";
import { isFliprNativeBuild, buildFliprNativeOperation } from "./flipr-native-browser-flow.ts";
import { normalizeJpgPairProceeds } from "./jpg-pair-minimum.ts";
import { assertFinalCnftOperation, buildCnftOperation, isCnftBuild, type CnftOperation } from "./cnft-browser-flow.ts";

import { assertFinalJabLegacyOperation, buildJabLegacyOperation, isJabLegacyBuild, jabLegacyOperationFor, jabLegacyServiceOutput, jabLegacyServiceTotal } from "./jab-legacy-browser-flow.ts";

export type BuildWallet = {
  changeAddress: string;
  feeQuote?: FeeQuote;
  /** Internal builder expectation, overwritten from the operation before construction. */
  expectedServiceLovelace?: bigint;
  expectedServiceAddress?: string;
  /** Internal operation inputs; reset by buildUnsignedTx before construction. */
  operationWalletSpends?: Map<string, Set<string>>;
  operationDatums?: AuthenticatedDatum[];
  operationOutputCount?: number;
  operationServiceRequired?: boolean;
  operationForeign?: boolean;
  operationValidity?: TokenRiotValidity;
  operationTokenRiot?: { address: string; network: NetworkId; cache: VenueScriptCache; order: TokenRiotAuthenticatedOrder; configuration?: ResolvedVenueOrder["tokenRiotConfiguration"] };
  operationLegacy?: { owner: string; refundAddress: string; sourceId: string; datumHash: string; requiresOwnerInput: boolean };
  operationLegacySettlement?: { kind: "buy" | "fill"; source: UTxO.UTxO; datumHash: string; signer: string; redeemer: Data.Constr; receipt?: LegacyFeeReceipt; cnft?: CnftOperation };
  addresses?: string[];
  stakeAddress?: string | null;
};

export type BuiltTx = {
  cbor: string;
  hash: string;
};

type QueryClient = ChainClient;

const WALLET_ADDRESS_SCAN = 200;

function fail(message: string): never {
  throw new Error(message);
}

function causeMessage(error: unknown): string {
  if (error instanceof Error && error.message) return error.message;
  if (error && typeof error === "object" && "message" in error) {
    const message = (error as { message?: unknown }).message;
    if (typeof message === "string" && message.trim()) return message;
  }
  return "Transaction build failed.";
}

function addr(bech32: string): Address.Address {
  try {
    return Address.fromBech32(bech32);
  } catch {
    fail(`Not a Cardano address: ${bech32.slice(0, 24)}`);
  }
}

function inlineDatum(data: Data.Data) {
  return new InlineDatum.InlineDatum({ data });
}

function spentRef(utxo: UTxO.UTxO): { txHash: string; index: number } {
  return {
    txHash: TransactionHash.toHex(utxo.transactionId),
    index: Number(utxo.index),
  };
}

function tagDatum(utxo: UTxO.UTxO, role: number) {
  const ref = spentRef(utxo);
  return inlineDatum(payTag(ref.txHash, ref.index, role));
}

function payKey(vkh: string, stake: string | null | undefined, network: NetworkId) {
  return addr(addressFromPaymentStake(vkh, stake, network));
}

function shownLovelace(intent: TxIntent, labels: readonly string[]): bigint {
  let sum = 0n;
  for (const row of intent.payouts) {
    if (row.label && labels.includes(row.label)) sum += BigInt(row.lovelace);
  }
  return sum;
}

function assertShownAmount(label: string, onChain: bigint, shown: bigint) {
  if (shown !== onChain) {
    fail(
      `On-chain ${label} is ${onChain.toString()} lovelace. The confirmation showed ${shown.toString()}. Refresh and confirm again.`,
    );
  }
}

function assertShownSplit(intent: TxIntent | undefined, seller: bigint, royalty: bigint) {
  if (!intent) return;
  const shown = intentSettlementAmounts(intent);
  assertShownAmount("royalty", royalty, shown.royalty);
  assertShownAmount("proceeds", seller, shown.seller);
}

function assertShownBuy(intent: TxIntent | undefined, seller: bigint, royalty: bigint, service: bigint) {
  if (!intent) return;
  assertShownSplit(intent, seller, royalty);
  assertShownAmount("service fee", service, shownLovelace(intent, ["Aggro service fee"]));
}

type RegistryHit = { utxo: UTxO.UTxO; bps: bigint; ownerVkh: string; ownerStake: string | null };

async function requireFillable(client: QueryClient, scripts: AggroScripts, registry: RegistryHit, price: bigint, holder: string | null, deposit: bigint, role: number) {
  const protocol = await client.getProtocolParameters();
  const seller = sellerProceeds(price,registry.bps), royalty = royaltyAmount(price,registry.bps);
  const recipients = [
    { address: holder ?? addressFromPaymentStake("00".repeat(28),"00".repeat(28),scripts.network), amount: seller+deposit, role },
    { address: addressFromPaymentStake(registry.ownerVkh,registry.ownerStake,scripts.network), amount: royalty, role: PayRole.Royalty },
  ];
  for (const item of recipients) {
    if (item.amount===0n) continue;
    const output = new TxOut.TransactionOutput({ address: addr(item.address),assets: Assets.fromLovelace(item.amount),datumOption: inlineDatum(payTag("00".repeat(32),65535,item.role)) });
    const minimum = protocol.coinsPerUtxoByte*(160n+BigInt(TxOut.toCBORBytes(output).length));
    if (item.amount<minimum) fail(`Price or royalty is below the minimum UTxO for settlement (${minimum} lovelace).`);
  }
}

async function loadRegistry(
  client: QueryClient,
  scripts: AggroScripts,
  policyId: string,
  authoritative = false,
): Promise<RegistryHit> {
  const policy = ScriptHash.toHex(ScriptHash.fromScript(scripts.registry));
  const unit = `${policy}${policyId}`;
  const rows = client.getUtxosWithUnit ? await client.getUtxosWithUnit(addr(scripts.registryAddress),unit) : await client.getUtxos(addr(scripts.registryAddress));
  const hits = rows.filter((row) => {
    try {
      return Assets.getByUnit(row.assets, unit) === 1n;
    } catch {
      return false;
    }
  });
  let hit = hits[0];
  if (!hit || hits.length !== 1) {
    fail(
      hits.length > 1
        ? "This collection has more than one royalty registry token."
        : "This collection has no royalty registry yet.",
    );
  }
  if (authoritative) {
    const expected = utxoId(hit);
    const current = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: hit.transactionId, index: hit.index })]);
    hit = current[0];
    if (current.length !== 1 || !hit || utxoId(hit) !== expected || Address.toBech32(hit.address) !== scripts.registryAddress || Assets.getByUnit(hit.assets, unit) !== 1n) fail("The royalty registry changed or is no longer current. Review the exact-source listing again.");
  }
  const data = inlineData(hit);
  const parsed = data ? parseRegistryDatum(data) : null;
  if (!parsed || parsed.policyId !== policyId) {
    fail("Royalty registry datum does not match this policy.");
  }
  return { utxo: hit, bps: parsed.royaltyBps, ownerVkh: parsed.ownerVkh, ownerStake: parsed.ownerStake ?? null };
}

function sellerValue(utxo: UTxO.UTxO, policyId: string, assetName: string, lovelace: bigint) {
  const listed = `${policyId}${assetName}`;
  let assets = Assets.fromLovelace(lovelace);
  for (const unit of Assets.getUnits(utxo.assets)) {
    if (unit === "lovelace" || unit === listed) continue;
    const { policyId: extraPolicy, assetName: extraName } = splitUnit(unit);
    assets = Assets.merge(
      assets,
      Assets.fromHexStrings(extraPolicy, extraName, Assets.getByUnit(utxo.assets, unit), 0n),
    );
  }
  return assets;
}

function utxoId(utxo: UTxO.UTxO): string {
  return `${TransactionHash.toHex(utxo.transactionId)}#${utxo.index}`;
}

function recordVenueDatum(wallet: BuildWallet, resolved: ResolvedVenueOrder): void {
  wallet.operationForeign = true;
  if (resolved.datumWitness && !wallet.operationDatums?.some(item => item.hash === resolved.datumWitness!.hash)) (wallet.operationDatums ??= []).push(resolved.datumWitness);
}

function requireWalletOwner(wallet: BuildWallet, key: string): void {
  if (![wallet.changeAddress, ...(wallet.addresses ?? [])].some(address => paymentKeyHashHex(address) === key)) fail("This connected wallet does not control the live marketplace owner key.");
}

function requireVenueWalletOwner(wallet: BuildWallet, resolved: ResolvedVenueOrder): string {
  const owner = venueOrderOwner(resolved).key;
  if (resolved.wayupDatum) {
    if (![wallet.changeAddress, ...(wallet.addresses ?? [])].some(address => wayupCancellationAuthority(resolved.wayupDatum!, address))) fail("This connected wallet does not control the live Wayup payment or stake owner key.");
  } else requireWalletOwner(wallet, owner);
  return owner;
}

function foreignRedeemer(resolved: ResolvedVenueOrder, action: "buy" | "cancel", offset = 0, buyerAddress?: string): Data.Data {
  if(resolved.valueBasket)return composableValueRedeemer(action,offset);
  if (resolved.recovery) { if (action !== "cancel") fail("This source permits owner recovery only."); return resolved.recovery.redeemer; }
  if (resolved.legacy) return legacyMarketRedeemer(resolved.legacy.profile, action);
  const jpg = resolved.jpgDatum ?? resolved.jpg;
  if (jpg) return action === "buy" ? jpgRedeemer.buy(jpg.abi, offset) : jpgRedeemer.cancel(jpg.abi);
  if (resolved.jabAsk || resolved.jabOffer) return action === "buy" ? jabRedeemer.accept() : jabRedeemer.cancel();
  if (resolved.wayup) return action === "buy" ? wayupRedeemer.buy(offset) : wayupRedeemer.cancel();
  if (resolved.tokenRiot) {
    if (action === "cancel") return tokenRiotRedeemer.remove();
    if (!buyerAddress) fail("Token Riot buy requires its exact buyer address.");
    return tokenRiotRedeemer.buy(tokenRiotPayToFromAddress(buyerAddress));
  }
  fail("The live script has no verified action redeemer.");
}

function prepareLegacyRecovery(wallet: BuildWallet, resolved: ResolvedVenueOrder, utxo: UTxO.UTxO, network: NetworkId): void {
  if (!resolved.legacy || !resolved.datumWitness || utxo.datumOption?._tag !== "DatumHash") fail("Legacy recovery requires the original authenticated hash datum.");
  if (wallet.operationLegacy && wallet.operationLegacy.sourceId !== utxoId(utxo)) fail("Legacy recovery requires a separate transaction for each source order.");
  const ownerAddress = [wallet.changeAddress, ...(wallet.addresses ?? [])].find(address => { const parsed = addr(address); return parsed.networkId === 1 && parsed.paymentCredential._tag === "KeyHash" && KeyHash.toHex(parsed.paymentCredential) === resolved.legacy!.owner; });
  if (!ownerAddress) fail("This wallet has no matching legacy owner payment address.");
  const plan = planLegacyRecovery({ profile: resolved.legacy.profile, sourceAddress: Address.toBech32(utxo.address), datumType: "hash", datumCbor: resolved.datumWitness.cbor, datumHash: DatumHash.toHex(utxo.datumOption), inputLovelace: Assets.lovelaceOf(utxo.assets), inputAssets: Assets.getUnits(utxo.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(utxo.assets, unit).toString() })), ownerAddress, network });
  wallet.operationLegacy = { owner: plan.datum.owner, refundAddress: plan.refundAddress, sourceId: utxoId(utxo), datumHash: resolved.datumWitness.hash, requiresOwnerInput: plan.requiresOwnerInput };
}

function legacyOrdinaryOwnerInput(input: UTxO.UTxO, owner: string): boolean {
  return !input.datumOption && !input.scriptRef && input.address.networkId === 1 && input.address.paymentCredential._tag === "KeyHash" && KeyHash.toHex(input.address.paymentCredential) === owner;
}

function legacyOrdinaryWalletInput(input: UTxO.UTxO, wallet: BuildWallet): boolean {
  return !input.datumOption && !input.scriptRef && input.address.networkId === 1 && input.address.paymentCredential._tag === "KeyHash" && [wallet.changeAddress, ...(wallet.addresses ?? [])].includes(Address.toBech32(input.address));
}

function prepareLegacySettlement(wallet: BuildWallet, resolved: ResolvedVenueOrder, source: UTxO.UTxO, kind: "buy" | "fill", signer: string, network: NetworkId): void {
  if (!resolved.legacy || !resolved.datumWitness || source.datumOption?._tag !== "DatumHash" || source.index < 0n || source.index > 65535n || wallet.operationLegacy || wallet.operationLegacySettlement) fail("A legacy settlement requires exactly one authenticated source order.");
  const release = contractRelease(network);
  let receipt: LegacyFeeReceipt | undefined;
  if (kind === "buy") {
    const authorization = wallet.feeQuote?.feeAuthorizationKeyHash;
    if (network !== "mainnet" || release.serviceFeeVersion !== "holder-v1" || !authorization || authorization !== release.feeAuthorizationKeyHash || authorization === signer) fail("Legacy purchases require the pinned holder-v1 private fee authorization quote.");
    receipt = legacyFeeReceipt(authorization, spentRef(source));
  } else if (resolved.legacy.profile !== "jpg-legacy-offers" || wallet.feeQuote || wallet.operationServiceRequired !== false || wallet.expectedServiceLovelace !== 0n) fail("Existing legacy offer fills must be service-free.");
  wallet.operationLegacySettlement = { kind, source, datumHash: resolved.datumWitness.hash, signer, redeemer: legacyMarketRedeemer(resolved.legacy.profile, kind === "buy" ? "buy" : "fill"), receipt };
}

function collectLegacyOwnerInput(builder: ReturnType<QueryClient["newTx"]>, wallet: BuildWallet, available: UTxO.UTxO[]) {
  const legacy = wallet.operationLegacy;
  if (!legacy?.requiresOwnerInput) return builder;
  const ordinary = available.filter(input => legacyOrdinaryOwnerInput(input, legacy.owner)).sort((a, b) => Assets.lovelaceOf(a.assets) > Assets.lovelaceOf(b.assets) ? -1 : 1);
  const adaOnly = ordinary.filter(input => Assets.getUnits(input.assets).every(unit => unit === "lovelace"));
  // Reserve the sole ADA-only output for collateral when funding must share
  // a wallet output with native assets; return those assets explicitly below.
  const input = adaOnly.length > 1 ? adaOnly[0] : ordinary.find(input => Assets.getUnits(input.assets).some(unit => unit !== "lovelace")) ?? adaOnly[0];
  if (!input) fail("CNFT v2 recovery requires an ordinary owner wallet input and separate collateral.");
  return recordWalletSpend(wallet, input) ? builder.collectFrom({ inputs: [input] }) : builder;
}

async function tokenRiotOperationValidity(client: QueryClient, wallet: BuildWallet): Promise<TokenRiotValidity> {
  if (wallet.operationValidity) return wallet.operationValidity;
  if (!client.getCurrentTime) fail("Token Riot requires the authoritative mainnet chain clock.");
  const now = await client.getCurrentTime(), expiry = transactionValidityDeadline(now, wallet.feeQuote, "mainnet");
  const validity = { from: now / 1000n * 1000n, until: expiry / 1000n * 1000n };
  if (validity.until <= now) fail("Token Riot validity has expired. Refresh before signing.");
  wallet.operationValidity = validity;
  return validity;
}

function payForeignOutput(builder: ReturnType<QueryClient["newTx"]>, output: ForeignOutput) {
  return builder.payToAddress({ address: addr(output.address), assets: output.assets, datum: output.datum === undefined ? undefined : inlineDatum(output.datum), autoMinUtxo: false });
}

function assertForeignOutputs(tx: Transaction.Transaction, expected: readonly { index: number; output: ForeignOutput }[]): void {
  for (const { index, output } of expected) {
    const actual = tx.body.outputs[index];
    if (!actual || Address.toBech32(actual.address) !== output.address || actual.scriptRef || Assets.getUnits(actual.assets).length !== Assets.getUnits(output.assets).length || Assets.getUnits(output.assets).some(unit => Assets.getByUnit(actual.assets, unit) !== Assets.getByUnit(output.assets, unit)) || (output.datum === undefined ? actual.datumOption !== undefined : actual.datumOption?._tag !== "InlineDatum" || Data.toCBORHex(actual.datumOption.data) !== Data.toCBORHex(output.datum))) fail("Finished transaction changed a marketplace recipient, ordered payout, value, or datum.");
  }
}

/** Track wallet inputs already collected by an operation, with assets sent to its outputs. */
function recordWalletSpend(wallet: BuildWallet, input: UTxO.UTxO, outgoingUnit?: string): boolean {
  const spends = wallet.operationWalletSpends ??= new Map();
  const id = utxoId(input), existing = spends.get(id), outgoing = existing ?? new Set<string>();
  if (outgoingUnit) outgoing.add(outgoingUnit);
  spends.set(id, outgoing);
  return existing === undefined;
}

function utxoHasUnit(utxo: UTxO.UTxO, unit: string, quantity = 1n): boolean {
  try {
    return Assets.getByUnit(utxo.assets, unit) >= quantity;
  } catch {
    return false;
  }
}

function quantityOf(listing: Listing): bigint {
  return BigInt(listing.asset.quantity ?? "0");
}

function requireAggro(venue: Venue | string, action: string): void {
  if (venue !== "aggro") {
    const label = (VENUE_LABEL as Record<string, string>)[venue] ?? venue;
    fail(`${action} on ${label} is only supported on Aggro Ask/Bid.`);
  }
}

function inlineData(utxo: UTxO.UTxO) {
  const option = utxo.datumOption;
  if (option && option._tag === "InlineDatum") return option.data;
  return null;
}

async function fetchUtxo(
  client: QueryClient,
  ref: { txHash: string; index: number },
): Promise<UTxO.UTxO> {
  const inputs = [
    new TransactionInput.TransactionInput({
      transactionId: TransactionHash.fromHex(ref.txHash),
      index: BigInt(ref.index),
    }),
  ];
  const found = await client.getUtxosByOutRef(inputs);
  const utxo = found[0];
  if (!utxo) fail("That UTxO is gone - it may already have been spent.");
  return utxo;
}

export async function loadWalletUtxos(
  client: QueryClient,
  wallet: BuildWallet,
): Promise<UTxO.UTxO[]> {
  const listed = [
    ...new Set([wallet.changeAddress, ...(wallet.addresses ?? [])]),
  ].filter(Boolean);
  if (listed.length > WALLET_ADDRESS_SCAN) fail("Too many wallet addresses.");
  for (const address of listed) if (addr(address).networkId !== addr(wallet.changeAddress).networkId) fail("Wallet addresses do not share the change address network.");
  if (client.getUtxosForAddresses) {
    const batch = await client.getUtxosForAddresses(listed);
    if (batch.length === 0) fail("No wallet UTxOs on these addresses. Fund the wallet with ADA and try again.");
    if (batch.length>5000) fail("Wallet lookup exceeds its safe limit.");
    const seen = new Set<string>();
    return batch.filter(row => {
      if (!listed.includes(Address.toBech32(row.address))) fail("Wallet query returned an unrelated address.");
      const key = utxoId(row); if (seen.has(key)) return false; seen.add(key); return true;
    });
  }
  const out: UTxO.UTxO[] = [];
  const seen = new Set<string>();
  const failures: string[] = [];
  for (const address of listed.slice(0, WALLET_ADDRESS_SCAN)) {
    if (addr(address).networkId !== addr(wallet.changeAddress).networkId) fail("Wallet addresses do not share the change address network.");
    try {
      const batch = await client.getUtxos(addr(address));
      for (const utxo of batch) {
        const id = utxoId(utxo);
        if (seen.has(id)) continue;
        seen.add(id);
        out.push(utxo);
      }
    } catch (error) {
      failures.push(causeMessage(error));
    }
  }
  if (failures.length) fail("Could not load every wallet address. Retry before signing.");
  if (out.length === 0) {
    const detail = failures[0] ? ` ${failures[0]}` : "";
    fail(`No wallet UTxOs on this address. Fund it with ADA and try again.${detail}`);
  }
  return out;
}

function findUnit(
  utxos: readonly UTxO.UTxO[],
  unit: string,
  quantity = 1n,
): UTxO.UTxO {
  const hit = utxos.find((utxo) => utxoHasUnit(utxo, unit, quantity));
  if (!hit) fail("This wallet does not hold that asset.");
  return hit;
}

function nftAssets(
  policyId: string,
  assetName: string,
  quantity: bigint,
  lovelace = NFT_OUTPUT_LOVELACE,
) {
  return Assets.fromHexStrings(policyId, assetName, quantity, lovelace);
}

function askFieldsFrom(utxo: UTxO.UTxO, listing: Listing): ListingFields {
  return listingFieldsFrom(utxo, listing);
}

function bidFieldsFrom(utxo: UTxO.UTxO, _offer: Offer): BidDatumFields {
  const data = inlineData(utxo);
  const parsed = data ? parseBidDatum(data) : null;
  if (!parsed) fail("Bid datum is missing an offeror and amount.");
  return parsed;
}

export async function finishTransaction(
  client: QueryClient,
  builder: ReturnType<QueryClient["newTx"]>,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
  check?: (tx: Transaction.Transaction) => void,
): Promise<BuiltTx> {
  const now = client.getCurrentTime ? await client.getCurrentTime() : BigInt(Date.now());
  const quoteExpiry = transactionValidityDeadline(now, wallet.feeQuote);
  if (wallet.feeQuote && addr(wallet.changeAddress).networkId !== (wallet.feeQuote.network === "mainnet" ? 1 : 0)) fail("Fee quote network differs from this transaction.");
  const from = wallet.operationValidity?.from ?? now;
  const to = wallet.operationValidity?.until ?? quoteExpiry;
  if (to <= now) fail("Fee quote has expired; refresh before signing.");
  if (from >= to || wallet.feeQuote && to > quoteExpiry) fail("Checked protocol validity is incompatible with the fee quote expiry. Refresh before signing.");
  const legacySettlement = wallet.operationLegacySettlement;
  const jabLegacy = jabLegacyOperationFor(wallet);
  const payerKey = wallet.feeQuote ? paymentKeyHashHex(wallet.changeAddress) : undefined;
  if (payerKey) builder = builder.addSigner({ keyHash: KeyHash.fromHex(payerKey) });
  const evidence = wallet.feeQuote?.holderEvidence ?? [];
  const authorization = wallet.feeQuote?.feeAuthorizationKeyHash;
  const release = authorization ? contractRelease(wallet.feeQuote!.network as NetworkId) : undefined;
  if (authorization && (release?.serviceFeeVersion !== "holder-v1" || authorization !== release.feeAuthorizationKeyHash)) fail("Fee quote authorization key differs from the approved release.");
  if (wallet.expectedServiceLovelace !== undefined && wallet.expectedServiceLovelace < 2_000_000n && wallet.operationServiceRequired !== false && !authorization) fail("Discounted fee needs the approved release authorization key.");
  // addSigner reserves a complete Ed25519 witness in the SDK's fee estimator.
  // Native requireSig reserves the private witness without changing V1's
  // txInfoSignatories. Ordinary funding keys are estimated by the SDK too.
  if (authorization && !legacySettlement) builder = builder.addSigner({ keyHash: KeyHash.fromHex(authorization) });
  const evidenceIds = new Set(evidence.map(item => `${item.outRef.txHash}#${item.outRef.index}`));
  const protocol = await client.getProtocolParameters();
  if (protocol.coinsPerUtxoByte <= 0n) fail("Protocol minimum UTxO cost is unavailable.");
  const returnOrdinaryAssets = (selected: ReturnType<QueryClient["newTx"]>, proofs: Array<{ input: UTxO.UTxO; outgoing?: ReadonlySet<string> }>) => {
    if (!proofs.length) return selected;
    let retained = Assets.fromLovelace(0n);
    for (const { input, outgoing } of proofs) for (const unit of Assets.getUnits(input.assets)) {
      if (unit === "lovelace" || outgoing?.has(unit)) continue;
      retained = Assets.merge(retained, Assets.fromHexStrings(unit.slice(0, 56), unit.slice(56), Assets.getByUnit(input.assets, unit), 0n));
    }
    let minimum = 0n;
    for (let attempt = 0; attempt < 4; attempt++) {
      const output = new TxOut.TransactionOutput({ address: addr(wallet.changeAddress), assets: Assets.merge(retained, Assets.fromLovelace(minimum)) });
      const next = protocol.coinsPerUtxoByte * (160n + BigInt(TxOut.toCBORBytes(output).length));
      if (next === minimum) break;
      minimum = next;
    }
    return selected.payToAddress({ address: addr(wallet.changeAddress), assets: Assets.merge(retained, Assets.fromLovelace(minimum)), autoMinUtxo: false });
  };
  const references: UTxO.UTxO[] = [];
  const explicitProofs: Array<{ input: UTxO.UTxO; outgoing: ReadonlySet<string> }> = [];
  let fallbackBuilder: ReturnType<QueryClient["newTx"]> | undefined;
  if (wallet.operationLegacy) {
    const legacy = wallet.operationLegacy;
    if (wallet.operationServiceRequired !== false || wallet.feeQuote || wallet.expectedServiceLovelace !== 0n) fail("Legacy owner recovery must be service-free and independently confirmed.");
    available = available.filter(input => legacyOrdinaryOwnerInput(input, legacy.owner));
    for (const [id, outgoing] of wallet.operationWalletSpends ?? []) {
      const input = available.find(input => utxoId(input) === id);
      if (!input) fail("Legacy recovery selected an incompatible wallet input.");
      explicitProofs.push({ input, outgoing });
    }
    const nativeProofs = explicitProofs.filter(proof => Assets.getUnits(proof.input.assets).some(unit => unit !== "lovelace"));
    if (nativeProofs.length) {
      builder = returnOrdinaryAssets(builder, nativeProofs);
      wallet.operationOutputCount = (wallet.operationOutputCount ?? 0) + 1;
    }
    const explicitIds = new Set(explicitProofs.map(proof => utxoId(proof.input)));
    available = available.filter(input => !explicitIds.has(utxoId(input)));
  }
  if (legacySettlement) {
    available = available.filter(input => legacyOrdinaryWalletInput(input, wallet));
    for (const [id, outgoing] of wallet.operationWalletSpends ?? []) {
      const input = available.find(input => utxoId(input) === id);
      if (!input) fail("Legacy settlement selected an incompatible wallet input.");
      explicitProofs.push({ input, outgoing });
    }
  }
  if (evidence.length) {
    const resolved = await client.getUtxosByOutRef(evidence.map(item => new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(item.outRef.txHash), index: BigInt(item.outRef.index) })));
    for (const item of evidence) {
      const input = resolved.find(row => utxoId(row) === `${item.outRef.txHash}#${item.outRef.index}`);
      if (!input || Address.toBech32(input.address) !== item.holderAddress || paymentKeyHashHex(item.holderAddress) !== item.holderPaymentKey || !utxoHasUnit(input, item.unit) || input.datumOption || input.scriptRef) fail("Holder evidence is stale or is not an ordinary wallet NFT.");
      if (Assets.getByUnit(input.assets, item.unit) !== 1n || input.address.networkId !== addr(wallet.changeAddress).networkId || ![wallet.changeAddress, ...(wallet.addresses ?? [])].includes(item.holderAddress)) fail("Holder evidence does not belong to this active wallet.");
      const outgoing = wallet.operationWalletSpends?.get(utxoId(input));
      if (outgoing) {
        if (outgoing.has(item.unit)) fail("A holder evidence NFT cannot be listed or sold by the same transaction.");
        if (!explicitProofs.some(proof => utxoId(proof.input) === utxoId(input))) explicitProofs.push({ input, outgoing });
      } else if (legacySettlement) {
        if (recordWalletSpend(wallet, input)) builder = builder.collectFrom({ inputs: [input] });
        if (!explicitProofs.some(proof => utxoId(proof.input) === utxoId(input))) explicitProofs.push({ input, outgoing: new Set() });
      } else if (!references.some(reference => utxoId(reference) === utxoId(input))) references.push(input);
      if (!legacySettlement) builder = builder.addSigner({ keyHash: KeyHash.fromHex(item.holderPaymentKey) });
    }
    if (!legacySettlement) builder = returnOrdinaryAssets(builder, explicitProofs);
    if (references.length) {
      fallbackBuilder = client.newTx().compose(builder);
      builder = builder.readFrom({ referenceInputs: references });
    }
    available = available.filter(input => !evidenceIds.has(utxoId(input)));
  }
  if (legacySettlement) {
    const retainedProofs = explicitProofs.filter(proof => Assets.getUnits(proof.input.assets).some(unit => unit !== "lovelace" && !proof.outgoing.has(unit)));
    if (retainedProofs.length) {
      builder = returnOrdinaryAssets(builder, retainedProofs);
      wallet.operationOutputCount = (wallet.operationOutputCount ?? 0) + 1;
    }
    const explicitIds = new Set(explicitProofs.map(proof => utxoId(proof.input)));
    available = available.filter(input => !explicitIds.has(utxoId(input)));
  }
  const complete = async (selected: ReturnType<QueryClient["newTx"]>, collateralTarget?: bigint) => (await selected.setValidity({ from, to }).build({ changeAddress: addr(wallet.changeAddress), availableUtxos: available, autoMinUtxo: false, ...(collateralTarget ? { setCollateral: collateralTarget } : {}) })).toTransaction();
  const boundedCollateralTarget = () => {
    if (!Number.isSafeInteger(protocol.maxCollateralInputs) || protocol.maxCollateralInputs < 1) fail("Protocol collateral input limit is unavailable.");
    // Evolution selects at most three inputs, ordered by descending ADA value.
    const collateralAda = available.filter(input => !input.scriptRef && Assets.getUnits(input.assets).every(unit => unit === "lovelace"))
      .map(input => Assets.lovelaceOf(input.assets)).sort((left, right) => left > right ? -1 : left < right ? 1 : 0)
      .slice(0, Math.min(3, protocol.maxCollateralInputs)).reduce((total, lovelace) => total + lovelace, 0n);
    return collateralAda > 0n && collateralAda < 5_000_000n ? collateralAda : undefined;
  };
  let tx: Transaction.Transaction;
  try { tx = await complete(builder, explicitProofs.length ? boundedCollateralTarget() : undefined); }
  catch (error) {
    // An ordinary wallet NFT can share its output with the only usable funding ADA.
    // Retry only funding failures, preserving every native asset at active change.
    if (!fallbackBuilder || !/(insufficient|not enough|no available|no utxos|funds|balance|coin selection)/i.test(causeMessage(error))) throw error;
    fallbackBuilder = returnOrdinaryAssets(fallbackBuilder.collectFrom({ inputs: references }), references.map(input => ({ input })));
    // Proof inputs stay outside availableUtxos, so collateral selection cannot use them.
    // A smaller ADA-only output can satisfy collateral. The finished-body check
    // below enforces the actual fee × protocol collateral percentage.
    tx = await complete(fallbackBuilder, boundedCollateralTarget());
  }
  if (wallet.operationDatums?.length) {
    const originalBytes = Transaction.toCBORBytes(tx).length;
    tx = withDatumWitnesses(tx, wallet.operationDatums, protocol);
    if (!Number.isSafeInteger(protocol.minFeeA) || protocol.minFeeA <= 0) fail("Protocol fee coefficient is unavailable.");
    // The SDK fee estimator omits hash-datum witnesses. Reserve their exact
    // extra bytes, plus the bounded CBOR width increase, from ordinary change.
    const extraFee = BigInt(serializeDatumTransaction(tx).length / 2 - originalBytes + 128) * BigInt(protocol.minFeeA);
    const outputs = [...tx.body.outputs];
    let changeIndex = -1;
    for (let index = outputs.length - 1; index >= (wallet.operationOutputCount ?? outputs.length); index--) {
      const output = outputs[index]!;
      if (Address.toBech32(output.address) === wallet.changeAddress && !output.datumOption && !output.scriptRef && Assets.lovelaceOf(output.assets) > extraFee) { changeIndex = index; break; }
    }
    if (changeIndex < 0) fail("Hash-datum witnesses need ordinary wallet change to fund their additional network fee.");
    const change = outputs[changeIndex]!;
    outputs[changeIndex] = new TxOut.TransactionOutput({ ...change, assets: Assets.merge(change.assets, Assets.fromLovelace(-extraFee)) });
    tx = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, outputs, fee: tx.body.fee + extraFee }) });
    tx = withDatumWitnesses(tx, wallet.operationDatums, protocol);
    if (serializeDatumTransaction(tx).length / 2 + (tx.body.requiredSigners?.length ?? 0) * 112 > protocol.maxTxSize) fail("Authenticated datum witnesses exceed the protocol transaction size limit.");
    const evaluated = await client.evaluateTx(tx);
    assertEvaluationBudgets(tx, evaluated);
  }
  if (wallet.operationForeign && !wallet.operationDatums?.length) {
    // The SDK may rebalance fees/change after evaluating a draft. Every foreign
    // adapter binds its exact final body and budgets before wallet review.
    const evaluated = await client.evaluateTx(tx);
    assertEvaluationBudgets(tx, evaluated);
  }
  if (payerKey && !tx.body.requiredSigners?.some(key => KeyHash.toHex(key) === payerKey)) fail("Finished transaction is missing the quoted payer's required signer.");
  for (const item of evidence) {
    const matches = (input: { transactionId: TransactionHash.TransactionHash; index: bigint }) => TransactionHash.toHex(input.transactionId) === item.outRef.txHash && Number(input.index) === item.outRef.index;
    const spent = tx.body.inputs.some(matches), referenced = tx.body.referenceInputs?.some(matches) ?? false;
    if (spent === referenced || (legacySettlement && !spent) || tx.body.collateralInputs?.some(matches) || (!legacySettlement && !tx.body.requiredSigners?.some(key => KeyHash.toHex(key) === item.holderPaymentKey)) || (tx.body.mint && (Mint.getByHex(tx.body.mint, item.policyId, item.unit.slice(56)) ?? 0n) !== 0n)) fail("Holder evidence requires its wallet witness and cannot be minted, collateral or both a reference and spend.");
    if (spent) {
      const carrying = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, item.unit) > 0n);
      if (carrying.length !== 1 || Assets.getByUnit(carrying[0]!.assets, item.unit) !== 1n || Address.toBech32(carrying[0]!.address) !== wallet.changeAddress || carrying[0]!.datumOption || carrying[0]!.scriptRef) fail("Spent holder NFT must return unchanged to ordinary active wallet change.");
    }
  }
  if (authorization && !legacySettlement && !tx.body.requiredSigners?.some(key => KeyHash.toHex(key) === authorization)) fail("Finished transaction is missing the fee authorization signer.");
  const budgets = transactionRedeemers(tx);
  if (budgets.length && (typeof protocol.maxTxExMem !== "bigint" || protocol.maxTxExMem <= 0n || typeof protocol.maxTxExSteps !== "bigint" || protocol.maxTxExSteps <= 0n)) fail("Current protocol execution limits are unavailable.");
  if (budgets.some(redeemer => redeemer.exUnits.mem <= 0n || redeemer.exUnits.steps <= 0n) || budgets.length && (budgets.reduce((sum, redeemer) => sum + redeemer.exUnits.mem, 0n) > protocol.maxTxExMem! || budgets.reduce((sum, redeemer) => sum + redeemer.exUnits.steps, 0n) > protocol.maxTxExSteps!)) fail("This marketplace batch exceeds the current protocol execution budget. Review a smaller separate transaction.");
  for (const output of tx.body.outputs) {
    if (output.address.networkId !== addr(wallet.changeAddress).networkId) fail("Transaction outputs and wallet belong to different networks.");
    const minimum = protocol.coinsPerUtxoByte * (160n + BigInt(TxOut.toCBORBytes(output).length));
    if (Assets.lovelaceOf(output.assets) < minimum) {
      fail(`An exact payout or bid is below the minimum UTxO (${minimum} lovelace). Choose a higher amount; the builder will not increase it after confirmation.`);
    }
  }
  if (tx.body.ttl == null) fail("Transaction validity interval is missing.");
  if (wallet.feeQuote && tx.body.ttl > BigInt(wallet.feeQuote.expiresAtSlot)) fail("Transaction validity exceeds the fee quote expiry slot.");
  if (wallet.expectedServiceLovelace !== undefined) {
    if ((jabLegacy ? jabLegacyServiceTotal(tx, jabLegacy) : serviceTotal(tx, !!legacySettlement?.receipt)) !== wallet.expectedServiceLovelace) fail("Finished transaction service fee differs from the confirmed quote.");
    const marker = jabLegacy ? jabLegacyServiceOutput(tx, jabLegacy) : tx.body.outputs.find(output => isServiceMarker(output, !!legacySettlement?.receipt));
    if (marker && ((wallet.expectedServiceAddress && Address.toBech32(marker.address) !== wallet.expectedServiceAddress) || Assets.getUnits(marker.assets).some(unit => unit !== "lovelace"))) fail("Finished transaction changed the exact service recipient or native assets.");
  }
  if (wallet.operationTokenRiot) {
    const operation = wallet.operationTokenRiot;
    if (!wallet.operationValidity || tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== wallet.operationValidity.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== wallet.operationValidity.until) fail("Finished Token Riot validity changed from its checked lock interval.");
    const inputs = await client.getUtxosByOutRef([...tx.body.inputs]);
    if (inputs.length !== tx.body.inputs.length || new Set(inputs.map(utxoId)).size !== inputs.length || inputs.some(input => !tx.body.inputs.some(ref => TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(input.transactionId) && ref.index === input.index))) fail("Token Riot input liveness changed before signing.");
    assertTokenRiotInputComposition(inputs.map(input => ({ address: Address.toBech32(input.address), datumType: input.datumOption?._tag === "InlineDatum" ? "inline" : "other" })), operation.address, 1);
    const source = inputs.find(input => utxoId(input) === `${operation.order.input.txHash}#${operation.order.input.index}`);
    if (!source) fail("Token Riot source is no longer live.");
    const liveOrder = authenticateTokenRiotOrder(tokenRiotInputFromUtxo(source), operation.network);
    if (liveOrder.datumCbor !== operation.order.datumCbor || liveOrder.datumHash !== operation.order.datumHash || liveOrder.input.address !== operation.order.input.address || liveOrder.input.lovelace !== operation.order.input.lovelace || liveOrder.input.assets.length !== operation.order.input.assets.length || liveOrder.input.assets.some(asset => !operation.order.input.assets.some(original => original.unit === asset.unit && BigInt(original.quantity) === BigInt(asset.quantity)))) fail("Token Riot source value or original datum changed before signing.");
    if (operation.configuration) {
      const original = operation.configuration.authenticated;
      const current = await resolveTokenRiotConfiguration(client, operation.network, operation.cache);
      if (current.authenticated.input.txHash !== original.input.txHash || current.authenticated.input.index !== original.input.index || current.authenticated.input.address !== original.input.address || current.authenticated.input.lovelace !== original.input.lovelace || current.authenticated.datumCbor !== original.datumCbor || current.authenticated.datumHash !== original.datumHash || !tx.body.referenceInputs?.some(ref => TransactionHash.toHex(ref.transactionId) === original.input.txHash && ref.index === BigInt(original.input.index))) fail("Token Riot configuration changed after confirmation. Refresh and review its live fee.");
    }
  }
  if (wallet.operationLegacy) {
    const legacy = wallet.operationLegacy;
    if (tx.body.referenceInputs?.length || tx.body.requiredSigners?.length !== 1 || KeyHash.toHex(tx.body.requiredSigners[0]!) !== legacy.owner || [...tx.body.outputs, ...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])].some(output => output.datumOption?._tag === "InlineDatum" || output.scriptRef)) fail("Legacy recovery requires one owner signer, no reference inputs and no inline output datums.");
    // Ordinary funding and collateral may share an out-ref: ledger success
    // and failure consume different branches. Resolve each live output once.
    const refs = [...new Map([...tx.body.inputs, ...(tx.body.collateralInputs ?? [])].map(ref => [`${TransactionHash.toHex(ref.transactionId)}#${ref.index}`, ref])).values()], inputs = await client.getUtxosByOutRef(refs);
    if (inputs.length !== refs.length || new Set(inputs.map(utxoId)).size !== inputs.length || inputs.some(input => !refs.some(ref => TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(input.transactionId) && ref.index === input.index))) fail("Legacy recovery input liveness changed before signing.");
    const source = inputs.find(input => utxoId(input) === legacy.sourceId);
    if (!source || source.datumOption?._tag !== "DatumHash" || DatumHash.toHex(source.datumOption) !== legacy.datumHash || inputs.some(input => utxoId(input) !== legacy.sourceId && !legacyOrdinaryOwnerInput(input, legacy.owner))) fail("Legacy recovery requires exactly its source and ordinary owner funding/collateral inputs.");
    if (legacy.requiresOwnerInput && !tx.body.inputs.some(ref => inputs.some(input => utxoId(input) !== legacy.sourceId && legacyOrdinaryOwnerInput(input, legacy.owner) && TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(input.transactionId) && ref.index === input.index))) fail("CNFT v2 recovery is missing its consumed ordinary owner input.");
  }
  if (jabLegacy) await assertFinalJabLegacyOperation(client, tx, wallet, jabLegacy);
  else if (legacySettlement?.cnft) await assertFinalCnftOperation(client, tx, wallet, legacySettlement.cnft);
  else if (legacySettlement) {
    const operation = legacySettlement, sourceId = utxoId(operation.source);
    if (wallet.operationLegacy || tx.body.referenceInputs?.length || tx.body.requiredSigners?.length !== 1 || KeyHash.toHex(tx.body.requiredSigners[0]!) !== operation.signer || [...tx.body.outputs, ...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])].some(output => output.scriptRef || (output.datumOption !== undefined && !(operation.receipt && output.datumOption._tag === "DatumHash" && isServiceMarker(output, true))))) fail("Legacy settlement requires one actor body signer, no reference inputs and only its hashed service marker.");
    const refs = [...new Map([...tx.body.inputs, ...(tx.body.collateralInputs ?? [])].map(ref => [`${TransactionHash.toHex(ref.transactionId)}#${ref.index}`, ref])).values()];
    const inputs = await client.getUtxosByOutRef(refs);
    if (inputs.length !== refs.length || new Set(inputs.map(utxoId)).size !== inputs.length || inputs.some(input => !refs.some(ref => TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(input.transactionId) && ref.index === input.index))) fail("Legacy settlement input liveness changed before signing.");
    const source = inputs.find(input => utxoId(input) === sourceId);
    if (!source || source.datumOption?._tag !== "DatumHash" || DatumHash.toHex(source.datumOption) !== operation.datumHash || Address.toBech32(source.address) !== Address.toBech32(operation.source.address) || source.scriptRef || Assets.getUnits(source.assets).length !== Assets.getUnits(operation.source.assets).length || Assets.getUnits(source.assets).some(unit => Assets.getByUnit(source.assets, unit) !== Assets.getByUnit(operation.source.assets, unit)) || inputs.some(input => utxoId(input) !== sourceId && !legacyOrdinaryWalletInput(input, wallet)) || tx.body.collateralInputs?.some(ref => TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(source.transactionId) && ref.index === source.index)) fail("Legacy settlement requires its unchanged source and ordinary wallet funding/collateral inputs.");
    const redeemers = transactionRedeemers(tx);
    const index = tx.body.inputs.findIndex(ref => TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(source.transactionId) && ref.index === source.index);
    const redeemer = redeemers[0]?.data;
    if (redeemers.length !== 1 || redeemers[0]!.tag !== "spend" || redeemers[0]!.index !== BigInt(index) || !(redeemer instanceof Data.Constr) || redeemer.index !== operation.redeemer.index || redeemer.fields.length !== 0) fail("Legacy settlement changed its canonical spending redeemer.");
    const datums = datumWitnessPreimages(serializeDatumTransaction(tx));
    if (tx.witnessSet.plutusV1Scripts?.length !== 1 || tx.witnessSet.plutusV2Scripts?.length || tx.witnessSet.plutusV3Scripts?.length || operation.source.address.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV1Scripts[0]!)) !== ScriptHash.toHex(operation.source.address.paymentCredential) || datums.length !== 1 || datums[0] !== wallet.operationDatums?.[0]?.cbor) fail("Legacy settlement requires exactly its original datum preimage and deployed V1 program.");
    if (!operation.receipt && (tx.body.mint || tx.witnessSet.nativeScripts?.length || serviceTotal(tx, true) !== 0n)) fail("Existing legacy offer fills cannot mint or charge an Aggro service fee.");
    const witnessKeys = new Set(inputs.flatMap(input => input.address.paymentCredential._tag === "KeyHash" ? [KeyHash.toHex(input.address.paymentCredential)] : []));
    witnessKeys.add(operation.signer);
    if (operation.receipt?.script.script._tag === "ScriptPubKey") witnessKeys.add(bytesToHex(operation.receipt.script.script.keyHash));
    if (serializeDatumTransaction(tx).length / 2 + witnessKeys.size * 112 > protocol.maxTxSize) fail("Legacy settlement exceeds the signed transaction size limit.");
  }
  check?.(tx);
  if (budgets.length || wallet.operationForeign) {
    const refs = [...new Map([...tx.body.inputs, ...(tx.body.collateralInputs ?? []), ...(tx.body.referenceInputs ?? [])].map(ref => [`${TransactionHash.toHex(ref.transactionId)}#${ref.index}`, ref])).values()];
    const resolved = await client.getUtxosByOutRef(refs);
    if (resolved.length !== refs.length || new Set(resolved.map(utxoId)).size !== refs.length || resolved.some(input => !refs.some(ref => TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(input.transactionId) && ref.index === input.index))) fail("Finished transaction inputs changed before wallet review.");
    assertFinalTransactionLimits(tx, protocol, resolved, wallet);
  }
  return {
    cbor: serializeDatumTransaction(tx),
    hash: TransactionHash.toHex(TransactionBody.toHash(tx.body)),
  };
}

/** Exact final bytes, including all reserved wallet/authorization witnesses.
 * These placeholders are measured only; they never leave this function. */
export function assertFinalTransactionLimits(tx: Transaction.Transaction, protocol: ProtocolParameters, inputs: readonly UTxO.UTxO[], wallet: BuildWallet): void {
  const positiveInteger = (value: number, label: string) => { if (!Number.isSafeInteger(value) || value <= 0) fail(`Current protocol ${label} is unavailable.`); return BigInt(value); };
  const maximum = positiveInteger(protocol.maxTxSize, "transaction size limit");
  const coefficient = positiveInteger(protocol.minFeeA, "fee coefficient");
  if (!Number.isSafeInteger(protocol.minFeeB) || protocol.minFeeB < 0) fail("Current protocol fee constant is unavailable.");
  const ratio = (value: number): [bigint, bigint] => {
    if (!Number.isFinite(value) || value < 0) fail("Current protocol execution or reference script price is unavailable.");
    const [mantissa, power = "0"] = value.toString().split("e"), [whole, decimal = ""] = mantissa!.split(".");
    const shift = decimal.length - Number(power), numerator = BigInt(whole! + decimal);
    return shift >= 0 ? [numerator, 10n ** BigInt(shift)] : [numerator * 10n ** BigInt(-shift), 1n];
  };
  const [memoryPrice, memoryDenominator] = ratio(protocol.priceMem), [stepPrice, stepDenominator] = ratio(protocol.priceStep);
  const redeemers = transactionRedeemers(tx);
  if (typeof protocol.maxTxExMem !== "bigint" || protocol.maxTxExMem <= 0n || typeof protocol.maxTxExSteps !== "bigint" || protocol.maxTxExSteps <= 0n) fail("Current protocol execution limits are unavailable.");
  const memory = redeemers.reduce((sum, value) => sum + value.exUnits.mem, 0n), steps = redeemers.reduce((sum, value) => sum + value.exUnits.steps, 0n);
  if (!redeemers.length || redeemers.some(value => value.exUnits.mem <= 0n || value.exUnits.steps <= 0n) || memory > protocol.maxTxExMem || steps > protocol.maxTxExSteps) fail("Finished transaction exceeds its protocol execution budget. Review a smaller separate transaction.");
  const byRef = new Map(inputs.map(input => [utxoId(input), input]));
  const resolve = (ref: TransactionInput.TransactionInput) => { const input = byRef.get(`${TransactionHash.toHex(ref.transactionId)}#${ref.index}`); if (!input) fail("Finished transaction has an unresolved input."); return input; };
  const keys = new Set((tx.body.requiredSigners ?? []).map(key => KeyHash.toHex(key)));
  for (const ref of [...tx.body.inputs, ...(tx.body.collateralInputs ?? [])]) {
    const input = resolve(ref);
    if (input.address.paymentCredential._tag === "KeyHash") keys.add(KeyHash.toHex(input.address.paymentCredential));
  }
  const receipt = wallet.operationLegacySettlement?.receipt;
  if (receipt?.script.script._tag === "ScriptPubKey") keys.add(bytesToHex(receipt.script.script.keyHash));
  const existing = [...(tx.witnessSet.vkeyWitnesses ?? [])];
  for (const witness of existing) keys.add(KeyHash.toHex(KeyHash.fromVKey(witness.vkey)));
  const placeholders = [...existing];
  for (let index = placeholders.length; index < keys.size; index++) {
    const bytes = new Uint8Array(32); bytes[0] = index + 1;
    placeholders.push(new TransactionWitnessSet.VKeyWitness({ vkey: VKey.fromBytes(bytes), signature: Ed25519Signature.fromBytes(new Uint8Array(64)) }));
  }
  const reserved = new Transaction.Transaction({ ...tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...tx.witnessSet, vkeyWitnesses: placeholders }) });
  const size = BigInt(serializeWalletWitnessTransaction(reserved, serializeDatumTransaction(tx)).length / 2);
  if (size > maximum) fail("Finished transaction and reserved signatures exceed the protocol size limit. Review a smaller separate transaction.");
  const scriptNumerator = memory * memoryPrice * stepDenominator + steps * stepPrice * memoryDenominator, scriptDenominator = memoryDenominator * stepDenominator;
  let minimum = size * coefficient + BigInt(protocol.minFeeB) + (scriptNumerator + scriptDenominator - 1n) / scriptDenominator;
  let referenceBytes = 0n;
  for (const ref of [...tx.body.inputs, ...(tx.body.referenceInputs ?? [])]) {
    const reference = resolve(ref).scriptRef;
    if (reference) referenceBytes += BigInt(reference._tag === "NativeScript" ? NativeScripts.toCBORBytes(reference).length : reference.bytes.length);
  }
  if (referenceBytes > 0n) {
    let [price, denominator] = ratio(protocol.minFeeRefScriptCostPerByte), refNumerator = 0n, refDenominator = 1n;
    while (referenceBytes > 0n) {
      const chunk = referenceBytes < 25_600n ? referenceBytes : 25_600n;
      refNumerator = refNumerator * denominator + chunk * price * refDenominator;
      refDenominator *= denominator;
      referenceBytes -= chunk; price *= 6n; denominator *= 5n;
    }
    minimum += (refNumerator + refDenominator - 1n) / refDenominator;
  }
  if (tx.body.fee < minimum) fail("Finished transaction network fee does not cover its final body and reserved signatures. Rebuild and review.");
  const collateralPercentage = positiveInteger(protocol.collateralPercentage, "collateral percentage"), collateralLimit = positiveInteger(protocol.maxCollateralInputs, "collateral input limit");
  const collateral = tx.body.collateralInputs ?? [];
  if (!collateral.length || BigInt(collateral.length) > collateralLimit) fail("Finished transaction has missing or excessive collateral inputs.");
  const walletKeys = new Set([wallet.changeAddress, ...(wallet.addresses ?? [])].map(paymentKeyHashHex));
  let collateralAssets = Assets.fromLovelace(0n);
  for (const ref of collateral) {
    const input = resolve(ref);
    if (input.address.paymentCredential._tag !== "KeyHash" || !walletKeys.has(KeyHash.toHex(input.address.paymentCredential))) fail("Finished collateral is not controlled by the connected wallet.");
    collateralAssets = Assets.merge(collateralAssets, input.assets);
  }
  const total = Assets.lovelaceOf(collateralAssets), charged = tx.body.totalCollateral ?? total, required = (tx.body.fee * collateralPercentage + 99n) / 100n;
  if (charged < required || charged > total) fail("Finished transaction collateral does not cover its actual fee.");
  const returned = tx.body.collateralReturn;
  if (returned) {
    const expected = Assets.merge(collateralAssets, Assets.fromLovelace(-charged));
    if (tx.body.totalCollateral === undefined || Address.toBech32(returned.address) !== wallet.changeAddress || returned.datumOption || returned.scriptRef || Assets.getUnits(expected).length !== Assets.getUnits(returned.assets).length || Assets.getUnits(expected).some(unit => Assets.getByUnit(expected, unit) !== Assets.getByUnit(returned.assets, unit))) fail("Finished transaction collateral return changed.");
    if (Assets.lovelaceOf(returned.assets) < protocol.coinsPerUtxoByte * (160n + BigInt(TxOut.toCBORBytes(returned).length))) fail("Finished collateral return is below its minimum UTxO.");
  } else if (charged !== total || Assets.getUnits(collateralAssets).some(unit => unit !== "lovelace")) fail("Finished transaction is missing its complete collateral return.");
}

function bidRefundAssets(utxo: UTxO.UTxO) {
  return utxo.assets;
}

function requireSolePolicyNft(utxo: UTxO.UTxO, policy: string, name: string): void {
  const units = Assets.getUnits(utxo.assets).filter((unit) => unit !== "lovelace" && unit.slice(0, 56) === policy);
  if (units.length !== 1 || units[0] !== `${policy}${name}` || Assets.getByUnit(utxo.assets, units[0]!) !== 1n) {
    fail("The authorizing UTxO must hold exactly one NFT under the bid policy. Split same-policy assets first.");
  }
}

function matchingSellerStake(wallet: BuildWallet, fields: ListingFields): string | null {
  const matches = [wallet.changeAddress, ...(wallet.addresses ?? [])].filter((address) => paymentKeyHashHex(address) === fields.sellerVkh);
  const stake = matches.map(stakeKeyHex).find((value) => value != null);
  return stake ?? fields.stakeHex ?? null;
}

function assertExactOutputs(tx: Transaction.Transaction, expected: Array<{ datum: Data.Data; lovelace: bigint }>): void {
  for (const item of expected) {
    const encoded = Data.toCBORHex(item.datum);
    const outputs = tx.body.outputs.filter((output) => output.datumOption?._tag === "InlineDatum" && Data.toCBORHex(output.datumOption.data) === encoded);
    if (outputs.length !== 1 || Assets.lovelaceOf(outputs[0]!.assets) !== item.lovelace) {
      fail("Finished transaction payout differs from the confirmed settlement.");
    }
  }
}

function isServiceMarker(output: TxOut.TransactionOutput, allowLegacyHash = false): boolean {
  return output.datumOption?._tag === "InlineDatum" && Data.toCBORHex(output.datumOption.data) === Data.toCBORHex(serviceTag()) || allowLegacyHash && output.datumOption?._tag === "DatumHash" && DatumHash.toHex(output.datumOption) === DatumHash.toHex(Data.toDatumHash(serviceTag()));
}

function serviceTotal(tx: Transaction.Transaction, allowLegacyHash = false): bigint {
  const outputs = tx.body.outputs.filter(output => isServiceMarker(output, allowLegacyHash));
  if (outputs.length === 0) return 0n;
  if (outputs.length !== 1 || outputs[0]!.address.paymentCredential._tag !== "KeyHash" || KeyHash.toHex(outputs[0]!.address.paymentCredential) !== paymentKeyHashHex(SERVICE_ADDRESS)) fail("Transaction requires exactly one service output at the configured service key.");
  return Assets.lovelaceOf(outputs[0]!.assets);
}

function builderFee(wallet: BuildWallet, assetCount = 1): bigint {
  return wallet.feeQuote ? feeQuoteServiceFee(wallet.feeQuote, { assetCount, changeAddress: wallet.changeAddress }) : aggroServiceFee(assetCount);
}

function payService(
  builder: ReturnType<QueryClient["newTx"]>,
  lovelace: bigint,
  network: NetworkId = "mainnet",
  legacyHash = false,
) {
  if (lovelace === 0n) return builder;
  return builder.payToAddress({
    address: addr(serviceAddressForNetwork(network)),
    assets: Assets.fromLovelace(lovelace),
    datum: legacyHash ? Data.toDatumHash(serviceTag()) : inlineDatum(serviceTag()),
    autoMinUtxo: false,
  });
}

function specFromIntent(intent: TxIntent): TxBuildSpec {
  if (intent.build) return intent.build;
  fail(`Cannot sign ${intent.kind}: this action has no Evolution operands.`);
}

function assertTradeTargets(spec: TxBuildSpec, network: NetworkId): void {
  const receiptPolicies = new Set(approvedFeeAuthorizationKeys(network, contractRelease(network)).map(legacyFeePolicy));
  let targets: string[] = [];
  switch (spec.action) {
    case "list": targets = spec.items.map(item => item.unit.slice(0, 56)); break;
    case "buy": targets = spec.listings.map(listing => listing.asset.policyId); break;
    case "migrate": targets = [spec.listing.asset.policyId,...(spec.items??[]).map(i=>i.unit.slice(0,56))]; break;
    case "update-price": targets = [spec.listing.asset.policyId]; break;
    case "offer": targets = [spec.target.policyId]; break;
    case "settle-auction": targets = [spec.auction.asset.policyId]; break;
    case "accept-offer": targets = [spec.offer.policyId, ...(spec.assetUnit ? [spec.assetUnit.slice(0, 56)] : [])]; break;
  }
  if (targets.some(policy => receiptPolicies.has(policy))) fail("Fee authorization receipts are protocol assets and cannot be listed, purchased or used as NFT offer targets.");
}

async function buildList(
  client: QueryClient,
  scripts: AggroScripts,
  items: Extract<TxBuildSpec, { action: "list" }>["items"],
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  if (!items.length || items.length > BULK_TX_ASSET_CAP) fail(`List needs 1–${BULK_TX_ASSET_CAP} assets.`);
  const constrained = items.some(item => item.sourceUtxo !== undefined);
  if (constrained && (items.length !== 1 || items[0]!.quantity !== "1")) fail("An exact-source listing requires one NFT in a separate transaction.");
  for (const item of items) {
    if (item.maxRoyaltyBps !== undefined && !item.sourceUtxo) fail("A reviewed royalty ceiling requires an exact listing source.");
    if (item.sourceUtxo && (!/^[a-f0-9]{64}$/.test(item.sourceUtxo.txHash) || !Number.isSafeInteger(item.sourceUtxo.index) || item.sourceUtxo.index < 0 || item.sourceUtxo.index > 65535 || item.maxRoyaltyBps === undefined || !/^[0-9]{1,4}$/.test(item.maxRoyaltyBps) || BigInt(item.maxRoyaltyBps) > 2500n)) fail("Refresh the exact-source listing to review its source and royalty ceiling.");
  }
  let builder = client.newTx();
  const registries = new Map<string,RegistryHit>();
  for (const item of items) {
    const { policyId, assetName } = splitUnit(item.unit);
    const quantity = BigInt(item.quantity ?? "0");
    if (BigInt(item.priceLovelace) <= 0n) fail("price must be positive");
    if (quantity <= 0n) fail("Cannot list a burned asset.");
    const nft = item.sourceUtxo ? await fetchUtxo(client, item.sourceUtxo) : findUnit(available, item.unit, quantity);
    if (item.sourceUtxo) {
      const expected = `${item.sourceUtxo.txHash}#${item.sourceUtxo.index}`;
      if (utxoId(nft) !== expected || nft.datumOption || nft.scriptRef || nft.address.networkId !== addr(wallet.changeAddress).networkId || nft.address.paymentCredential._tag !== "KeyHash" || ![wallet.changeAddress, ...(wallet.addresses ?? [])].some(address => paymentKeyHashHex(address) === paymentKeyHashHex(Address.toBech32(nft.address))) || Assets.getByUnit(nft.assets, item.unit) !== 1n) fail("The exact recovered output is spent or no longer an ordinary NFT output in this wallet.");
      // Use the fresh exact node result for selection and fee/holder retention.
      available = [...available.filter(input => utxoId(input) !== expected), nft];
    }
    const holder = Address.toBech32(nft.address);
    const seller = paymentKeyHashHex(holder);
    const registry = registries.get(policyId) ?? await loadRegistry(client,scripts,policyId,constrained);
    registries.set(policyId,registry);
    if (item.sourceUtxo && registry.bps !== BigInt(item.maxRoyaltyBps!)) fail("The royalty registry changed. Review the exact-source listing again.");
    await requireFillable(client,scripts,registry,BigInt(item.priceLovelace),holder,NFT_OUTPUT_LOVELACE,PayRole.Seller);
    if (recordWalletSpend(wallet, nft, item.unit)) builder = builder.collectFrom({ inputs: [nft] });
    builder = builder.payToAddress({
      address: addr(scripts.askAddress),
      assets: nftAssets(policyId, assetName, quantity),
      datum: inlineDatum(
        askDatum({
          sellerVkh: seller,
          policyId,
          assetName,
          price: BigInt(item.priceLovelace),
          stakeHex: stakeKeyHex(holder),
          maxRoyaltyBps: registry.bps,
        }),
      ),
      autoMinUtxo: true,
    });
  }
  builder = payService(builder, builderFee(wallet, items.length), scripts.network);
  return finishTransaction(client, builder, wallet, available, (tx) => {
    assertShownAmount("service fee", serviceTotal(tx), builderFee(wallet, items.length));
    for (const item of items) if (item.sourceUtxo) {
      if (!tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === item.sourceUtxo!.txHash && input.index === BigInt(item.sourceUtxo!.index))) fail("Finished listing does not consume its exact recovered output.");
      const asks = tx.body.outputs.filter(output => Address.toBech32(output.address) === scripts.askAddress && Assets.getByUnit(output.assets, item.unit) === 1n);
      const ask = asks.length === 1 && asks[0]!.datumOption?._tag === "InlineDatum" ? parseAskDatum(asks[0]!.datumOption.data) : null;
      if (!ask || ask.maxRoyaltyBps !== BigInt(item.maxRoyaltyBps!)) fail("Finished listing changed the reviewed royalty ceiling.");
    }
  });
}

async function buildBuy(
  client: QueryClient,
  scripts: AggroScripts,
  listings: Listing[],
  wallet: BuildWallet,
  available: UTxO.UTxO[],
  intent?: TxIntent,
): Promise<BuiltTx> {
  if (!listings.length || listings.length > BULK_TX_ASSET_CAP) fail(`Buy needs 1–${BULK_TX_ASSET_CAP} listings.`);
  if (new Set(listings.map(listing => `${listing.utxo.txHash}#${listing.utxo.index}`)).size !== listings.length) fail("Each purchased source outref must be unique.");
  if(!listings.some(l=>l.marketOrder&&(l.marketProfile==="jpg-v3-ask"||l.marketProfile==="wayup-ask"))&&new Set(listings.map(l=>l.asset.unit)).size!==listings.length)fail("Each purchased unit must be unique outside complete basket composition.");
  const exact: Array<{ datum: Data.Data; lovelace: bigint }> = [];
  const foreignExact: Array<{ index: number; output: ForeignOutput }> = [];
  const scriptCache: VenueScriptCache = new Map();
  const entries: Array<{ listing: Listing; utxo: UTxO.UTxO; resolved?: ResolvedVenueOrder; fields: ListingFields }> = [];
  for (const listing of listings) {
    if (listing.venue === "aggro" && !venueCan("aggro", "buy")) fail("Aggro buying is unavailable.");
    const utxo = await fetchUtxo(client, listing.utxo);
    const resolved = listing.venue === "aggro" ? undefined : await resolveVenueOrder(client, utxo, listing, scripts.network, "buy", scriptCache);
    if (resolved?.legacy) {
      if (listings.length !== 1 || utxoId(utxo) !== `${listing.utxo.txHash}#${listing.utxo.index}`) fail("Legacy purchases require exactly their requested source in a separate transaction.");
      if ([wallet.changeAddress, ...(wallet.addresses ?? [])].some(address => paymentKeyHashHex(address) === resolved.legacy!.owner)) fail("This wallet cannot buy its own legacy listing.");
      prepareLegacySettlement(wallet, resolved, utxo, "buy", paymentKeyHashHex(wallet.changeAddress), scripts.network);
      available = available.filter(input => legacyOrdinaryWalletInput(input, wallet));
    }
    if (resolved?.tokenRiot) {
      if (utxoId(utxo) !== `${listing.utxo.txHash}#${listing.utxo.index}`) fail("Token Riot provider returned a different source output.");
      await tokenRiotOperationValidity(client, wallet);
      wallet.operationTokenRiot = { address: Address.toBech32(utxo.address), network: scripts.network, cache: scriptCache, order: resolved.tokenRiot, configuration: resolved.tokenRiotConfiguration };
      available = available.filter(input => input.datumOption?._tag !== "InlineDatum");
    }
    if(resolved?.valueBasket)checkComposableValueWallet(resolved.valueBasket,wallet);
    entries.push({ listing, utxo, resolved, fields: listingFieldsFrom(utxo, listing, resolved) });
  }
  const composition = marketComposition(entries.map(({ listing, resolved }) => ({ venue: listing.venue, marketProfile: resolved?.profile.id })), "buy");
  if (!composition.compatible) fail(composition.reason);
  const composed=entries.some(e=>e.resolved?.valueBasket)?await prepareComposedValueFinal(client,wallet,"buy",listings.length):undefined,review=JSON.stringify(intent);
  const protocol = entries.some(entry => entry.resolved) ? await client.getProtocolParameters() : undefined;
  let outputIndex = 0, venueFeePaid = 0n, nftDeposit = 0n;
  let builder = client.newTx();
  const buyerBech = wallet.changeAddress;
  const buyerVkh = paymentKeyHashHex(buyerBech);
  const buyerStake = stakeKeyHex(buyerBech);
  const buyer = payKey(buyerVkh, buyerStake, scripts.network);
  const seenRegistry = new Set<string>();
  let sellerPaid = 0n;
  let royaltyPaid = 0n;
  builder = builder.addSigner({ keyHash: KeyHash.fromHex(buyerVkh) });
  for (const { listing, utxo, resolved, fields } of entries) {
    if(composed)composed.sources.push({source:utxo,witness:resolved?.datumWitness,owner:fields.sellerVkh,profile:resolved?.profile.id??"aggro",basket:resolved?.valueBasket,offset:outputIndex});
    if (resolved?.wayup && [wallet.changeAddress, ...(wallet.addresses ?? [])].some(address => wayupCancellationAuthority(resolved.wayup!, address) || sameWallet(address, resolved.wayup!.sellerAddress))) fail("This wallet cannot buy its own Wayup listing.");
    const quantity = quantityOf(listing);
    if (fields.assetName !== listing.asset.assetName || fields.policyId !== listing.asset.policyId) {
      fail("The listing asset does not match the ask datum.");
    }
    if (listing.asset.unit !== `${fields.policyId}${fields.assetName}`) fail("The listing unit does not match the live datum.");
    const onChainQty = Assets.getByUnit(utxo.assets, `${fields.policyId}${fields.assetName}`);
    if (onChainQty <= 0n) fail("Cannot buy a burned asset.");
    if (onChainQty !== quantity) fail("The listing quantity does not match the UTxO.");
    if (listing.venue === "aggro") {
      const registry = await loadRegistry(client, scripts, fields.policyId);
      if(composed&&!composed.registryRefs.includes(utxoId(registry.utxo)))composed.registryRefs.push(utxoId(registry.utxo));
      if (registry.bps > (fields.maxRoyaltyBps ?? 0n)) fail("Royalty exceeds the seller-authorized ceiling.");
      const sellerGets = sellerProceeds(fields.price, registry.bps);
      const deposit = Assets.lovelaceOf(utxo.assets);
      const royalty = royaltyAmount(fields.price, registry.bps);
      if (entries.some(entry => entry.resolved)) {
        const sellerAddress = addressFromPaymentStake(fields.sellerVkh, fields.stakeHex, scripts.network);
        const royaltyAddress = addressFromPaymentStake(registry.ownerVkh, registry.ownerStake, scripts.network);
        assertPreparedForeignTerms(listing, { outputs: [], price: fields.price, seller: sellerGets, royalty, venueFee: 0n, deposit, nftDeposit: NFT_OUTPUT_LOVELACE, terms: {
          payouts: [{ address: sellerAddress, lovelace: sellerGets.toString(), label: "Seller" }, ...(royalty > 0n ? [{ address: royaltyAddress, lovelace: royalty.toString(), label: "Collection royalties" }] : []), { address: sellerAddress, lovelace: deposit.toString(), label: "Source escrow returned to owner" }, { address: buyerBech, lovelace: NFT_OUTPUT_LOVELACE.toString(), label: "ADA with your NFT" }],
          sellerLovelace: sellerGets.toString(), royaltyLovelace: royalty.toString(), venueFeeLovelace: "0", depositLovelace: deposit.toString(), escrowLovelace: deposit.toString(), nftDepositLovelace: NFT_OUTPUT_LOVELACE.toString(),
        } });
      }
      sellerPaid += sellerGets;
      royaltyPaid += royalty;
      exact.push({ datum: payTag(spentRef(utxo).txHash, Number(utxo.index), PayRole.Seller), lovelace: sellerGets + deposit });
      exact.push({ datum: payTag(spentRef(utxo).txHash, Number(utxo.index), PayRole.Nft), lovelace: NFT_OUTPUT_LOVELACE });
      if (royalty > 0n) exact.push({ datum: payTag(spentRef(utxo).txHash, Number(utxo.index), PayRole.Royalty), lovelace: royalty });
      if (!seenRegistry.has(fields.policyId)) {
        seenRegistry.add(fields.policyId);
        builder = builder.readFrom({ referenceInputs: [registry.utxo] });
      }
      builder = builder.attachScript({ script: scripts.ask }).collectFrom({
        inputs: [utxo],
        redeemer: askRedeemer.buy(buyerVkh, buyerStake),
        label: `buy ${listing.name}`,
      });
      builder = builder
        .payToAddress({
          address: buyer,
          assets: nftAssets(fields.policyId, fields.assetName, quantity),
          datum: tagDatum(utxo, PayRole.Nft),
          autoMinUtxo: true,
        })
        .payToAddress({
          address: payKey(fields.sellerVkh, fields.stakeHex, scripts.network),
          autoMinUtxo: false,
          assets: sellerValue(
            utxo,
            fields.policyId,
            fields.assetName,
            sellerGets + deposit,
          ),
          datum: tagDatum(utxo, PayRole.Seller),
        });
      if (royalty > 0n) {
        builder = builder.payToAddress({
          address: payKey(registry.ownerVkh, registry.ownerStake, scripts.network),
          assets: Assets.fromLovelace(royalty),
          autoMinUtxo: false,
          datum: tagDatum(utxo, PayRole.Royalty),
        });
      }
      outputIndex += royalty > 0n ? 3 : 2;
      nftDeposit += NFT_OUTPUT_LOVELACE;
    } else {
      if (!resolved || !protocol) fail("Missing authenticated marketplace settlement.");
      const settlement = resolved.valueBasket ? planComposableValueBasket(resolved.valueBasket,listing,buyerBech,protocol,"buy") : resolved.legacy ? planForeignLegacyBuy(resolved, utxo, protocol, buyerBech, wallet.operationLegacySettlement!.receipt!) : resolved.jpg ? planForeignJpgBuy(resolved, utxo, protocol, buyerBech) : resolved.wayup ? planForeignWayupBuy(resolved, utxo, protocol, buyerBech) : resolved.tokenRiot ? planForeignTokenRiotBuy(resolved, utxo, protocol, buyerBech, wallet.operationValidity!) : planForeignJabBuy(resolved, utxo, protocol, buyerBech);
      assertPreparedForeignTerms(listing, settlement);
      recordVenueDatum(wallet, resolved);
      builder = builder.attachScript({ script: resolved.script }).collectFrom({ inputs: [utxo], redeemer: foreignRedeemer(resolved, "buy", outputIndex, buyerBech), label: `buy ${listing.name}` });
      if (resolved.legacy) {
        const receipt = wallet.operationLegacySettlement!.receipt!;
        builder = builder.attachScript({ script: receipt.script }).mintAssets({ assets: Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), 1n, 0n), label: "legacy-fee-authorization" });
      }
      if (resolved.tokenRiotConfiguration) builder = builder.readFrom({ referenceInputs: [resolved.tokenRiotConfiguration.utxo] });
      for (const output of settlement.outputs) {
        foreignExact.push({ index: outputIndex++, output });
        builder = payForeignOutput(builder, output);
      }
      const nftOutput = settlement.nftOutput ?? normalizeForeignOutput({ address: Address.toBech32(buyer), assets: nftAssets(fields.policyId, fields.assetName, quantity), label: "ADA with your NFT" }, protocol);
      foreignExact.push({ index: outputIndex++, output: nftOutput });
      builder = payForeignOutput(builder, nftOutput);
      sellerPaid += settlement.seller;
      royaltyPaid += settlement.royalty;
      venueFeePaid += settlement.venueFee;
      nftDeposit += Assets.lovelaceOf(nftOutput.assets);
    }
  }
  const fee = builderFee(wallet, listings.length);
  builder = payService(builder, fee, scripts.network, !!wallet.operationLegacySettlement?.receipt);
  wallet.operationOutputCount = outputIndex + (fee > 0n ? 1 : 0);
  if(composed){composed.prefixOutputs=wallet.operationOutputCount;composed.signers=[...new Set([buyerVkh,...(wallet.feeQuote?.feeAuthorizationKeyHash?[wallet.feeQuote.feeAuthorizationKeyHash]:[]),...(wallet.feeQuote?.holderEvidence??[]).map(e=>e.holderPaymentKey)])];}
  const built=await finishTransaction(client, builder, wallet, composed?available.filter(u=>legacyOrdinaryWalletInput(u,wallet)):available.filter((utxo) => !listings.some((listing) => utxoHasUnit(utxo, listing.asset.unit))), (tx) => {
    assertExactOutputs(tx, exact);
    assertForeignOutputs(tx, foreignExact);
    if (wallet.operationLegacySettlement?.receipt) {
      const delivery = tx.body.outputs.find(output => Assets.getByUnit(output.assets, listings[0]!.asset.unit) === 1n && Address.toBech32(output.address) === wallet.changeAddress);
      if (!delivery) fail("The purchased legacy NFT delivery is missing.");
      assertLegacyFeeReceipt(tx, wallet.operationLegacySettlement.receipt, delivery);
    }
    assertShownBuy(intent, sellerPaid, royaltyPaid, serviceTotal(tx, !!wallet.operationLegacySettlement?.receipt));
    if (intent) {
      const summary = intentSettlementAmounts(intent);
      assertShownAmount("ADA with your NFT", nftDeposit, summary.nftDeposit);
      if (entries.some(entry => entry.resolved)) {
        assertShownAmount("venue fee", venueFeePaid, summary.venueFee);
      }
    }
  });
  if(composed){if(review!==JSON.stringify(intent))fail("Composed basket review changed.");await assertComposedValueFinal(client,decodeDatumTransaction(built.cbor),wallet,composed);}
  return built;
}

async function buildUnlist(
  client: QueryClient,
  scripts: AggroScripts,
  listings: Listing[],
  wallet: BuildWallet,
  available: UTxO.UTxO[],
  intent?:TxIntent,
): Promise<BuiltTx> {
  if (!listings.length || listings.length > BULK_TX_ASSET_CAP) fail(`Unlist needs 1–${BULK_TX_ASSET_CAP} listings.`);
  if (new Set(listings.map(listing => `${listing.utxo.txHash}#${listing.utxo.index}`)).size !== listings.length) fail("Each cancelled marketplace output must be unique.");
  const scriptCache: VenueScriptCache = new Map();
  const entries: Array<{ listing: Listing; utxo: UTxO.UTxO; resolved?: ResolvedVenueOrder; owner: string }> = [];
  for (const listing of listings) {
    const utxo = await fetchUtxo(client, listing.utxo);
    if (listing.venue === "aggro") entries.push({ listing, utxo, owner: listingFieldsFrom(utxo, listing).sellerVkh });
    else {
      const resolved = await resolveVenueOrder(client, utxo, listing, scripts.network, "unlist", scriptCache), owner = requireVenueWalletOwner(wallet, resolved);
      if (resolved.legacy) prepareLegacyRecovery(wallet, resolved, utxo, scripts.network);
      if (resolved.tokenRiot) {
        if (utxoId(utxo) !== `${listing.utxo.txHash}#${listing.utxo.index}`) fail("Token Riot provider returned a different source output.");
        await tokenRiotOperationValidity(client, wallet);
        wallet.operationTokenRiot = { address: Address.toBech32(utxo.address), network: scripts.network, cache: scriptCache, order: resolved.tokenRiot };
        available = available.filter(input => input.datumOption?._tag !== "InlineDatum");
      }
      recordVenueDatum(wallet, resolved);
      entries.push({ listing, utxo, resolved, owner });
    }
  }
  const composition = marketComposition(entries.map(({ listing, resolved }) => ({ venue: listing.venue, marketProfile: resolved?.profile.id })), "unlist");
  if (!composition.compatible) fail(composition.reason);
  if (wallet.operationLegacy && entries.length !== 1) fail("Each legacy recovery requires a separate transaction.");
  const composed=entries.some(e=>e.resolved?.valueBasket)?await prepareComposedValueFinal(client,wallet,"unlist",listings.length):undefined,review=JSON.stringify(intent);
  let builder = client.newTx();
  const expected: Array<{ index: number; output: ForeignOutput }> = [];
  const protocol = entries.some(entry => entry.resolved) ? await client.getProtocolParameters() : undefined;
  for (const { listing, utxo, resolved, owner } of entries) {
    if(composed)composed.sources.push({source:utxo,witness:resolved?.datumWitness,owner,profile:resolved?.profile.id??"aggro",basket:resolved?.valueBasket,offset:expected.length});
    builder = builder.attachScript({ script: resolved?.script ?? scripts.ask }).collectFrom({ inputs: [utxo], redeemer: resolved ? foreignRedeemer(resolved, "cancel") : askRedeemer.cancel(), label: `unlist ${listing.name}` }).addSigner({ keyHash: KeyHash.fromHex(owner) });
    const ownerWalletAddress = resolved?.tokenRiot ? [wallet.changeAddress, ...(wallet.addresses ?? [])].find(address => paymentKeyHashHex(address) === owner) : undefined;
    const refundAddress = resolved?.recovery?.address ?? (resolved?.legacy ? wallet.operationLegacy!.refundAddress : wallet.changeAddress);
    const output = resolved?.valueBasket&&protocol ? planComposableValueBasket(resolved.valueBasket,listing,wallet.changeAddress,protocol,"unlist").outputs[0]! : resolved?.tokenRiot && protocol && ownerWalletAddress ? planForeignTokenRiotRemove(resolved, utxo, protocol, ownerWalletAddress, wallet.operationValidity!) : protocol ? normalizeForeignOutput({ address: refundAddress, assets: utxo.assets, label: "Returned to you" }, protocol) : { address: refundAddress, assets: utxo.assets, label: "Returned to you" };
    if (!resolved && protocol) {
      const refund = Assets.lovelaceOf(output.assets), source = Assets.lovelaceOf(utxo.assets);
      assertPreparedForeignTerms(listing, { outputs: [], price: BigInt(listing.priceLovelace), seller: 0n, royalty: 0n, venueFee: 0n, deposit: refund, nftDeposit: 0n, terms: { payouts: [{ address: refundAddress, lovelace: refund.toString(), label: "Returned to you" }, { address: "", lovelace: listing.priceLovelace, label: "Ask" }], sellerLovelace: "0", royaltyLovelace: "0", venueFeeLovelace: "0", depositLovelace: refund.toString(), escrowLovelace: source.toString(), nftDepositLovelace: "0" } });
    }
    expected.push({ index: expected.length, output });
    builder = payForeignOutput(builder, output);
  }
  builder = collectLegacyOwnerInput(builder, wallet, available);
  const fee = listings.some(listing => listing.venue === "aggro") ? builderFee(wallet, listings.length) : 0n;
  builder = payService(builder, fee, scripts.network);
  wallet.operationOutputCount = entries.length + (fee > 0n ? 1 : 0);
  if(composed){composed.prefixOutputs=wallet.operationOutputCount;composed.signers=[...new Set([...entries.map(e=>e.owner),...(wallet.feeQuote?[paymentKeyHashHex(wallet.changeAddress)]:[]),...(wallet.feeQuote?.feeAuthorizationKeyHash?[wallet.feeQuote.feeAuthorizationKeyHash]:[]),...(wallet.feeQuote?.holderEvidence??[]).map(e=>e.holderPaymentKey)])];}
  const built=await finishTransaction(client, builder, wallet, composed?available.filter(u=>legacyOrdinaryWalletInput(u,wallet)):available, tx => assertForeignOutputs(tx, expected));
  if(composed){if(review!==JSON.stringify(intent))fail("Composed basket review changed.");await assertComposedValueFinal(client,decodeDatumTransaction(built.cbor),wallet,composed);}
  return built;
}

async function buildUpdatePrice(
  client: QueryClient,
  scripts: AggroScripts,
  listing: Listing,
  newPrice: bigint,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  requireAggro(listing.venue, "Update price");
  if (newPrice <= 0n) fail("price must be positive");
  const utxo = await fetchUtxo(client, listing.utxo);
  const fields = askFieldsFrom(utxo, listing);
  const registry = await loadRegistry(client, scripts, fields.policyId);
  if (registry.bps > (fields.maxRoyaltyBps ?? 0n)) fail("Royalty exceeds the seller-authorized ceiling. Cancel and relist with a newly reviewed ceiling.");
  await requireFillable(client, scripts, registry, newPrice, addressFromPaymentStake(fields.sellerVkh,fields.stakeHex,scripts.network), Assets.lovelaceOf(utxo.assets), PayRole.Seller);
  const builder = payService(
    client
      .newTx()
      .attachScript({ script: scripts.ask })
      .collectFrom({
        inputs: [utxo],
        redeemer: askRedeemer.update(newPrice),
        label: "update-price",
      })
      .addSigner({ keyHash: KeyHash.fromHex(fields.sellerVkh) })
      .payToAddress({
        address: utxo.address,
        assets: utxo.assets,
        autoMinUtxo: false,
        datum: inlineDatum(
          askDatum({
            sellerVkh: fields.sellerVkh,
            policyId: fields.policyId,
            assetName: fields.assetName,
            price: newPrice,
            maxRoyaltyBps: fields.maxRoyaltyBps,
            stakeHex: fields.stakeHex ?? null,
            continuation: spentRef(utxo),
          }),
        ),
      }),
    builderFee(wallet),
    scripts.network,
  );
  return finishTransaction(client, builder, wallet, available);
}

async function buildOffer(
  client: QueryClient,
  scripts: AggroScripts,
  spec: Extract<TxBuildSpec, { action: "offer" }>,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  const amount = BigInt(spec.amountLovelace);
  if (amount <= 0n) fail("offer amount must be positive");
  const registry = await loadRegistry(client,scripts,spec.target.policyId);
  await requireFillable(client,scripts,registry,amount,null,0n,PayRole.Owner);
  if (spec.target.kind === "asset") {
    const held = await client.getUtxoByUnit(`${spec.target.policyId}${spec.target.assetName}`);
    // The offeror does not control the holder's sibling assets. Only spending
    // an authorizing NFT input (accept/reject) needs the sole-policy rule.
    if (Assets.getByUnit(held.assets, `${spec.target.policyId}${spec.target.assetName}`) !== 1n) fail("Offer target is not a unique NFT.");
  }
  const offeror = wallet.changeAddress;
  const kind =
    spec.target.kind === "collection"
      ? { kind: "collection" as const, policyId: spec.target.policyId }
      : {
          kind: "asset" as const,
          policyId: spec.target.policyId,
          assetName: spec.target.assetName,
        };
  const builder = payService(
    client.newTx().payToAddress({
      address: addr(scripts.bidAddress),
      assets: Assets.fromLovelace(amount),
      datum: inlineDatum(
        bidDatum({
          offerorVkh: paymentKeyHashHex(offeror),
          amount,
          stakeHex: stakeKeyHex(offeror),
          ...kind,
        }),
      ),
      autoMinUtxo: false,
    }),
    builderFee(wallet),
    scripts.network,
  );
  return finishTransaction(client, builder, wallet, available);
}

async function buildCancelOffer(
  client: QueryClient,
  scripts: AggroScripts,
  offer: Offer,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  if (offer.venue !== "aggro") {
    const utxo = await fetchUtxo(client, offer.utxo), resolved = await resolveVenueOrder(client, utxo, offer, scripts.network, "cancelOffer", new Map());
    if (!resolved.recovery && resolved.jpg?.kind !== "offer" && !resolved.jabOffer) fail("The live output is not an existing supported marketplace offer.");
    const owner = venueOrderOwner(resolved);
    requireWalletOwner(wallet, owner.key);
    if (resolved.legacy) prepareLegacyRecovery(wallet, resolved, utxo, scripts.network);
    recordVenueDatum(wallet, resolved);
    const output = normalizeForeignOutput({ address: resolved.recovery?.address ?? (resolved.legacy ? wallet.operationLegacy!.refundAddress : wallet.changeAddress), assets: utxo.assets, label: "Returned to you" }, await client.getProtocolParameters());
    let builder = client.newTx().attachScript({ script: resolved.script }).collectFrom({ inputs: [utxo], redeemer: foreignRedeemer(resolved, "cancel"), label: "cancel-existing-venue-offer" }).addSigner({ keyHash: KeyHash.fromHex(owner.key) });
    builder = payForeignOutput(builder, output);
    builder = collectLegacyOwnerInput(builder, wallet, available);
    wallet.operationOutputCount = 1;
    return finishTransaction(client, builder, wallet, available, tx => { assertForeignOutputs(tx, [{ index: 0, output }]); if (serviceTotal(tx) !== 0n) fail("Cancelling an existing foreign offer must not charge an Aggro service fee."); });
  }
  requireAggro(offer.venue, "Cancel offer");
  const utxo = await fetchUtxo(client, offer.utxo);
  const fields = bidFieldsFrom(utxo, offer);
  const builder = payService(
    client
      .newTx()
      .attachScript({ script: scripts.bid })
      .collectFrom({
        inputs: [utxo],
        redeemer: bidRedeemer.cancel(),
        label: "cancel-offer",
      })
      .addSigner({ keyHash: KeyHash.fromHex(fields.offerorVkh) })
      .payToAddress({
        address: payKey(fields.offerorVkh, fields.stakeHex, scripts.network),
        assets: bidRefundAssets(utxo),
        datum: tagDatum(utxo, PayRole.Refund),
        autoMinUtxo: false,
      }),
    builderFee(wallet),
    scripts.network,
  );
  return finishTransaction(client, builder, wallet, available);
}

function nftPiece(utxo: UTxO.UTxO, policyId: string, assetName?: string) {
  if (assetName != null) {
    return {
      policyId,
      assetName,
      quantity: Assets.getByUnit(utxo.assets, `${policyId}${assetName}`),
    };
  }
  const unit = Assets.getUnits(utxo.assets).find(
    (item) =>
      item.startsWith(policyId) &&
      item.length >= 56 &&
      Assets.getByUnit(utxo.assets, item) === 1n,
  );
  if (!unit) fail("That UTxO does not hold a matching NFT.");
  const split = splitUnit(unit);
  return { policyId: split.policyId, assetName: split.assetName, quantity: 1n };
}

async function buildAcceptForeignOffer(client: QueryClient, scripts: AggroScripts, offer: Offer, listing: Listing | undefined, selectedUnit: string | undefined, wallet: BuildWallet, available: UTxO.UTxO[], intent?: TxIntent): Promise<BuiltTx> {
  const compatibility = sourceOfferCompatibility(listing, offer);
  if (!compatibility.compatible) fail(compatibility.reason);
  const cache: VenueScriptCache = new Map();
  const utxo = await fetchUtxo(client, offer.utxo), resolved = await resolveVenueOrder(client, utxo, offer, scripts.network, "acceptOffer", cache);
  if (resolved.legacy) {
    if (utxoId(utxo) !== `${offer.utxo.txHash}#${offer.utxo.index}`) fail("Legacy offer provider returned a different source output.");
    available = available.filter(input => legacyOrdinaryWalletInput(input, wallet));
  }
  const order = resolved.jpg, target = order?.kind === "offer" ? order.target : resolved.jabOffer?.wanted, amount = order?.kind === "offer" ? order.amount : resolved.jabOffer?.price;
  if (!target || amount === undefined) fail("This existing offer has no verified transaction adapter.");
  if (offer.policyId !== target.policyId || offer.kind !== target.kind || (target.kind === "asset" && (offer.assetName ?? "") !== target.assetName) || BigInt(offer.amountLovelace) !== amount) fail("The existing offer target or amount changed. Refresh before signing.");
  const unit = selectedUnit ?? listing?.asset.unit ?? (target.kind === "asset" ? target.policyId + target.assetName : "");
  if (!unit) fail("Choose the NFT to sell into this collection offer.");
  const nft = listing ? await fetchUtxo(client, listing.utxo) : findExactNft(available, unit);
  const source = listing ? await resolveVenueOrder(client, nft, listing, scripts.network, "unlist", cache) : undefined;
  if (source && listing) listingFieldsFrom(nft, listing, source);
  if (listing && (utxoId(nft) === utxoId(utxo) || !source?.jpg || source.profile.id !== "jpg-v2-swap" || source.jpg.kind !== "ask" || source.jpg.unit !== unit || listing.asset.unit !== unit || Assets.getByUnit(nft.assets, unit) !== 1n || listing.asset.quantity !== "1" || BigInt(listing.priceLovelace) !== source.jpg.price)) fail("The listed NFT source no longer matches this existing offer.");
  const holderKey = source ? requireVenueWalletOwner(wallet, source) : paymentKeyHashHex(Address.toBech32(nft.address));
  requireWalletOwner(wallet, holderKey);
  if (resolved.jpg && [wallet.changeAddress, ...(wallet.addresses ?? [])].some(address => paymentKeyHashHex(address) === resolved.jpg!.owner)) fail("An offeror cannot fill its own existing offer.");
  if (resolved.legacy && holderKey === resolved.legacy.owner) fail("An offeror cannot fill its own legacy offer.");
  if (resolved.legacy) prepareLegacySettlement(wallet, resolved, utxo, "fill", holderKey, scripts.network);
  const sellerAddress = source ? venueOrderOwner(source).address : wallet.changeAddress;
  if (!sellerAddress) fail("The listed source has no authenticated full seller address.");
  const protocol = await client.getProtocolParameters();
  let settlement = resolved.jpg ? planForeignJpgOffer(resolved, utxo, unit, sellerAddress, protocol) : planForeignJabOffer(resolved, utxo, unit, sellerAddress, protocol);
  if (source && resolved.jpg?.kind === "offer") {
    const rawSeller = Assets.lovelaceOf(utxo.assets) - resolved.jpg.payouts.reduce((sum, payout) => sum + payout.lovelace, 0n);
    settlement = normalizeJpgPairProceeds(settlement, { ask: listing!.utxo, offer: offer.utxo, rawSeller }, protocol);
  }
  assertPreparedForeignTerms(offer, settlement);
  if (!source) recordWalletSpend(wallet, nft, unit);
  recordVenueDatum(wallet, resolved);
  let builder = client.newTx().attachScript({ script: resolved.script }).collectFrom({ inputs: [utxo], redeemer: foreignRedeemer(resolved, "buy"), label: "accept-existing-venue-offer" }).addSigner({ keyHash: KeyHash.fromHex(holderKey) });
  if (source) {
    recordVenueDatum(wallet, source);
    // JPG V2's bulk-accept branch checks every same-script source. Both spends
    // must use Accept; cancellation changes the indexed branch semantics.
    builder = builder.attachScript({ script: source.script }).collectFrom({ inputs: [nft], redeemer: foreignRedeemer(source, "buy"), label: "accept-owned-jpg-ask" });
  } else builder = builder.collectFrom({ inputs: [nft] });
  const expected = settlement.outputs.map((output, index) => ({ output, index }));
  for (const output of settlement.outputs) builder = payForeignOutput(builder, output);
  if (source && listing) {
    const refundAddress = venueOrderOwner(source).address;
    if (!refundAddress) fail("The listed source has no authenticated full owner refund address.");
    const refund = normalizeForeignOutput({ address: refundAddress, assets: sellerValue(nft, unit.slice(0, 56), unit.slice(56), Assets.lovelaceOf(nft.assets)), label: "Source escrow returned to owner" }, protocol);
    const lovelace = Assets.lovelaceOf(refund.assets);
    assertPreparedForeignTerms(listing, { outputs: [refund], price: BigInt(listing.priceLovelace), seller: 0n, royalty: 0n, venueFee: 0n, deposit: lovelace, nftDeposit: 0n, terms: { payouts: [{ address: refundAddress, lovelace: lovelace.toString(), label: refund.label }], sellerLovelace: "0", royaltyLovelace: "0", venueFeeLovelace: "0", depositLovelace: lovelace.toString(), escrowLovelace: Assets.lovelaceOf(nft.assets).toString(), nftDepositLovelace: "0" } });
    expected.push({ output: refund, index: expected.length });
    builder = payForeignOutput(builder, refund);
  }
  wallet.operationOutputCount = expected.length;
  return finishTransaction(client, builder, wallet, available.filter(input => utxoId(input) === utxoId(nft) || !Assets.getUnits(input.assets).some(asset => asset !== "lovelace" && asset.slice(0, 56) === target.policyId)), tx => {
    assertForeignOutputs(tx, expected);
    if (serviceTotal(tx) !== 0n) fail("Filling an existing foreign offer must not charge an Aggro service fee.");
    if (intent) {
      assertShownSplit(intent, settlement.seller, settlement.royalty);
      const summary = intentSettlementAmounts(intent);
      assertShownAmount("venue fee", settlement.venueFee, summary.venueFee);
      assertShownAmount("ADA with the offeror's NFT", settlement.nftDeposit, summary.nftDeposit);
    }
  });
}

async function buildAcceptOffer(
  client: QueryClient,
  scripts: AggroScripts,
  offer: Offer,
  listing: Listing | undefined,
  assetUnit: string | undefined,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
  intent?: TxIntent,
): Promise<BuiltTx> {
  if (offer.venue !== "aggro") return buildAcceptForeignOffer(client, scripts, offer, listing, assetUnit, wallet, available, intent);
  requireAggro(offer.venue, "Accept offer");
  const bidUtxo = await fetchUtxo(client, offer.utxo);
  const fields = bidFieldsFrom(bidUtxo, offer);
  if (Assets.getUnits(bidUtxo.assets).some((unit) => unit !== "lovelace") || Assets.lovelaceOf(bidUtxo.assets) !== fields.amount) fail("Bid value does not equal its datum amount.");
  const registry = await loadRegistry(client, scripts, fields.policyId);
  const holderGets = sellerProceeds(fields.amount, registry.bps);
  const royalty = royaltyAmount(fields.amount, registry.bps);
  let builder = client
    .newTx()
    .attachScript({ script: scripts.bid })
    .readFrom({ referenceInputs: [registry.utxo] });
  let nftUtxo: UTxO.UTxO;
  let assetName = fields.kind === "asset" ? fields.assetName : undefined;
  let ownerVkh: string;
  let ownerStake: string | null;
  if (listing) {
    requireAggro(listing.venue, "Accept offer");
    nftUtxo = await fetchUtxo(client, listing.utxo);
    const ask = askFieldsFrom(nftUtxo, listing);
    if (ask.policyId !== fields.policyId || (fields.kind === "asset" && ask.assetName !== fields.assetName)) fail("Ask does not match this bid.");
    assetName = ask.assetName;
    ownerVkh = ask.sellerVkh;
    ownerStake = ask.stakeHex ?? null;
    builder = builder
      .attachScript({ script: scripts.ask })
      .collectFrom({
        inputs: [nftUtxo],
        redeemer: askRedeemer.cancel(),
        label: "ask-cancel",
      })
      .addSigner({ keyHash: KeyHash.fromHex(ask.sellerVkh) });
  } else if (fields.kind === "asset" || assetUnit) {
    const unit =
      assetUnit ??
      (fields.kind === "asset" ? `${fields.policyId}${fields.assetName}` : "");
    if (!unit) fail("Choose the NFT to sell into this collection offer.");
    nftUtxo = findExactNft(available, unit);
    recordWalletSpend(wallet, nftUtxo, unit);
    if (assetName === undefined) assetName = splitUnit(unit).assetName;
    const holder = Address.toBech32(nftUtxo.address);
    ownerVkh = paymentKeyHashHex(holder);
    ownerStake = stakeKeyHex(holder);
    builder = builder
      .collectFrom({ inputs: [nftUtxo] })
      .addSigner({ keyHash: KeyHash.fromHex(ownerVkh) });
  } else {
    fail("Choose the NFT to sell into this collection offer.");
  }
  if (assetName === undefined) fail("Choose the NFT to sell into this collection offer.");
  requireSolePolicyNft(nftUtxo, fields.policyId, assetName);
  const nft = nftPiece(nftUtxo, fields.policyId, assetName);
  if (nft.quantity !== 1n) fail("Aggro bids can only be filled with one NFT.");
  builder = builder
    .collectFrom({
      inputs: [bidUtxo],
      redeemer: bidRedeemer.accept(),
      label: "accept-offer",
    })
    .payToAddress({
      address: payKey(fields.offerorVkh, fields.stakeHex, scripts.network),
      assets: nftAssets(nft.policyId, nft.assetName, 1n),
      datum: tagDatum(bidUtxo, PayRole.Nft),
      autoMinUtxo: true,
    })
    .payToAddress({
      address: payKey(ownerVkh, ownerStake, scripts.network),
      assets: Assets.fromLovelace(holderGets),
      autoMinUtxo: false,
      datum: tagDatum(bidUtxo, PayRole.Owner),
    });
  if (royalty > 0n) {
    builder = builder.payToAddress({
      address: payKey(registry.ownerVkh, registry.ownerStake, scripts.network),
      assets: Assets.fromLovelace(royalty),
          autoMinUtxo: false,
      datum: tagDatum(bidUtxo, PayRole.Royalty),
    });
  }
  builder = payService(builder, builderFee(wallet), scripts.network);
  return finishTransaction(client, builder, wallet, available.filter((utxo) => utxoId(utxo) === utxoId(nftUtxo) || !Assets.getUnits(utxo.assets).some((unit) => unit !== "lovelace" && unit.slice(0, 56) === nft.policyId)), (tx) => {
    assertExactOutputs(tx, [
      { datum: payTag(spentRef(bidUtxo).txHash, Number(bidUtxo.index), PayRole.Owner), lovelace: holderGets },
      ...(royalty > 0n ? [{ datum: payTag(spentRef(bidUtxo).txHash, Number(bidUtxo.index), PayRole.Royalty), lovelace: royalty }] : []),
    ]);
    assertShownBuy(intent, holderGets, royalty, serviceTotal(tx));
  });
}

function findExactNft(utxos: readonly UTxO.UTxO[], unit: string): UTxO.UTxO {
  const hit = utxos.find((utxo) => {
    try {
      const { policyId, assetName } = splitUnit(unit);
      requireSolePolicyNft(utxo, policyId, assetName);
      return true;
    } catch {
      return false;
    }
  });
  if (!hit) fail("Accept needs a UTxO that holds exactly one of that NFT.");
  return hit;
}

async function buildBundleMigration(
  client: QueryClient, scripts: AggroScripts, spec: Extract<TxBuildSpec,{action:"migrate"}>, wallet: BuildWallet, available: UTxO.UTxO[],
): Promise<BuiltTx> {
  const items=spec.items, listing=spec.listing;
  if (!items?.length || items.length>10 || !spec.migrationOrder || listing.venue==="aggro") fail("Review one to ten explicit Aggro NFT targets and their complete source allocation.");
  const source=await fetchUtxo(client,listing.utxo), resolved=await resolveVenueOrder(client,source,{...listing,recoveryOnly:true},scripts.network,"unlist",new Map());
  if (!resolved.profile.actions.migrate || resolved.profile.migration!=="atomic" || resolved.script._tag==="PlutusV1") fail("This source requires confirmed recovery before a separate Aggro listing.");
  const owner=requireVenueWalletOwner(wallet,resolved), active=paymentKeyHashHex(wallet.changeAddress), protocol=await client.getProtocolParameters();
  const seen=new Set<string>(), outputs:ForeignOutput[]=[], selected:Array<{unit:string;quantity:string}>=[], allocations:NonNullable<NonNullable<typeof spec.migrationOrder>["sourceAllocations"]>=[];
  for (const item of items) {
    if (!/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(item.unit) || seen.has(item.unit) || item.quantity!=="1" || Assets.getByUnit(source.assets,item.unit)!==1n || item.sourceUtxo && `${item.sourceUtxo.txHash}#${item.sourceUtxo.index}`!==utxoId(source) || /^(000643b0|0014df10|001bc280)/.test(item.unit.slice(56)) || !/^[1-9][0-9]{0,19}$/.test(item.priceLovelace) || BigInt(item.priceLovelace)>0xffffffffffffffffn || !/^[0-9]{1,4}$/.test(item.maxRoyaltyBps??"")) fail("Each migration target needs an eligible unique source NFT, its own price and a reviewed royalty ceiling.");
    seen.add(item.unit);
    const fresh=await client.getUtxoByUnit(item.unit);
    if (utxoId(fresh)!==utxoId(source) || Address.toBech32(fresh.address)!==Address.toBech32(source.address) || Assets.getByUnit(fresh.assets,item.unit)!==1n) fail("Migration target is not a fresh unique live NFT source.");
    const registry=await loadRegistry(client,scripts,item.unit.slice(0,56),true), price=BigInt(item.priceLovelace);
    if (registry.bps!==BigInt(item.maxRoyaltyBps!)) fail("Migration royalty ceiling changed. Refresh the target review.");
    const datum=askDatum({sellerVkh:active,policyId:item.unit.slice(0,56),assetName:item.unit.slice(56),price,stakeHex:stakeKeyHex(wallet.changeAddress),maxRoyaltyBps:registry.bps});
    const out=normalizeForeignOutput({address:scripts.askAddress,assets:Assets.fromHexStrings(item.unit.slice(0,56),item.unit.slice(56),1n,NFT_OUTPUT_LOVELACE),datum,label:"New Aggro listing"},protocol);
    await requireFillable(client,scripts,registry,price,wallet.changeAddress,Assets.lovelaceOf(out.assets),PayRole.Seller);
    outputs.push(out);selected.push({unit:item.unit,quantity:"1"});allocations.push({role:"taker",address:scripts.askAddress,value:{lovelace:"0",assets:[{unit:item.unit,quantity:"1"}]}});
  }
  const remaining=Assets.getUnits(source.assets).filter(unit=>unit!=="lovelace"&&!seen.has(unit)).sort().map(unit=>({unit,quantity:Assets.getByUnit(source.assets,unit).toString()}));
  let refundValue=Assets.fromLovelace(Assets.lovelaceOf(source.assets));for(const a of remaining) refundValue=Assets.merge(refundValue,Assets.fromHexStrings(a.unit.slice(0,56),a.unit.slice(56),BigInt(a.quantity),0n));
  outputs.push(normalizeForeignOutput({address:wallet.changeAddress,assets:refundValue,label:"Returned to you"},protocol));
  allocations.push({role:"maker",address:wallet.changeAddress,value:{lovelace:Assets.lovelaceOf(source.assets).toString(),assets:remaining}});
  const original=marketOrderSource(source,resolved.datumWitness?.cbor), manifest:NonNullable<typeof spec.migrationOrder>={version:1,orderId:canonicalMarketOrderId(resolved.profile.id,listing.utxo),network:scripts.network,profile:resolved.profile.id,source:original,makerAuthority:owner,refundAddress:wallet.changeAddress,offered:selected.sort((a,b)=>a.unit.localeCompare(b.unit)),obligations:[],sourceAllocations:allocations};
  assertMarketOrderManifest(manifest);
  if(marketOrderManifestKey(manifest)!==marketOrderManifestKey(spec.migrationOrder))fail("Migration source allocation or selected targets changed after review.");
  const terms=listing.marketTerms, total=outputs.reduce((sum,out)=>sum+Assets.lovelaceOf(out.assets),0n), planned=outputs.map(out=>({address:out.address,lovelace:Assets.lovelaceOf(out.assets).toString(),...(Assets.getUnits(out.assets).some(u=>u!=="lovelace")?{assets:Assets.getUnits(out.assets).filter(u=>u!=="lovelace").sort().map(unit=>({unit,quantity:Assets.getByUnit(out.assets,unit).toString()}))}:{}),label:out.label}));
  if(!terms||terms.sellerLovelace!=="0"||terms.royaltyLovelace!=="0"||terms.venueFeeLovelace!=="0"||terms.nftDepositLovelace!=="0"||terms.escrowLovelace!==original.value.lovelace||terms.depositLovelace!==total.toString()||JSON.stringify(terms.payouts.map(p=>[p.address,p.lovelace,p.label,(p.assets??[]).map(a=>[a.unit,a.quantity])]))!==JSON.stringify(planned.map(p=>[p.address,p.lovelace,p.label,(p.assets??[]).map(a=>[a.unit,a.quantity])])))fail("Migration output funding or complete refund changed after preparation.");
  recordVenueDatum(wallet,resolved);
  let builder=client.newTx().attachScript({script:resolved.script}).collectFrom({inputs:[source],redeemer:foreignRedeemer(resolved,"cancel")}).addSigner({keyHash:KeyHash.fromHex(owner)});
  if(active!==owner)builder=builder.addSigner({keyHash:KeyHash.fromHex(active)});
  for(const out of outputs)builder=payForeignOutput(builder,out);
  const fee=builderFee(wallet,items.length);builder=payService(builder,fee,scripts.network);wallet.operationOutputCount=outputs.length+(fee>0n?1:0);
  const ordinary=available.filter(u=>legacyOrdinaryWalletInput(u,wallet));
  const built=await finishTransaction(client,builder,wallet,ordinary,tx=>{assertForeignOutputs(tx,outputs.map((output,index)=>({index,output})));if(tx.body.mint)fail("Migration cannot mint assets.");});
  const live=await fetchUtxo(client,listing.utxo);
  if(JSON.stringify(marketOrderSource(live,resolved.datumWitness?.cbor))!==JSON.stringify(original))fail("Migration source changed before signing.");
  for(const item of items){const live=await client.getUtxoByUnit(item.unit);if(utxoId(live)!==utxoId(source)||Assets.getByUnit(live.assets,item.unit)!==1n)fail("Migration target changed before signing.");}
  return built;
}

async function buildMigrate(
  client: QueryClient,
  scripts: AggroScripts,
  listing: Listing,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  if (listing.venue === "aggro") fail("This listing already uses Aggro.");
  const utxo = await fetchUtxo(client, listing.utxo);
  const resolved = await resolveVenueOrder(client, utxo, listing, scripts.network, "migrate", new Map());
  if (resolved.profile.migration !== "atomic" || resolved.script._tag === "PlutusV1") fail("This legacy venue requires confirmed recovery to your wallet before a new Aggro listing.");
  const originalFields = listingFieldsFrom(utxo, listing, resolved);
  const cancelOwner = requireVenueWalletOwner(wallet, resolved);
  // Stake-authorized Wayup recovery may come from an older payment address.
  // The new Aggro ask is always owned by this connected wallet's payment key.
  const fields = resolved.wayup ? { ...originalFields, sellerVkh: paymentKeyHashHex(wallet.changeAddress), stakeHex: stakeKeyHex(wallet.changeAddress) } : originalFields;
  requireWalletOwner(wallet, fields.sellerVkh);
  const quantity = Assets.getByUnit(utxo.assets, fields.policyId + fields.assetName);
  if (quantity !== 1n || quantity !== quantityOf(listing)) fail("Migration requires one live matching NFT.");
  const registry = await loadRegistry(client, scripts, fields.policyId);
  const price = BigInt(listing.priceLovelace), protocol = await client.getProtocolParameters();
  if (price <= 0n) fail("The new Aggro ask price must be positive.");
  const sourceAda = Assets.lovelaceOf(utxo.assets), deposit = sourceAda > NFT_OUTPUT_LOVELACE ? sourceAda : NFT_OUTPUT_LOVELACE;
  const output = normalizeForeignOutput({ address: scripts.askAddress, assets: Assets.merge(utxo.assets, Assets.fromLovelace(deposit - sourceAda)), datum: askDatum({ sellerVkh: fields.sellerVkh, policyId: fields.policyId, assetName: fields.assetName, price, maxRoyaltyBps: registry.bps, stakeHex: matchingSellerStake(wallet, fields) }), label: "Aggro listing" }, protocol);
  const prepared = listing.marketTerms;
  if (!prepared || prepared.payouts.length !== 0 || prepared.sellerLovelace !== "0" || prepared.royaltyLovelace !== "0" || prepared.venueFeeLovelace !== "0" || prepared.escrowLovelace !== sourceAda.toString() || prepared.nftDepositLovelace !== "0" || BigInt(prepared.depositLovelace) !== Assets.lovelaceOf(output.assets)) fail("Refresh migration to review the new Aggro deposit before signing.");
  await requireFillable(client, scripts, registry, price, addressFromPaymentStake(fields.sellerVkh, matchingSellerStake(wallet, fields), scripts.network), Assets.lovelaceOf(output.assets), PayRole.Seller);
  recordVenueDatum(wallet, resolved);
  let builder = client.newTx().attachScript({ script: resolved.script }).collectFrom({ inputs: [utxo], redeemer: foreignRedeemer(resolved, "cancel"), label: `migrate ${listing.name}` }).addSigner({ keyHash: KeyHash.fromHex(fields.sellerVkh) });
  if (cancelOwner !== fields.sellerVkh) builder = builder.addSigner({ keyHash: KeyHash.fromHex(cancelOwner) });
  builder = payForeignOutput(builder, output);
  const fee = builderFee(wallet);
  builder = payService(builder, fee, scripts.network);
  wallet.operationOutputCount = 1 + (fee > 0n ? 1 : 0);
  return finishTransaction(client, builder, wallet, available, tx => assertForeignOutputs(tx, [{ index: 0, output }]));
}

async function buildRejectOffer(
  client: QueryClient,
  scripts: AggroScripts,
  offer: Offer,
  listing: Listing | undefined,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  requireAggro(offer.venue, "Reject offer");
  const bidUtxo = await fetchUtxo(client, offer.utxo);
  const fields = bidFieldsFrom(bidUtxo, offer);
  if (fields.kind === "collection") {
    fail("Collection offers cannot be rejected. Cancel is the offeror's action.");
  }
  let builder = client.newTx().attachScript({ script: scripts.bid });
  if (listing) {
    requireAggro(listing.venue, "Reject offer");
    const askUtxo = await fetchUtxo(client, listing.utxo);
    const ask = askFieldsFrom(askUtxo, listing);
    if (ask.policyId !== fields.policyId || ask.assetName !== fields.assetName) fail("Ask does not match this bid.");
    requireSolePolicyNft(askUtxo, fields.policyId, fields.assetName);
    builder = builder
      .attachScript({ script: scripts.ask })
      .collectFrom({
        inputs: [askUtxo],
        redeemer: askRedeemer.update(ask.price),
        label: "ask-keep",
      })
      .addSigner({ keyHash: KeyHash.fromHex(ask.sellerVkh) })
      .payToAddress({
        address: askUtxo.address,
        assets: askUtxo.assets,
        datum: inlineDatum(
          askDatum({
            sellerVkh: ask.sellerVkh,
            policyId: ask.policyId,
            assetName: ask.assetName,
            price: ask.price,
            maxRoyaltyBps: ask.maxRoyaltyBps,
            stakeHex: ask.stakeHex ?? null,
            continuation: spentRef(askUtxo),
          }),
        ),
        autoMinUtxo: false,
      });
  } else {
    const nftUtxo = findExactNft(available, `${fields.policyId}${fields.assetName}`);
    recordWalletSpend(wallet, nftUtxo);
    const holder = Address.toBech32(nftUtxo.address);
    builder = builder
      .collectFrom({ inputs: [nftUtxo] })
      .addSigner({ keyHash: KeyHash.fromHex(paymentKeyHashHex(holder)) });
  }
  builder = payService(
    builder
      .collectFrom({
        inputs: [bidUtxo],
        redeemer: bidRedeemer.reject(),
        label: "reject-offer",
      })
      .payToAddress({
        address: payKey(fields.offerorVkh, fields.stakeHex, scripts.network),
        assets: bidRefundAssets(bidUtxo),
        datum: tagDatum(bidUtxo, PayRole.Refund),
        autoMinUtxo: false,
      }),
    builderFee(wallet),
    scripts.network,
  );
  return finishTransaction(client, builder, wallet, available);
}

export async function buildUnsignedTx(opts: {
  intent: TxIntent;
  wallet: BuildWallet;
  network: NetworkId;
  client: QueryClient;
}): Promise<BuiltTx> {
  opts = { ...opts, wallet: { ...opts.wallet, operationWalletSpends: new Map(), operationDatums: [], operationOutputCount: undefined, operationForeign: false, operationValidity: undefined, operationTokenRiot: undefined, operationLegacy: undefined, operationLegacySettlement: undefined, operationServiceRequired: undefined, feeQuote: undefined, expectedServiceAddress: undefined, expectedServiceLovelace: undefined } };
  const spec = specFromIntent(opts.intent);
  assertTradeTargets(spec, opts.network);
  if (spec.action === "list" || spec.action === "offer") requireAggro(opts.intent.venue, spec.action === "list" ? "New listing" : "New offer");
  const feeQuote = (opts.intent as TxIntent & { feeQuote?: FeeQuote }).feeQuote;
  const count = feeOperationAssetCount(spec);
  const serviceRequired = spec.action === "redeem-activity" || spec.action === "settle-auction" ? false : spec.action === "unlist" ? spec.listings.some(listing => listing.venue === "aggro") : spec.action === "cancel-offer" || spec.action === "accept-offer" ? spec.offer.venue === "aggro" : true;
  if (opts.intent.aggroService !== serviceRequired) fail("The confirmed service policy does not match this market operation.");
  if (feeQuote && !serviceRequired) fail("This existing foreign action does not use an Aggro service quote.");
  if (feeQuote) {
    feeQuoteServiceFee(feeQuote, { assetCount: count, action: spec.action, network: opts.network, changeAddress: opts.wallet.changeAddress, releaseId: contractRelease(opts.network).id });
  }
  opts = { ...opts, wallet: { ...opts.wallet, operationServiceRequired: serviceRequired, feeQuote, expectedServiceAddress: contractRelease(opts.network).serviceAddress, expectedServiceLovelace: serviceRequired ? feeQuote ? BigInt(feeQuote.serviceLovelace) : aggroServiceFee(count) : 0n } };
  if (addr(opts.wallet.changeAddress).networkId !== (opts.network === "mainnet" ? 1 : 0)) fail("Wallet and application belong to different networks.");
  const scripts = aggroScripts(opts.network);
  const available = await loadWalletUtxos(opts.client, opts.wallet);
  try {
    if (isJpgOwnerCancelBatchBuild(spec)) return await buildJpgOwnerCancelBatchOperation({ ...opts, available, finish: finishTransaction });
    if (isCnftExchangeBuild(spec)) return await buildCnftExchangeOperation({ ...opts, available, finish: finishTransaction });
    if(isCnftEscrowBatch(spec))return await buildCnftEscrowBatch({...opts,available,finish:finishTransaction});
    if (isCnftAuctionBuild(spec)) return await buildCnftAuctionOperation({ ...opts, available, finish: finishTransaction });
    if (isJpgGeneralBatchBuild(spec)) return await buildJpgGeneralBatchOperation({ ...opts, available, finish: finishTransaction });
    if (isJpgValueOfferBuild(spec)) return await buildJpgValueOfferOperation({ ...opts, available, finish: finishTransaction });
    if (isLegacyJpgValueBuild(spec)) return await buildLegacyJpgValueOperation({ ...opts, available, finish: finishTransaction });
    if (isVenueValueBuild(spec)) return await buildVenueValueOperation({ ...opts, available, finish: finishTransaction });
    if (isTokenRiotCompleteBuild(spec)) return await buildTokenRiotCompleteOperation({ client: opts.client, network: opts.network, wallet: opts.wallet, available, intent: opts.intent, finish: finishTransaction });
    if (isTokenRiotBuild(spec)) return await buildTokenRiotOperation({ ...opts, available, finish: finishTransaction });
    if ((spec.action!=="buy"&&spec.action!=="unlist"||spec.listings.length===1)&&isJpgV3BasketBuild(spec)) return await buildJpgV3BasketOperation({ ...opts, available, finish: finishTransaction });
    if (isJpgGeneralBuild(spec)) return await buildJpgGeneralOperation({ ...opts, available, finish: finishTransaction });
    if (isJpgValueAskBuild(spec)) return await buildJpgValueAskOperation({ ...opts, available, finish: finishTransaction });
    if (isFliprNativeBuild(spec)) return await buildFliprNativeOperation({ ...opts, available, finish: finishTransaction });
    if (isJabLegacyBuild(spec)) return await buildJabLegacyOperation({ ...opts, available, finish: finishTransaction });
    if (isCnftBuild(spec)) return await buildCnftOperation({ ...opts, available, finish: finishTransaction });
    switch (spec.action) {
      case "list":
        return await buildList(
          opts.client,
          scripts,
          spec.items,
          opts.wallet,
          available,
        );
      case "buy":
        return await buildBuy(
          opts.client,
          scripts,
          spec.listings,
          opts.wallet,
          available,
          opts.intent,
        );
      case "unlist":
        return await buildUnlist(
          opts.client,
          scripts,
          spec.listings,
          opts.wallet,
          available,
          opts.intent,
        );
      case "update-price":
        return await buildUpdatePrice(
          opts.client,
          scripts,
          spec.listing,
          BigInt(spec.newPriceLovelace),
          opts.wallet,
          available,
        );
      case "offer":
        return await buildOffer(
          opts.client,
          scripts,
          spec,
          opts.wallet,
          available,
        );
      case "cancel-offer":
        return await buildCancelOffer(
          opts.client,
          scripts,
          spec.offer,
          opts.wallet,
          available,
        );
      case "accept-offer":
        return await buildAcceptOffer(
          opts.client,
          scripts,
          spec.offer,
          spec.listing,
          spec.assetUnit,
          opts.wallet,
          available,
          opts.intent,
        );
      case "reject-offer":
        return await buildRejectOffer(
          opts.client,
          scripts,
          spec.offer,
          spec.listing,
          opts.wallet,
          available,
        );
      case "migrate":
        if (spec.items?.length) return await buildBundleMigration(opts.client,scripts,spec,opts.wallet,available);
        return await buildMigrate(
          opts.client,
          scripts,
          spec.listing,
          opts.wallet,
          available,
        );
    }
  } catch (error) {
    fail(causeMessage(error));
  }
}

export async function submitSignedCbor(
  client: QueryClient,
  cbor: string,
): Promise<string> {
  const tx = decodeDatumTransaction(cbor);
  const hash = await client.submitTx(tx);
  return TransactionHash.toHex(hash);
}
