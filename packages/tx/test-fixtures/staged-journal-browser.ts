import { Address, Assets, Data, KeyHash, PrivateKey, Time, Transaction, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { expect } from "vitest";
import { buildUnsignedTx } from "@aggro/tx/build";
import { unlistIntent } from "@aggro/tx";
import { approvedReleases } from "@aggro/tx/approved-release";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import deployments from "./legacy-deployments.json";
import historical from "./legacy-mainnet-witnesses.json";
import protocol from "./mainnet-protocol-2026-10-14.json";
import releases from "./releases.json";
import { createForeignGoHarness } from "./foreign-browser-harness";
import { assertStagedBrowserRelisting } from "./staged-browser-harness";
import { decodeLegacyMarketDatum, legacyMarketAskPrice } from "../src/legacy-market";
import { legacyNamedOrder } from "../src/legacy-named-value";
import { bytesToHex, hexToBytes } from "../src/hex";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "@aggro/tx/public-provider";


const seed = "11".repeat(32), key = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed)));
export function createStagedJournalBrowserHarness() {
  const previous = approvedReleases.mainnet;
  approvedReleases.mainnet = releases.mainnet as ContractRelease;
  const harness = createForeignGoHarness({});
  return { ...harness, cleanup() { harness.cleanup(); approvedReleases.mainnet = previous; } };
}
function marker<T>(output: string, prefix: string): T {
  const row = output.split("\n").find(line => line.startsWith(prefix));
  if (!row) throw new Error(output);
  return JSON.parse(row.slice(prefix.length)) as T;
}
export async function assertStagedJournalBrowserRecovery(options: {
  pointer: boolean;
  harness: ReturnType<typeof createStagedJournalBrowserHarness>;
  restore: (listing: Listing) => Listing;
  review: (draft: TxIntent, prepared: TxIntent, changeAddress: string) => void;
  onRecovery: (body: { cbor: string; hash: string; wallet: { changeAddress: string; addresses: string[] } }) => void;
}) {
  const { pointer, harness, restore, review, onRecovery } = options;
    const profile = "jpg-legacy-buysell";
    const original = historical.witnesses.find(row => row.profile === profile)!;
    const decoded = Data.fromCBORHex(original.datumCbor);
    if (!(decoded instanceof Data.Constr)) throw new Error("Expected named source constructor.");
    const raw = Data.toCBORHex(new Data.Constr({ index: decoded.index, fields: [hexToBytes(key), ...decoded.fields.slice(1)] }));
    const source: PublicUTxO = { ...original.source, txHash: "cc".repeat(32), datum: raw, datumType: "hash", datumHash: bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), assets: [...original.source.assets, { unit: "00".repeat(28), quantity: "18446744073709551615" }] };
    const datum = decodeLegacyMarketDatum(raw, profile)!;
    const parsed = legacyNamedOrder(decodeUTxO(source), raw, datum);
    expect(parsed.recoveryOnly).toBe(false);
    const address = pointer ? Address.toBech32(new Address.Address({ networkId: 1, paymentCredential: KeyHash.fromHex(key), pointer: { slot: 2498243, txIndex: 27, certIndex: 3 } })) : addressFromPaymentStake(key, "77".repeat(28), "mainnet");
    const wallet = { changeAddress: address, addresses: [address] };
    const unit = datum.sale!.policyId + datum.sale!.assetName;
    const listing: Listing = { id: parsed.manifest.orderId, venue: "jpg-v2", chain: "cardano", marketProfile: profile, marketAddress: source.address, marketOwnerKey: key, marketOrder: parsed.manifest, recoveryOnly: false, seller: parsed.manifest.refundAddress, utxo: { txHash: source.txHash, index: source.index }, priceLovelace: legacyMarketAskPrice(Data.fromCBORHex(raw), profile, source.assets)!.toString(), collectionPolicyId: unit.slice(0, 56), asset: { unit, policyId: unit.slice(0, 56), assetName: unit.slice(56), quantity: "1" }, name: "Persisted complete source", image: "" };
    const restored = restore(listing);
    expect(restored.marketOrder).toEqual(parsed.manifest);
    const intent = unlistIntent([restored]);
    const rows: PublicUTxO[] = [source, { txHash: "aa".repeat(32), index: 0, address, lovelace: "500000000", assets: [] }, { txHash: "bb".repeat(32), index: 0, address, lovelace: "50000000", assets: [] }];
    const slot = () => Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig);
    const fixture = (review: TxIntent, built?: { cbor: string; hash: string }) => ({ release: releases.mainnet, request: { intent: review, wallet, cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "" }, rows, protocol, tip: Number(slot()), validateOnly: true });
    const prepared = marker<TxIntent>(await harness.run(fixture(intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:");
    if (prepared.build?.action !== "unlist") throw new Error("Expected owner recovery.");
    review(intent, prepared, address);
    expect(prepared.build.listings[0]!.marketOrder?.source.value.assets).toEqual(parsed.manifest.source.value.assets);
    const evaluated: string[] = [];
    const api = {
      protocol: async () => protocol,
      chainContext: async () => ({ network: "mainnet", slot: slot().toString(), blockSlot: slot().toString(), unixTimeMs: Date.now().toString() }),
      script: async () => ({ cbor: deployments.profiles.find(row => row.id === profile)!.cbor, language: "PlutusV1" }),
      datum: async () => ({ cbor: raw }),
      utxos: async ({ body }: { body: { refs?: Array<{ txHash: string; index: number }>; address?: string; addresses?: string[] } }) => rows.filter(row => body.refs ? body.refs.some(ref => ref.txHash === row.txHash && ref.index === row.index) : body.address ? body.address === row.address : body.addresses?.includes(row.address)),
      evaluate: async ({ body }: { body: { cbor: string } }) => { evaluated.push(body.cbor); return marker<Array<{ tag: "spend"; index: number; memory: string; cpu: string }>>(await harness.run({ cbor: body.cbor, rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); },
    };
    const built = await buildUnsignedTx({ intent: prepared, wallet, network: "mainnet", client: makePublicChainClient(api as unknown as PublicAPI, "mainnet") });
    expect(evaluated.at(-1)).toBe(built.cbor);
    const tx = Transaction.fromCBORHex(built.cbor);
    for (const asset of source.assets) expect(Assets.getByUnit(tx.body.outputs[0]!.assets, asset.unit)).toBe(BigInt(asset.quantity));
    expect(await harness.run(fixture(prepared, built), "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
    onRecovery({ ...built, wallet });
    await assertStagedBrowserRelisting({ harness, recovery: built, listing: prepared.build.listings[0]!, rows, wallet, release: releases.mainnet as ContractRelease, protocol, seed });
}
