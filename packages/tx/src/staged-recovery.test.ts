import type { PublicUTxO } from "@aggro/api";
import { marketProfileById, type Listing, type MarketOrderManifest, type TxIntent, type Venue } from "@aggro/types";
import { Address, Assets, CBOR, Data, DatumHash, InlineDatum, KeyHash, Mint, PlutusV1, PlutusV2, PrivateKey, Redeemer, Redeemers, Script, ScriptHash, ScriptRef, Transaction, TransactionBody, TransactionHash, TransactionInput, TransactionWitnessSet, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it, vi } from "vitest";

// Candidate capability exists only in this isolated test module.
vi.mock("../../../backend/registry/market-profiles.json", async original => {
  const { default: catalog } = await original<{ default: typeof import("../../../backend/registry/market-profiles.json") }>();
  return { default: { ...catalog, profiles: catalog.profiles.map(profile => profile.id === "genesis-v2" ? { ...profile, actions: { ...profile.actions, unlist: true } } : profile) } };
});
import legacyDeployments from "../test-fixtures/legacy-deployments.json";
import tokenRiot from "../test-fixtures/tokenriot-mainnet.json";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { readCborSlices, replaceTransactionWitness, transactionBodyBytes } from "./cbor-slices.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { assertStagedRecoveryOutput, deriveStagedRecoveryProof, parseStagedRecoveryReview, stagedRecoveryReview, verifyStagedWalletOutput, type StagedRecoveryProof, type StagedRecoveryReview } from "./staged-recovery.ts";

const key = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("11".repeat(32))));
const address = addressFromPaymentStake(key, "77".repeat(28), "mainnet");
const enterprise = addressFromPaymentStake(key, null, "mainnet");
const otherAddress = addressFromPaymentStake("22".repeat(28), "77".repeat(28), "mainnet");
const unit = "aa".repeat(28) + "41", ancillary = "bb".repeat(28) + "";
const source = { txHash: "cc".repeat(32), index: 3 };
const wallet = { changeAddress: address, addresses: [address, otherAddress] };
const profiles = [...legacyDeployments.profiles.map(item => item.id), "tokenriot-market"];
function fixture(profileId = "jpg-legacy-buysell") {
  const profile = marketProfileById(profileId)!;
  const listing: Listing = { id: "legacy-order", chain: "cardano", venue: profile.venue as Venue, marketProfile: profileId, marketAddress: scriptAddressFromHash(ScriptHash.fromHex(profile.paymentHash), "mainnet"), marketOwnerKey: key, utxo: source, asset: { policyId: unit.slice(0, 56), assetName: unit.slice(56), unit, quantity: "1" }, seller: profileId === "tokenriot-market" ? address : enterprise, name: "NFT", image: "", priceLovelace: "100000000", collectionPolicyId: unit.slice(0, 56) };
  const script = profileId === "tokenriot-market" ? new PlutusV2.PlutusV2({ bytes: hexToBytes(tokenRiot.programs.market.cbor) }) : new PlutusV1.PlutusV1({ bytes: hexToBytes(legacyDeployments.profiles.find(item => item.id === profileId)!.cbor) });
  const output = new TxOut.TransactionOutput({ address: Address.fromBech32(address), assets: Assets.merge(Assets.fromHexStrings(unit.slice(0, 56), unit.slice(56), 1n, 3_000_000n), Assets.fromHexStrings(ancillary, "", 7n, 0n)) });
  const inputs = [new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex("11".repeat(32)), index: 0n }), new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(source.txHash), index: BigInt(source.index) })];
  const tx = new Transaction.Transaction({ body: new TransactionBody.TransactionBody({ inputs, outputs: [new TxOut.TransactionOutput({ address: Address.fromBech32(otherAddress), assets: Assets.fromLovelace(9_000_000n) }), output], fee: 500_000n, ttl: 10_000n, requiredSigners: [KeyHash.fromHex(key)] }), witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...(script._tag === "PlutusV1" ? { plutusV1Scripts: [script] } : { plutusV2Scripts: [script] }), redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ tag: "spend", index: 1n, data: new Data.Constr({ index: ["jpg-legacy-buysell", "genesis-v2", "genesis-v3", "flipr-v1", "flipr-v2"].includes(profileId) ? 1n : 0n, fields: [] }), exUnits: new Redeemer.ExUnits({ mem: 1000n, steps: 10000n }) })]) }), isValid: true, auxiliaryData: null });
  function derive(changed = tx, listingOverride = listing, selectedWallet = wallet) { const cbor = Transaction.toCBORHex(changed); return deriveStagedRecoveryProof({ cbor, hash: bytesToHex(blake2b(Transaction.extractBodyBytes(hexToBytes(cbor)), { dkLen: 32 })), listing: listingOverride, network: "mainnet", wallet: selectedWallet }); }
  return { tx, listing, output, derive };
}
function changedBody(tx: Transaction.Transaction, changes: Partial<TransactionBody.TransactionBody>): Transaction.Transaction { return new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, ...changes }) }); }
function row(proof: StagedRecoveryProof): PublicUTxO { return { ...proof.returnedUtxo, address: proof.address, lovelace: proof.lovelace, assets: proof.assets.map(asset => ({ ...asset })) }; }
function walletCbor(proof: StagedRecoveryProof, changes: Partial<TxOut.TransactionOutput> = {}, ref = proof.returnedUtxo): string {
  let assets = Assets.fromLovelace(BigInt(proof.lovelace));
  for (const item of proof.assets) assets = Assets.merge(assets, Assets.fromHexStrings(item.unit.slice(0, 56), item.unit.slice(56), BigInt(item.quantity), 0n));
  return CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(ref.txHash), index: BigInt(ref.index) }))), CBOR.fromCBORHex(TxOut.toCBORHex(new TxOut.TransactionOutput({ address: Address.fromBech32(proof.address), assets, ...changes })))]);
}

function lockedFixture() {
  const f = fixture("tokenriot-market"), configurationRef = { txHash: "dd".repeat(32), index: 2 }, cashier = addressFromPaymentStake("33".repeat(28), null, "mainnet");
  const original: MarketOrderManifest = { version: 1, orderId: `tokenriot-market:${source.txHash}#${source.index}`, network: "mainnet", profile: "tokenriot-market", source: { ref: source, address: f.listing.marketAddress!, datumHash: "ee".repeat(32), value: { lovelace: "3000000", assets: [{ unit, quantity: "1" }, { unit: ancillary, quantity: "7" }] } }, makerAuthority: key, refundAddress: address, offered: [{ unit, quantity: "1" }, { unit: ancillary, quantity: "7" }], obligations: [{ payoutIndex: 0, address, exact: { lovelace: "100000000" } }] };
  const prepared: MarketOrderManifest = { ...structuredClone(original), offered: [], sourceAllocations: [{ role: "maker", address, value: structuredClone(original.source.value) }] };
  const listing = { ...f.listing, marketOrder: original };
  const tx = changedBody(f.tx, { outputs: [f.output, new TxOut.TransactionOutput({ address: Address.fromBech32(cashier), assets: Assets.fromLovelace(1000000n) }), f.tx.body.outputs[0]!], referenceInputs: [new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(configurationRef.txHash), index: BigInt(configurationRef.index) })] });
  const locked = new Transaction.Transaction({ ...tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...tx.witnessSet, redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ ...tx.witnessSet.redeemers!.toArray()[0]!, data: new Data.Constr({ index: 8n, fields: [] }) })]) }) });
  const intent: TxIntent = { kind: "unlist", venue: "tokenriot", chain: "cardano", aggroService: false, description: "Reviewed locked recovery", notes: [], build: { action: "unlist", listings: [{ ...listing, marketOrder: prepared, marketTerms: { payouts: [{ address: cashier, lovelace: "1000000", label: "Venue fee" }], sellerLovelace: "0", royaltyLovelace: "0", venueFeeLovelace: "1", depositLovelace: "3000000", escrowLovelace: "3000000", nftDepositLovelace: "0" } }] }, payouts: [{ address, lovelace: "3000000", assets: original.source.value.assets, label: "Returned to you", side: "info" }, { address: cashier, lovelace: "1", label: "Venue fee", side: "debit" }, { address, lovelace: "999999", label: "Additional output funding", side: "debit" }] };
  const review: StagedRecoveryReview = { kind: "tokenriot-c8", configurationRef, cashier: { address: cashier, lovelace: "1000000" } };
  const options = (value = locked) => { const cbor = Transaction.toCBORHex(value); return { cbor, hash: bytesToHex(blake2b(transactionBodyBytes(cbor), { dkLen: 32 })), listing, wallet, network: "mainnet" as const }; };
  return { tx: locked, listing, intent, review, options };
}

describe("bounded Token Riot C8 staged review projection", () => {
  it("retains only the exact prepared fee/reference receipt and resumes from original bytes", () => {
    const f = lockedFixture(), review = stagedRecoveryReview({ ...f.options(), intent: f.intent });
    expect(review).toEqual(f.review);
    expect(parseStagedRecoveryReview(JSON.parse(JSON.stringify(review)))).toEqual(review);
    const proof = deriveStagedRecoveryProof({ ...f.options(), recoveryReview: review });
    expect(proof.returnedUtxo.index).toBe(0);
    expect(proof.assets).toEqual(f.listing.marketOrder.source.value.assets);
    expect(() => assertStagedRecoveryOutput(proof, [row(proof)], "mainnet", wallet)).not.toThrow();
    expect(() => verifyStagedWalletOutput(proof, [walletCbor(proof)], "mainnet", wallet)).not.toThrow();
    expect(() => deriveStagedRecoveryProof(f.options())).toThrow(/references/);
  });
  it("keeps C0 and other owner exits free of C8 receipt exceptions", () => {
    const f = fixture("tokenriot-market"), cbor = Transaction.toCBORHex(f.tx), options = { cbor, hash: f.derive().txHash, listing: f.listing, wallet, network: "mainnet" as const };
    expect(stagedRecoveryReview({ ...options, intent: undefined })).toBeUndefined();
    expect(parseStagedRecoveryReview(undefined)).toBeUndefined();
    expect(() => deriveStagedRecoveryProof({ ...options, recoveryReview: lockedFixture().review })).toThrow(/configuration reference/);
    const legacy = fixture(), raw = Transaction.toCBORHex(legacy.tx);
    expect(() => deriveStagedRecoveryProof({ cbor: raw, hash: legacy.derive().txHash, listing: legacy.listing, wallet, network: "mainnet", recoveryReview: lockedFixture().review })).toThrow(/Token Riot source/);
  });
  it("rejects malformed receipt addresses, references, amounts and additional fields", () => {
    const { review } = lockedFixture();
    for (const value of [null, {}, { ...review, kind: "c8" }, { ...review, extra: true }, { ...review, configurationRef: { ...review.configurationRef, index: 65536 } }, { ...review, configurationRef: { ...review.configurationRef, txHash: "00" } }, { ...review, configurationRef: { ...review.configurationRef, extra: true } }, ...["0", "01", "-1", "1.1", "18446744073709551616"].map(lovelace => ({ ...review, cashier: { ...review.cashier, lovelace } })), { ...review, cashier: { ...review.cashier, address: addressFromPaymentStake(key, null, "preview") } }, { ...review, cashier: { ...review.cashier, address: scriptAddressFromHash(ScriptHash.fromHex("33".repeat(28)), "mainnet") } }, { ...review, cashier: { ...review.cashier, assets: [] } }]) expect(() => parseStagedRecoveryReview(value)).toThrow();
  });
  it("rejects changed prepared source, allocations, fee, ordered review and minimum funding", () => {
    const f = lockedFixture();
    const mutations: Array<(intent: TxIntent) => void> = [
      intent => { intent.aggroService = true; },
      intent => { if (intent.build?.action === "unlist") intent.build.listings.push(intent.build.listings[0]!); },
      intent => { if (intent.build?.action === "unlist") delete intent.build.listings[0]!.marketOrder; },
      intent => { if (intent.build?.action === "unlist") intent.build.listings[0]!.marketOrder!.sourceAllocations![0]!.role = "taker"; },
      intent => { if (intent.build?.action === "unlist") intent.build.listings[0]!.marketOrder!.source.datumHash = "11".repeat(32); },
      intent => { if (intent.build?.action === "unlist") intent.build.listings[0]!.marketTerms!.payouts[0]!.lovelace = "1000001"; },
      intent => { if (intent.build?.action === "unlist") intent.build.listings[0]!.marketTerms!.sellerLovelace = "1"; },
      intent => { intent.payouts[1]!.lovelace = "2"; },
      intent => { intent.payouts[0]!.assets = [{ unit, quantity: "1" }]; },
      intent => { intent.payouts.reverse(); },
      intent => { intent.payouts[2]!.lovelace = "999998"; },
      intent => { intent.payouts.push({ address: otherAddress, lovelace: "1", label: "Other", side: "debit" }); },
    ];
    for (const mutate of mutations) { const intent = structuredClone(f.intent); mutate(intent); expect(() => stagedRecoveryReview({ ...f.options(), intent })).toThrow(); }
  });
  it("rejects substituted references, cashier/source Values, output roles and redeemers", () => {
    const f = lockedFixture(), body = f.tx.body, cashier = body.outputs[1]!, returned = body.outputs[0]!;
    const bodies = [
      new TransactionBody.TransactionBody({ ...body, referenceInputs: undefined }),
      new TransactionBody.TransactionBody({ ...body, referenceInputs: [...body.referenceInputs!, body.referenceInputs![0]!] }),
      new TransactionBody.TransactionBody({ ...body, referenceInputs: [body.inputs[0]!] }),
      new TransactionBody.TransactionBody({ ...body, inputs: [...body.inputs, body.referenceInputs![0]!] }),
      new TransactionBody.TransactionBody({ ...body, collateralInputs: [body.referenceInputs![0]!] }),
      new TransactionBody.TransactionBody({ ...body, outputs: [returned, new TxOut.TransactionOutput({ ...cashier, address: Address.fromBech32(otherAddress) }), body.outputs[2]!] }),
      new TransactionBody.TransactionBody({ ...body, outputs: [returned, new TxOut.TransactionOutput({ ...cashier, assets: Assets.fromLovelace(1000001n) }), body.outputs[2]!] }),
      new TransactionBody.TransactionBody({ ...body, outputs: [returned, new TxOut.TransactionOutput({ ...cashier, assets: Assets.merge(cashier.assets, Assets.fromHexStrings(ancillary, "", 1n)) }), body.outputs[2]!] }),
      new TransactionBody.TransactionBody({ ...body, outputs: [new TxOut.TransactionOutput({ ...returned, assets: Assets.merge(returned.assets, Assets.fromHexStrings(ancillary, "", -1n)) }), cashier, body.outputs[2]!] }),
      new TransactionBody.TransactionBody({ ...body, outputs: [new TxOut.TransactionOutput({ ...returned, assets: Assets.merge(returned.assets, Assets.fromLovelace(-1n)) }), cashier, body.outputs[2]!] }),
      new TransactionBody.TransactionBody({ ...body, outputs: [returned, cashier, new TxOut.TransactionOutput({ ...body.outputs[2]!, address: cashier.address })] }),
      new TransactionBody.TransactionBody({ ...body, outputs: [cashier, returned, body.outputs[2]!] }),
    ];
    for (const changed of bodies) expect(() => deriveStagedRecoveryProof({ ...f.options(new Transaction.Transaction({ ...f.tx, body: changed })), recoveryReview: f.review })).toThrow();
    const redeemer = f.tx.witnessSet.redeemers!.toArray()[0]!;
    for (const data of [new Data.Constr({ index: 0n, fields: [] }), new Data.Constr({ index: 8n, fields: [0n] })]) {
      const changed = new Transaction.Transaction({ ...f.tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...f.tx.witnessSet, redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ ...redeemer, data })]) }) });
      expect(() => deriveStagedRecoveryProof({ ...f.options(changed), recoveryReview: f.review })).toThrow(/cancellation/);
    }
    expect(() => deriveStagedRecoveryProof({ ...f.options(), recoveryReview: { ...f.review, configurationRef: { ...f.review.configurationRef, index: 1 } } })).toThrow(/configuration reference/);
    expect(() => deriveStagedRecoveryProof({ ...f.options(), recoveryReview: { ...f.review, cashier: { ...f.review.cashier, lovelace: "1000001" } } })).toThrow(/cashier/);
  });
});

describe("staged recovery binds the original transaction body", () => {
  it.each(profiles)("snapshots exact %s output index, address and complete Value", profile => {
    const proof = fixture(profile).derive();
    expect(proof).toMatchObject({ sourceUtxo: source, returnedUtxo: { txHash: proof.txHash, index: 1 }, unit, address, lovelace: "3000000", assets: [{ unit, quantity: "1" }, { unit: ancillary, quantity: "7" }] });
    expect(() => assertStagedRecoveryOutput(proof, [row(proof)], "mainnet", wallet)).not.toThrow();
    expect(() => verifyStagedWalletOutput(proof, [walletCbor(proof)], "mainnet", wallet)).not.toThrow();
  });
  it("uses the same known owner address as V1 recovery rather than the indexer's enterprise alias", () => {
    const f = fixture();
    expect(f.listing.seller).toBe(enterprise);
    expect(f.derive().address).toBe(address);
    expect(() => f.derive(f.tx, f.listing, { changeAddress: otherAddress, addresses: [enterprise] })).toThrow(/exact owner refund/);
  });
  it.each([0x8000000000000000n, 0xffffffffffffffffn])("retains uint64 recovered native quantities at %s through node and wallet proof", quantity => {
    const f = fixture();
    const output = new TxOut.TransactionOutput({ ...f.output, assets: Assets.merge(Assets.fromHexStrings(unit.slice(0, 56), unit.slice(56), 1n, 3_000_000n), Assets.fromHexStrings(ancillary, "", quantity, 0n)) });
    const proof = f.derive(changedBody(f.tx, { outputs: [output] }));
    expect(proof.assets.find(asset => asset.unit === ancillary)?.quantity).toBe(quantity.toString());
    expect(() => assertStagedRecoveryOutput(proof, [row(proof)], "mainnet", wallet)).not.toThrow();
    expect(() => verifyStagedWalletOutput(proof, [walletCbor(proof)], "mainnet", wallet)).not.toThrow();
    expect(() => assertStagedRecoveryOutput({ ...proof, assets: proof.assets.map(asset => asset.unit === ancillary ? { ...asset, quantity: "18446744073709551616" } : asset) }, [row(proof)], "mainnet", wallet)).toThrow();
  });
  it("keeps the Token Riot datum owner's full address rather than changing its stake credential", () => {
    const f = fixture("tokenriot-market");
    const aliasOutput = new TxOut.TransactionOutput({ ...f.output, address: Address.fromBech32(enterprise) });
    expect(() => f.derive(changedBody(f.tx, { outputs: [aliasOutput] }))).toThrow(/exact owner refund/);
    expect(f.derive(f.tx, f.listing, { changeAddress: otherAddress, addresses: [enterprise] }).address).toBe(address);
  });
  it("hashes original noncanonical body bytes without reserializing them", () => {
    const f = fixture(), original = CBOR.fromCBORHexWithFormat(Transaction.toCBORHex(f.tx));
    if (original.format._tag !== "array" || original.format.children[0]!._tag !== "map") throw new Error("Missing body format");
    const format = { ...original.format, children: [{ ...original.format.children[0], length: { tag: "indefinite" as const } }, ...original.format.children.slice(1)] };
    const cbor = CBOR.toCBORHexWithFormat(original.value, format), hash = bytesToHex(blake2b(Transaction.extractBodyBytes(hexToBytes(cbor)), { dkLen: 32 }));
    expect(deriveStagedRecoveryProof({ cbor, hash, listing: f.listing, wallet, network: "mainnet" }).txHash).toBe(hash);
  });
  it("refuses mismatched body hash, invalid transaction and malformed or oversized CBOR", () => {
    const f = fixture(), cbor = Transaction.toCBORHex(f.tx);
    expect(() => deriveStagedRecoveryProof({ cbor, hash: "ff".repeat(32), listing: f.listing, wallet, network: "mainnet" })).toThrow(/hash/);
    expect(() => f.derive(new Transaction.Transaction({ ...f.tx, isValid: false }))).toThrow(/successful/);
    for (const bad of ["zz", "80", cbor + "00", "ff".repeat(32769)]) expect(() => deriveStagedRecoveryProof({ cbor: bad, hash: f.derive().txHash, listing: f.listing, wallet, network: "mainnet" })).toThrow();
  });
  it("rejects unsupported profiles, another network, missing owner control and altered source identity", () => {
    const f = fixture();
    for (const patch of [{ marketProfile: "jab-legacy" }, { marketProfile: "jpg-v2-swap" }, { marketAddress: otherAddress }, { marketOwnerKey: "22".repeat(28) }, { asset: { ...f.listing.asset, quantity: "2" } }, { utxo: { ...source, index: 65536 } }, { utxo: { ...source, txHash: "dd".repeat(32) } }]) expect(() => f.derive(f.tx, { ...f.listing, ...patch })).toThrow();
    expect(() => f.derive(f.tx, f.listing, { changeAddress: otherAddress, addresses: [] })).toThrow(/owner/);
    expect(() => deriveStagedRecoveryProof({ cbor: Transaction.toCBORHex(f.tx), hash: f.derive().txHash, listing: f.listing, wallet, network: "preprod" })).toThrow(/profile/);
    expect(() => f.derive(changedBody(f.tx, { requiredSigners: [KeyHash.fromHex("22".repeat(28))] }))).toThrow(/single owner/);
  });
  it("refuses duplicated/missing source, minting, reference inputs and other script contexts", () => {
    const f = fixture();
    expect(() => f.derive(changedBody(f.tx, { inputs: [f.tx.body.inputs[1]!, f.tx.body.inputs[1]!] }))).toThrow(/exact source/);
    expect(() => f.derive(changedBody(f.tx, { inputs: [f.tx.body.inputs[0]!] }))).toThrow(/exact source/);
    expect(() => f.derive(changedBody(f.tx, { mint: Mint.empty() }))).toThrow(/minting/);
    expect(() => f.derive(changedBody(f.tx, { referenceInputs: [f.tx.body.inputs[0]!] }))).toThrow(/references/);
    expect(() => f.derive(new Transaction.Transaction({ ...f.tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...f.tx.witnessSet, plutusV2Scripts: [new PlutusV2.PlutusV2({ bytes: hexToBytes(tokenRiot.programs.market.cbor) })] }) }))).toThrow(/only its pinned/);
    const original = f.tx.witnessSet.redeemers!.toArray()[0]!;
    expect(() => f.derive(new Transaction.Transaction({ ...f.tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...f.tx.witnessSet, redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ ...original, data: new Data.Constr({ index: 0n, fields: [] }) })]) }) }))).toThrow(/cancellation/);
  });
  it("rejects duplicate NFT deliveries, changed owner, datum/refscript outputs and extra signers", () => {
    const f = fixture();
    expect(() => f.derive(changedBody(f.tx, { outputs: [f.output, f.output] }))).toThrow(/NFT once/);
    expect(() => f.derive(changedBody(f.tx, { outputs: [new TxOut.TransactionOutput({ ...f.output, address: Address.fromBech32(otherAddress) })] }))).toThrow(/exact owner/);
    for (const datumOption of [new InlineDatum.InlineDatum({ data: 0n }), DatumHash.fromHex("aa".repeat(32))]) expect(() => f.derive(changedBody(f.tx, { outputs: [new TxOut.TransactionOutput({ ...f.output, datumOption })] }))).toThrow(/ordinary outputs/);
    expect(() => f.derive(changedBody(f.tx, { requiredSigners: [KeyHash.fromHex(key), KeyHash.fromHex("22".repeat(28))] }))).toThrow(/single owner/);
  });
  it("rejects duplicate primitive and byte-string map keys before domain decoding", () => {
    const f = fixture(), cbor = Transaction.toCBORHex(f.tx);
    const raw = CBOR.fromCBORHexWithFormat(cbor);
    if (!Array.isArray(raw.value) || !(raw.value[0] instanceof Map)) throw new Error("Missing body");
    raw.value[0].set(99n, 0n);
    expect(() => deriveStagedRecoveryProof({ cbor: CBOR.toCBORHex(raw.value), hash: f.derive().txHash, listing: f.listing, wallet, network: "mainnet" })).toThrow(/unsupported body/);
    const duplicateCbor = "a201000100";
    expect(() => verifyStagedWalletOutput(f.derive(), [duplicateCbor], "mainnet", wallet)).toThrow(/Duplicate/);
    const duplicateBytes = CBOR.toCBORHex(new Map<CBOR.CBOR, CBOR.CBOR>([[new Uint8Array([1]), 0n], [new Uint8Array([1]), 1n]]));
    expect(() => verifyStagedWalletOutput(f.derive(), [duplicateBytes], "mainnet", wallet)).toThrow(/Duplicate/);
  });
});

describe("relisting requires the exact live node and wallet output", () => {
  it("rejects missing/spent output and same NFT at a replacement outref", () => {
    const proof = fixture().derive(), original = row(proof);
    expect(() => assertStagedRecoveryOutput(proof, [], "mainnet", wallet)).toThrow(/missing, spent/);
    for (const patch of [{ txHash: "ee".repeat(32) }, { index: 0 }]) expect(() => assertStagedRecoveryOutput(proof, [{ ...original, ...patch }], "mainnet", wallet)).toThrow(/differs/);
    expect(() => assertStagedRecoveryOutput(proof, [original, { ...original, index: 2 }], "mainnet", wallet)).toThrow(/ambiguous/);
    expect(() => assertStagedRecoveryOutput(proof, [original, original], "mainnet", wallet)).toThrow(/duplicate references/);
    expect(() => verifyStagedWalletOutput(proof, [walletCbor(proof, {}, { ...proof.returnedUtxo, index: 2 })], "mainnet", wallet)).toThrow(/differs/);
  });
  it("rejects any full Value, exact address, datum or reference script substitution", () => {
    const proof = fixture().derive(), original = row(proof);
    for (const patch of [{ address: enterprise }, { address: otherAddress }, { lovelace: "3000001" }, { assets: [{ unit, quantity: "1" }] }, { assets: [...original.assets, { unit: "dd".repeat(28), quantity: "1" }] }, { datumType: "inline" as const, datum: "00" }, { datumHash: "aa".repeat(32) }, { referenceScript: { language: "PlutusV2" as const, cbor: tokenRiot.programs.market.cbor } }]) expect(() => assertStagedRecoveryOutput(proof, [{ ...original, ...patch }], "mainnet", wallet)).toThrow(/differs/);
    expect(() => verifyStagedWalletOutput(proof, [walletCbor(proof, { datumOption: new InlineDatum.InlineDatum({ data: 0n }) })], "mainnet", wallet)).toThrow(/differs/);
    expect(() => verifyStagedWalletOutput(proof, [walletCbor(proof, { scriptRef: new ScriptRef.ScriptRef({ bytes: Script.toCBOR(new PlutusV2.PlutusV2({ bytes: hexToBytes(tokenRiot.programs.market.cbor) })) }) })], "mainnet", wallet)).toThrow(/differs/);
    expect(() => verifyStagedWalletOutput(proof, [walletCbor(proof, { assets: Assets.fromHexStrings(unit.slice(0, 56), unit.slice(56), 1n, 3_000_000n) })], "mainnet", wallet)).toThrow(/differs/);
  });
  it("requires the current payment owner, rather than a shared stake credential or wrong network", () => {
    const proof = fixture().derive();
    expect(() => assertStagedRecoveryOutput(proof, [row(proof)], "mainnet", { changeAddress: otherAddress, addresses: [] })).toThrow(/control/);
    expect(() => assertStagedRecoveryOutput(proof, [row(proof)], "preview", wallet)).toThrow(/network/);
    expect(() => assertStagedRecoveryOutput(proof, [row(proof)], "mainnet", { changeAddress: enterprise, addresses: [] })).not.toThrow();
  });
  it("rejects malformed persisted identity and value before querying or decoding holdings", () => {
    const proof = fixture().derive();
    for (const patch of [{ txHash: "00" }, { returnedUtxo: { txHash: "ee".repeat(32), index: 1 } }, { sourceUtxo: { txHash: proof.txHash, index: 0 } }, { returnedUtxo: { ...proof.returnedUtxo, index: -1 } }, { lovelace: "03000000" }, { lovelace: "18446744073709551616" }, { unit: "aa" }, { assets: [{ unit, quantity: "2" }] }, { assets: [...proof.assets, proof.assets[0]!] }]) expect(() => assertStagedRecoveryOutput({ ...proof, ...patch }, [row(proof)], "mainnet", wallet)).toThrow();
    expect(() => verifyStagedWalletOutput(proof, Array(5001).fill("80"), "mainnet", wallet)).toThrow(/limits/);
    expect(() => verifyStagedWalletOutput(proof, ["ff".repeat(32769)], "mainnet", wallet)).toThrow(/oversized/);
    expect(() => verifyStagedWalletOutput(proof, ["80"], "mainnet", wallet)).toThrow(/pair/);
    expect(() => assertStagedRecoveryOutput(proof, [{ ...row(proof), assets: [{ unit, quantity: "01" }] }], "mainnet", wallet)).toThrow(/asset/);
  });
});


describe("staged recovery reads bounded eight-byte datum headers", () => {
  it.each(["5b000000000000000100", "9b000000000000000100", "bb00000000000000010001", "5f5b000000000000000100ff", "d8799b0000000000000000"])("derives from the original transaction while decoding %s semantically", datum => {
    const f = fixture(), cbor = replaceTransactionWitness(Transaction.toCBORHex(f.tx), 4n, "d901029b0000000000000001" + datum);
    const hash = bytesToHex(blake2b(transactionBodyBytes(cbor), { dkLen: 32 }));
    expect(deriveStagedRecoveryProof({ cbor, hash, listing: f.listing, wallet, network: "mainnet" })).toEqual(f.derive());
  });
  it("reads an eight-byte wallet UTxO array header without changing its source proof", () => {
    const proof = fixture().derive(), original = walletCbor(proof), { root } = readCborSlices(original);
    const raw = "9b0000000000000002" + original.slice(root.headerEnd * 2);
    expect(() => verifyStagedWalletOutput(proof, [raw], "mainnet", wallet)).not.toThrow();
  });
  it.each(["bb00000000000000020001180002", "a25b00000000000000010001410002", "5bffffffffffffffff"])("rejects malformed/duplicate datum before deriving recovery", datum => {
    const f = fixture();
    const base = Transaction.toCBORHex(f.tx), wire = "d9010281" + datum;
    if (datum.endsWith("ffffffffffffffff")) {
      expect(() => replaceTransactionWitness(base, 4n, wire)).toThrow();
      return;
    }
    const cbor = replaceTransactionWitness(base, 4n, wire), hash = bytesToHex(blake2b(transactionBodyBytes(cbor), { dkLen: 32 }));
    expect(() => deriveStagedRecoveryProof({ cbor, hash, listing: f.listing, wallet, network: "mainnet" })).toThrow(/Duplicate|duplicate/);
  });
});
