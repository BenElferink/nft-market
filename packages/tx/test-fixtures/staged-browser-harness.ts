import { mkdtemp, readFile, rename, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { Address, Assets, CBOR, Data, Script, ScriptRef, Time, Transaction, TransactionHash, TransactionInput, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { expect } from "vitest";
import { buildUnsignedTx } from "../src/build-tx.ts";
import { listIntent } from "../src/intents.ts";
import { registryDatum, parseAskDatum } from "../src/plutus-data.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "../src/public-provider.ts";
import { paymentKeyHashHex, stakeKeyHex } from "../src/scripts.ts";
import { assertStagedRecoveryOutput, deriveStagedRecoveryProof, verifyStagedWalletOutput } from "../src/staged-recovery.ts";
import type { createForeignGoHarness } from "./foreign-browser-harness.ts";

type Query = { addresses?: string[]; address?: string; unit?: string; refs?: Array<{ txHash: string; index: number }> };
type Wallet = { changeAddress: string; addresses: string[] };
const sameRef = (a: { txHash: string; index: number }, b: { txHash: string; index: number }) => a.txHash === b.txHash && a.index === b.index;

/** This is a real browser build with private deterministic ledger transport.
 * Recovery evaluation/signatures are established by the caller's existing
 * deployed-program harness. Node and CIP-30 rows come from that actual body,
 * and a held Go/SQL fixture issues the exact quote later consumed by submission. */
export async function assertStagedBrowserRelisting(input: {
  harness: ReturnType<typeof createForeignGoHarness>;
  recovery: { cbor: string; hash: string };
  listing: Listing;
  rows: PublicUTxO[];
  wallet: Wallet;
  release: ContractRelease;
  protocol: object;
  seed: string;
}) {
  const { harness, recovery, listing, release, protocol } = input;
  const proof = deriveStagedRecoveryProof({ ...recovery, listing, wallet: input.wallet, network: "mainnet" });
  const tx = Transaction.fromCBORHex(recovery.cbor);
  const consumed = tx.body.inputs.map(ref => ({ txHash: TransactionHash.toHex(ref.transactionId), index: Number(ref.index) }));
  const wallet = input.wallet;
  if (listing.marketProfile === "tokenriot-market") {
    expect(wallet.addresses).not.toContain(proof.address);
    expect(paymentKeyHashHex(proof.address)).toBe(paymentKeyHashHex(wallet.changeAddress));
  }
  const outputs: PublicUTxO[] = tx.body.outputs.map((output, index) => ({
    txHash: recovery.hash, index, address: Address.toBech32(output.address), lovelace: Assets.lovelaceOf(output.assets).toString(),
    assets: Assets.getUnits(output.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(output.assets, unit).toString() })),
  }));
  const returned = outputs.find(row => sameRef(row, proof.returnedUtxo))!;
  const rows = [...input.rows.filter(row => !consumed.some(ref => sameRef(row, ref))), ...outputs];
  const registry: PublicUTxO = { txHash: "f1".repeat(32), index: 0, address: release.scripts.registry.address, lovelace: "3000000", assets: [{ unit: release.scripts.registry.hash + proof.unit.slice(0, 56), quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: proof.unit.slice(0, 56), ownerVkh: paymentKeyHashHex(wallet.changeAddress), ownerStake: stakeKeyHex(wallet.changeAddress), royaltyBps: 500n, metadataHash: "99".repeat(32) })) };
  rows.push(registry);
  // CIP-30 can report an owned output at a prior full address that shares a
  // declared payment key. Keep that original address out of the declared set
  // so Token Riot's stake-66 refund proves the constrained builder key boundary.
  const walletRows = rows.filter(row => row.address === proof.address || wallet.addresses.includes(row.address));
  const walletCbor = walletRows.map(row => {
    const utxo = decodeUTxO(row), output = new TxOut.TransactionOutput({ address: utxo.address, assets: utxo.assets, datumOption: utxo.datumOption, ...(utxo.scriptRef ? { scriptRef: new ScriptRef.ScriptRef({ bytes: Script.toCBOR(utxo.scriptRef) }) } : {}) });
    return CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({ transactionId: utxo.transactionId, index: utxo.index }))), CBOR.fromCBORHex(TxOut.toCBORHex(output))]);
  });
  assertStagedRecoveryOutput(proof, [returned], "mainnet", wallet);
  verifyStagedWalletOutput(proof, walletCbor, "mainnet", wallet);
  expect(() => assertStagedRecoveryOutput(proof, [], "mainnet", wallet)).toThrow(/missing, spent/);
  expect(() => assertStagedRecoveryOutput(proof, [{ ...returned, txHash: "96".repeat(32) }], "mainnet", wallet)).toThrow(/differs/);
  expect(() => verifyStagedWalletOutput(proof, [], "mainnet", wallet)).toThrow(/missing, spent/);

  const directory = await mkdtemp(path.join(tmpdir(), "aggro-staged-browser-"));
  const preparedPath = path.join(directory, "prepared.json"), submissionPath = path.join(directory, "submission.json");
  const draft = listIntent([{ name: listing.name, unit: proof.unit, quantity: "1", priceLovelace: "100000000", chain: "cardano", sourceUtxo: proof.returnedUtxo }]);
  let finished: { output?: string; error?: unknown } | undefined;
  let submitted = false;
  const running = harness.run({ release, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(input.seed, "hex").toString("base64"), rows, request: { intent: draft, wallet }, preparedPath, submissionPath }, "TestBrowserStagedListingFixture").then(output => finished = { output }, error => finished = { error });
  async function send(value: object) {
    await writeFile(submissionPath + ".tmp", JSON.stringify(value), { mode: 0o600 });
    await rename(submissionPath + ".tmp", submissionPath);
    submitted = true;
  }
  try {
    const deadline = performance.now() + 60_000;
    let prepared: TxIntent | undefined;
    while (!prepared) {
      if (finished) throw finished.error ?? new Error("Private staged fixture exited before the browser built its listing.");
      try { prepared = JSON.parse(await readFile(preparedPath, "utf8")) as TxIntent; }
      catch (error) {
        if (!(error instanceof SyntaxError) && !(error && typeof error === "object" && "code" in error && error.code === "ENOENT")) throw error;
      }
      if (performance.now() >= deadline) throw new Error("Staged listing did not receive its reviewed terms within 60 seconds.");
      if (!prepared) await delay(25);
    }
    expect(prepared.build).toMatchObject({ action: "list", items: [{ sourceUtxo: proof.returnedUtxo, maxRoyaltyBps: "500" }] });
    expect(prepared.feeQuote).toMatchObject({ action: "list", assetCount: 1, network: "mainnet", serviceLovelace: "5000000" });
    const api = {
      protocol: async () => protocol,
      chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
      utxos: async ({ body }: { body: Query }) => rows.filter(row => body.addresses ? body.addresses.includes(row.address) : body.address ? row.address === body.address : body.unit ? row.assets.some(asset => asset.unit === body.unit) : body.refs?.some(ref => sameRef(row, ref))),
      evaluate: async () => [],
    };
    const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
    const build = () => buildUnsignedTx({ intent: prepared!, wallet, client, network: "mainnet" });
    const sourceIndex = rows.indexOf(returned);
    rows.splice(sourceIndex, 1);
    await expect(build()).rejects.toThrow(/gone|hold|wallet/);
    rows.splice(sourceIndex, 0, { ...returned, txHash: "96".repeat(32) });
    await expect(build()).rejects.toThrow(/gone|hold|wallet/);
    rows[sourceIndex] = returned;
    const originalDatum = registry.datum;
    registry.datum = Data.toCBORHex(registryDatum({ policyId: proof.unit.slice(0, 56), ownerVkh: paymentKeyHashHex(wallet.changeAddress), ownerStake: stakeKeyHex(wallet.changeAddress), royaltyBps: 600n, metadataHash: "99".repeat(32) }));
    await expect(build()).rejects.toThrow(/royalty registry changed/);
    registry.datum = originalDatum;
    const built = await build();
    const listed = Transaction.fromCBORHex(built.cbor);
    expect(built.hash).not.toBe(recovery.hash);
    expect(listed.body.inputs.some(ref => TransactionHash.toHex(ref.transactionId) === proof.returnedUtxo.txHash && Number(ref.index) === proof.returnedUtxo.index)).toBe(true);
    expect(listed.body.inputs.some(ref => TransactionHash.toHex(ref.transactionId) === listing.utxo.txHash && Number(ref.index) === listing.utxo.index)).toBe(false);
    const asks = listed.body.outputs.filter(output => Address.toBech32(output.address) === release.scripts.ask.address);
    expect(asks).toHaveLength(1);
    const ask = asks[0]!.datumOption?._tag === "InlineDatum" ? parseAskDatum(asks[0]!.datumOption.data) : null;
    expect(ask?.maxRoyaltyBps).toBe(500n);
    expect(ask?.stakeHex ?? null).toBe(stakeKeyHex(proof.address));
    expect(listed.witnessSet.plutusV1Scripts?.length ?? 0).toBe(0);
    expect(listed.witnessSet.plutusV2Scripts?.length ?? 0).toBe(0);
    await send({ request: { cbor: built.cbor, bodyHash: built.hash, intent: prepared, wallet, feeQuoteId: prepared.feeQuote!.id } });
    await running;
    if (finished?.error) throw finished.error;
    expect(finished?.output).toContain(`STAGED_LISTING_VALIDATED:${built.hash}`);
  } finally {
    if (!submitted) await send({ cancel: true });
    await running;
    await rm(directory, { recursive: true, force: true });
  }
}
