import { Address, Assets, Data, InlineDatum, KeyHash, Time, Transaction, TransactionBody, TransactionHash, TransactionInput, TransactionWitnessSet, TxOut, UTxO, ScriptHash, mainnet } from "@evolution-sdk/evolution";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SERVICE_ADDRESS } from "@aggro/types";
import type { Listing } from "@aggro/types";
import { buildUnsignedTx, finishTransaction, type BuildWallet } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import { buyIntent, updatePriceIntent, offerIntent, acceptOfferIntent, listIntent, unlistIntent } from "./intents.ts";
import { aggroScripts, addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { applyFeeQuote, type FeeQuote } from "./fees.ts";
import releases from "../test-fixtures/releases.json";
import { askDatum, bidDatum, registryDatum, parseAskDatum, PayRole } from "./plutus-data.ts";

const policy = "ab".repeat(28), name = "01", unit = `${policy}${name}`;
const seller = addressFromPaymentStake("11".repeat(28), "22".repeat(28), "mainnet");
const buyer = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet");
const owner = addressFromPaymentStake("55".repeat(28), "66".repeat(28), "mainnet");
const wallet: BuildWallet = { changeAddress: buyer, addresses: [buyer] };
const row: Listing = { id: "ask", chain: "cardano", venue: "aggro", utxo: { txHash: "01".repeat(32), index: 0 }, asset: { policyId: policy, assetName: name, unit, quantity: "1" }, name: "One", image: "", seller, priceLovelace: "100000000", collectionPolicyId: policy };

function utxo(hash: string, address: string, assets: Assets.Assets, datum?: Data.Data) {
  return new UTxO.UTxO({ transactionId: TransactionHash.fromHex(hash.repeat(32)), index: 0n, address: Address.fromBech32(address), assets, ...(datum ? { datumOption: new InlineDatum.InlineDatum({ data: datum }) } : {}) });
}

// Provider boundary fake. Outputs are serialized/decoded using the real SDK;
// validator execution has separate crafted Aiken-context regression coverage.
function fixture(price = 100_000_000n, bps = 500n) {
  const scripts = aggroScripts("mainnet");
  const ask = utxo("01", scripts.askAddress, Assets.fromHexStrings(policy, name, 1n, 2_000_000n), askDatum({ maxRoyaltyBps: 2500n, sellerVkh: paymentKeyHashHex(seller), policyId: policy, assetName: name, price, stakeHex: "22".repeat(28) }));
  const registryPolicy = scripts.registryAddress;
  const registryHash = Address.fromBech32(registryPolicy).paymentCredential;
  const hashHex = registryHash._tag === "ScriptHash" ? ScriptHash.toHex(registryHash) : "";
  const registry = utxo("02", scripts.registryAddress, Assets.fromHexStrings(hashHex, policy, 1n, 3_000_000n), registryDatum({ policyId: policy, ownerVkh: paymentKeyHashHex(owner), royaltyBps: bps, metadataHash: "99".repeat(32), ownerStake: "66".repeat(28), nextPolicy: null }));
  const cash = utxo("03", buyer, Assets.fromLovelace(500_000_000n));
  const refs = [ask, registry];
  let availableAfterBuild: UTxO.UTxO[] = [];
  const builders: Array<{ outputs: TxOut.TransactionOutput[] }> = [];
  const client = {
    getUtxos: vi.fn(async (address: Address.Address) => Address.toBech32(address) === scripts.registryAddress ? [registry] : [cash]),
    getUtxosByOutRef: vi.fn(async (inputs: TransactionInput.TransactionInput[]) => refs.filter((item) => inputs.some((ref) => TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(item.transactionId) && ref.index === item.index))),
    getUtxoByUnit: vi.fn(async () => ask),
    getProtocolParameters: vi.fn(async () => ({ coinsPerUtxoByte: 4310n })),
    newTx: () => {
      const outputs: TxOut.TransactionOutput[] = [], inputs: UTxO.UTxO[] = [], signers: KeyHash.KeyHash[] = [];
      let ttl: bigint | undefined, validityIntervalStart: bigint | undefined;
      const builder = {
        outputs,
        attachScript: () => builder, readFrom: () => builder,
        collectFrom: ({ inputs: added }: { inputs: UTxO.UTxO[] }) => { inputs.push(...added); return builder; },
        addSigner: ({ keyHash }: { keyHash: KeyHash.KeyHash }) => { signers.push(keyHash); return builder; },
        payToAddress: (params: { address: Address.Address; assets: Assets.Assets; datum?: InlineDatum.InlineDatum }) => { outputs.push(new TxOut.TransactionOutput({ address: params.address, assets: params.assets, datumOption: params.datum })); return builder; },
        setValidity: ({ from, to }: { from: bigint; to: bigint }) => { validityIntervalStart = Time.unixTimeToSlot(from, mainnet.slotConfig); ttl = Time.unixTimeToSlot(to, mainnet.slotConfig); return builder; },
        build: async ({ availableUtxos }: { availableUtxos: UTxO.UTxO[] }) => {
          availableAfterBuild = availableUtxos;
          return { toTransaction: async () => new Transaction.Transaction({ body: new TransactionBody.TransactionBody({ inputs: inputs.map((input) => new TransactionInput.TransactionInput({ transactionId: input.transactionId, index: input.index })), outputs, fee: 200_000n, ttl, validityIntervalStart, requiredSigners: signers.length ? signers as [KeyHash.KeyHash, ...KeyHash.KeyHash[]] : undefined }), witnessSet: new TransactionWitnessSet.TransactionWitnessSet({}), isValid: true, auxiliaryData: null }) };
        },
      };
      builders.push(builder);
      return builder;
    },
  };
  return { client: client as unknown as ChainClient, cash, ask, refs, builders, availableAfterBuild: () => availableAfterBuild };
}

function tagged(tx: Transaction.Transaction, role: number) {
  if (role === PayRole.Service) return tx.body.outputs.filter(output => { const data = output.datumOption?._tag === "InlineDatum" ? output.datumOption.data : null; return data instanceof Data.Constr && data.index === 2n && data.fields.length === 0; });
  return tx.body.outputs.filter((output) => { const data = output.datumOption?._tag === "InlineDatum" ? output.datumOption.data : null; return data instanceof Data.Constr && data.fields[1] instanceof Data.Constr && data.fields[1].index === BigInt(role); });
}

describe("finished market transaction settlement", () => {
  it("requires fee authorization for a zero-fee Aggro discount while allowing explicit service-free foreign policy", async () => {
    const f = fixture();
    await expect(finishTransaction(f.client, f.client.newTx(), { ...wallet, expectedServiceLovelace: 0n, operationServiceRequired: true }, [f.cash])).rejects.toThrow(/authorization key/);
    await expect(finishTransaction(f.client, f.client.newTx(), { ...wallet, expectedServiceLovelace: 0n, operationServiceRequired: false }, [f.cash])).resolves.toMatchObject({ cbor: expect.any(String) });
  });
  it("decodes a 500bps buy: seller receives 95 ADA plus its 2 ADA deposit, royalty receives 5 ADA at the stored base address", async () => {
    const f = fixture();
    const built = await buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent: buyIntent([row], { bps: 500n, address: owner }) });
    const tx = Transaction.fromCBORHex(built.cbor);
    expect(Assets.lovelaceOf(tagged(tx, PayRole.Seller)[0]!.assets)).toBe(97_000_000n);
    expect(Assets.lovelaceOf(tagged(tx, PayRole.Royalty)[0]!.assets)).toBe(5_000_000n);
    expect(Address.toBech32(tagged(tx, PayRole.Royalty)[0]!.address)).toBe(owner);
    expect(tagged(tx, PayRole.Service)).toHaveLength(1);
    expect(Assets.lovelaceOf(tagged(tx, PayRole.Nft)[0]!.assets)).toBe(2_000_000n);
    expect(buyIntent([row], { bps: 500n, address: owner }).payouts.reduce((sum, row) => sum + BigInt(row.lovelace), 0n)).toBe(107_000_000n);
    expect(tx.body.ttl).toBeDefined();
  }, 20_000);

  it("refuses a royalty below minimum instead of silently increasing it", async () => {
    const f = fixture(2_000_000n);
    await expect(buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent: buyIntent([{ ...row, priceLovelace: "2000000" }], { bps: 500n, address: owner }) })).rejects.toThrow(/below the minimum UTxO/);
  });

  it("refuses a bid below minimum instead of locking more than its datum", async () => {
    const f = fixture();
    await expect(buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent: offerIntent("1", { kind: "asset", policyId: policy, assetName: name }, { quantity: "1" }) })).rejects.toThrow(/below the minimum UTxO/);
  });

  it("rejects stale prices before returning unsigned CBOR", async () => {
    const f = fixture(120_000_000n);
    await expect(buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent: buyIntent([row], 500n, owner) })).rejects.toThrow("Listing price changed. Live price: 120000000 lovelace.");
  });

  it("refuses a partial wallet scan even when another address succeeds", async () => {
    const f = fixture();
    const get = vi.spyOn(f.client, "getUtxos");
    get.mockRejectedValueOnce(new Error("upstream"));
    await expect(buildUnsignedTx({ client: f.client, wallet: { ...wallet, addresses: [seller] }, network: "mainnet", intent: buyIntent([row], 500n, owner) })).rejects.toThrow(/every wallet address/);
  });

  it("creates a list with an explicit 5 ADA service output", async () => {
    const f = fixture();
    const nft = utxo("04", buyer, Assets.fromHexStrings(policy, name, 1n, 2_000_000n));
    vi.spyOn(f.client, "getUtxos").mockImplementation(async address => Address.toBech32(address as Address.Address)===aggroScripts("mainnet").registryAddress ? [f.refs[1]!] : [f.cash,nft]);
    const built = await buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent: listIntent([{ name: "One", unit, priceLovelace: "100000000", quantity: "1" }]) });
    const tx = Transaction.fromCBORHex(built.cbor);
    expect(tx.body.outputs.some((output) => Assets.lovelaceOf(output.assets) === 5_000_000n && output.address.paymentCredential._tag === "KeyHash" && KeyHash.toHex(output.address.paymentCredential) === paymentKeyHashHex(SERVICE_ADDRESS))).toBe(true);
  });

  it("consumes the exact freshly resolved recovered output with its reviewed royalty ceiling", async () => {
    const f = fixture();
    const earlier = utxo("04", buyer, Assets.fromHexStrings(policy, name, 1n, 2_000_000n));
    const recovered = utxo("05", buyer, Assets.fromHexStrings(policy, name, 1n, 4_000_000n));
    f.refs.push(recovered);
    vi.spyOn(f.client, "getUtxos").mockImplementation(async address => Address.toBech32(address as Address.Address) === aggroScripts("mainnet").registryAddress ? [f.refs[1]!] : [f.cash, earlier, recovered]);
    const sourceUtxo = { txHash: "05".repeat(32), index: 0 };
    const intent = listIntent([{ name: "Recovered", unit, quantity: "1", priceLovelace: "100000000", sourceUtxo, maxRoyaltyBps: "500" }]);
    expect(intent.build).toMatchObject({ action: "list", items: [{ sourceUtxo, maxRoyaltyBps: "500" }] });
    const tx = Transaction.fromCBORHex((await buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent })).cbor);
    expect(tx.body.inputs.map(input => TransactionHash.toHex(input.transactionId))).toContain(sourceUtxo.txHash);
    expect(tx.body.inputs.map(input => TransactionHash.toHex(input.transactionId))).not.toContain("04".repeat(32));
    const output = tx.body.outputs.find(output => Address.toBech32(output.address) === aggroScripts("mainnet").askAddress)!;
    expect(output.datumOption?._tag === "InlineDatum" ? parseAskDatum(output.datumOption.data)?.maxRoyaltyBps : null).toBe(500n);
  });

  it("lists a recovered full-address alias using its controlled payment key and retains the source stake credential", async () => {
    const f = fixture();
    const refundAddress = addressFromPaymentStake(paymentKeyHashHex(buyer), "66".repeat(28), "mainnet");
    const recovered = utxo("05", refundAddress, Assets.fromHexStrings(policy, name, 1n, 4_000_000n));
    f.refs.push(recovered);
    vi.spyOn(f.client, "getUtxos").mockImplementation(async address => Address.toBech32(address as Address.Address) === aggroScripts("mainnet").registryAddress ? [f.refs[1]!] : [f.cash]);
    const intent = listIntent([{ name: "Recovered alias", unit, quantity: "1", priceLovelace: "100000000", sourceUtxo: { txHash: "05".repeat(32), index: 0 }, maxRoyaltyBps: "500" }]);
    const tx = Transaction.fromCBORHex((await buildUnsignedTx({ client: f.client, wallet: { changeAddress: buyer, addresses: [buyer] }, network: "mainnet", intent })).cbor);
    expect(tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === "05".repeat(32))).toBe(true);
    const output = tx.body.outputs.find(output => Address.toBech32(output.address) === aggroScripts("mainnet").askAddress)!;
    const ask = output.datumOption?._tag === "InlineDatum" ? parseAskDatum(output.datumOption.data) : null;
    expect(ask?.sellerVkh).toBe(paymentKeyHashHex(buyer));
    expect(ask?.stakeHex).toBe("66".repeat(28));
  });

  it("rejects a recovered output with another payment key even when its stake credential matches the wallet", async () => {
    const f = fixture();
    const recovered = utxo("05", addressFromPaymentStake(paymentKeyHashHex(seller), "44".repeat(28), "mainnet"), Assets.fromHexStrings(policy, name, 1n, 4_000_000n));
    f.refs.push(recovered);
    vi.spyOn(f.client, "getUtxos").mockImplementation(async address => Address.toBech32(address as Address.Address) === aggroScripts("mainnet").registryAddress ? [f.refs[1]!] : [f.cash]);
    const intent = listIntent([{ name: "Uncontrolled alias", unit, quantity: "1", priceLovelace: "100000000", sourceUtxo: { txHash: "05".repeat(32), index: 0 }, maxRoyaltyBps: "500" }]);
    await expect(buildUnsignedTx({ client: f.client, wallet: { changeAddress: buyer, addresses: [buyer] }, network: "mainnet", intent })).rejects.toThrow(/no longer an ordinary NFT output in this wallet/);
  });

  it.each(["missing source", "missing ceiling", "stale ceiling", "source datum", "source owner", "batch", "stale registry", "changed node registry"])("rejects an exact-source listing with %s before returning a transaction", async problem => {
    const f = fixture();
    let recovered = utxo("05", buyer, Assets.fromHexStrings(policy, name, 1n, 4_000_000n));
    if (problem === "source datum") recovered = utxo("05", buyer, recovered.assets, new Data.Constr({ index: 0n, fields: [] }));
    if (problem === "source owner") recovered = utxo("05", seller, recovered.assets);
    if (problem !== "missing source") f.refs.push(recovered);
    vi.spyOn(f.client, "getUtxos").mockImplementation(async address => Address.toBech32(address as Address.Address) === aggroScripts("mainnet").registryAddress ? [f.refs[1]!] : [f.cash, utxo("04", buyer, recovered.assets)]);
    const item = { name: "Recovered", unit, quantity: "1", priceLovelace: "100000000", sourceUtxo: { txHash: "05".repeat(32), index: 0 }, ...(problem === "missing ceiling" ? {} : { maxRoyaltyBps: problem === "stale ceiling" ? "400" : "500" }) };
    const intent = listIntent(problem === "batch" ? [item, { ...item, sourceUtxo: undefined, maxRoyaltyBps: undefined, unit: policy + "02" }] : [item]);
    if (problem === "stale registry") vi.spyOn(f.client, "getUtxosByOutRef").mockImplementation(async refs => refs.some(input => TransactionHash.toHex(input.transactionId) === "02".repeat(32)) ? [] : [recovered]);
    if (problem === "changed node registry") {
      const changedRegistry = new UTxO.UTxO({ ...f.refs[1]!, datumOption: new InlineDatum.InlineDatum({ data: registryDatum({ policyId: policy, ownerVkh: paymentKeyHashHex(owner), royaltyBps: 600n, metadataHash: "99".repeat(32), ownerStake: "66".repeat(28), nextPolicy: null }) }) });
      vi.spyOn(f.client, "getUtxosByOutRef").mockImplementation(async refs => refs.some(input => TransactionHash.toHex(input.transactionId) === "02".repeat(32)) ? [changedRegistry] : [recovered]);
    }
    await expect(buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent })).rejects.toThrow(/gone|royalty|recovered|separate transaction/);
  });

  it("decodes a collection accept and excludes sibling NFTs from balancing", async () => {
    const f = fixture();
    const nft = utxo("04", buyer, Assets.fromHexStrings(policy, name, 1n, 2_000_000n));
    const sibling = utxo("05", buyer, Assets.fromHexStrings(policy, "02", 1n, 20_000_000n));
    const bid = utxo("06", aggroScripts("mainnet").bidAddress, Assets.fromLovelace(70_000_000n), bidDatum({ offerorVkh: paymentKeyHashHex(seller), amount: 70_000_000n, stakeHex: "22".repeat(28), kind: "collection", policyId: policy }));
    f.refs.push(bid);
    vi.spyOn(f.client, "getUtxos").mockImplementation(async (address) => Address.toBech32(address as Address.Address) === aggroScripts("mainnet").registryAddress ? [f.refs[1]!] : [f.cash, nft, sibling]);
    const offer = { id: "bid", chain: "cardano" as const, venue: "aggro" as const, utxo: { txHash: "06".repeat(32), index: 0 }, kind: "collection" as const, policyId: policy, amountLovelace: "70000000", offeror: seller };
    const built = await buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent: acceptOfferIntent(offer, { assetUnit: unit, sellerAddress: buyer, royalty: { bps: 500n, address: owner } }) });
    const tx = Transaction.fromCBORHex(built.cbor);
    expect(Assets.lovelaceOf(tagged(tx, PayRole.Owner)[0]!.assets)).toBe(66_500_000n);
    expect(Assets.lovelaceOf(tagged(tx, PayRole.Royalty)[0]!.assets)).toBe(3_500_000n);
    expect(f.availableAfterBuild()).not.toContain(sibling);
  });

  it("refuses accepting from a UTxO containing a second same-policy asset", async () => {
    const f = fixture();
    const mixed = utxo("04", buyer, Assets.merge(Assets.fromHexStrings(policy, name, 1n, 2_000_000n), Assets.fromHexStrings(policy, "02", 2n, 0n)));
    const bid = utxo("06", aggroScripts("mainnet").bidAddress, Assets.fromLovelace(70_000_000n), bidDatum({ offerorVkh: paymentKeyHashHex(seller), amount: 70_000_000n, stakeHex: "22".repeat(28), kind: "asset", policyId: policy, assetName: name }));
    f.refs.push(bid);
    vi.spyOn(f.client, "getUtxos").mockImplementation(async (address) => Address.toBech32(address as Address.Address) === aggroScripts("mainnet").registryAddress ? [f.refs[1]!] : [f.cash, mixed]);
    const offer = { id: "bid", chain: "cardano" as const, venue: "aggro" as const, utxo: { txHash: "06".repeat(32), index: 0 }, kind: "asset" as const, policyId: policy, assetName: name, amountLovelace: "70000000", offeror: seller };
    await expect(buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent: acceptOfferIntent(offer, { sellerAddress: buyer, royalty: { bps: 500n, address: owner } }) })).rejects.toThrow(/exactly one/);
  });

  it("cancels a burned Ask and returns its complete ADA value without inventing an NFT", async () => {
    const f = fixture();
    f.refs[0] = new UTxO.UTxO({ ...f.ask, assets: Assets.fromLovelace(2_000_000n) });
    const intent = unlistIntent([{ ...row, asset: { ...row.asset, quantity: "0" } }]);
    const tx = Transaction.fromCBORHex((await buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent })).cbor);
    const returned = tx.body.outputs.find((output) => Address.toBech32(output.address) === buyer)!;
    expect(Assets.lovelaceOf(returned.assets)).toBe(2_000_000n);
    expect(Assets.getUnits(returned.assets)).toEqual(["lovelace"]);
  });
});

it("rejects price updates whose live royalty cannot meet the settlement minimum",async()=>{
 const f=fixture(100000000n,500n);
 await expect(buildUnsignedTx({client:f.client,wallet,network:"mainnet",intent:updatePriceIntent(row,"1000000")})).rejects.toThrow(/minimum UTxO/);
});


it("uses a bound loyalty quote and limits the finished transaction TTL", async () => {
  const f = fixture();
  const expiresAt = new Date(Date.now() + 30_000).toISOString();
  const quote: FeeQuote = { id: "quoted", programId: "program", network: "mainnet", releaseId: releases.mainnet.id, changeAddress: buyer, action: "buy", assetCount: 1, confirmedCount: 300, tier: 3, serviceLovelace: "2000000", expiresAt, expiresAtSlot: Time.unixTimeToSlot(BigInt(Date.parse(expiresAt)), mainnet.slotConfig).toString(), identityVerified: true };
  const intent = applyFeeQuote(buyIntent([row], { bps: 500n, address: owner }), quote);
  const tx = Transaction.fromCBORHex((await buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent })).cbor);
  expect(tagged(tx, PayRole.Service)).toHaveLength(1);
  expect(Assets.lovelaceOf(tagged(tx, PayRole.Service)[0]!.assets)).toBe(2_000_000n);
  expect(tx.body.ttl).toBeLessThanOrEqual(BigInt(quote.expiresAtSlot));
  await expect(buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent: { ...intent, feeQuote: { ...quote, action: "list" } } })).rejects.toThrow(/action differs/);
});

describe("quote wall and ledger-slot validity construction", () => {
  beforeEach(() => { vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-23T02:03:04.875Z")); });
  afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers(); });
  function quote(patch: Partial<FeeQuote> = {}): FeeQuote {
    const providerTip = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig) - 1n;
    return { id: "older-tip-quote", programId: "program", network: "mainnet", releaseId: releases.mainnet.id, changeAddress: buyer, action: "buy", assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: "5000000", expiresAt: new Date(Date.now() + 300_000).toISOString(), expiresAtSlot: (providerTip + 300n).toString(), identityVerified: false, ...patch };
  }
  it("builds a valid quoted transaction when a one-second older chain tip gives the earlier expiry slot", async () => {
    const f = fixture(), bound = quote();
    const intent = applyFeeQuote(buyIntent([row], { bps: 500n, address: owner }), bound);
    const tx = Transaction.fromCBORHex((await buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent })).cbor);
    expect(tx.body.ttl).toBe(BigInt(bound.expiresAtSlot));
    expect(Time.slotToUnixTime(tx.body.ttl!, mainnet.slotConfig)).toBeLessThan(BigInt(Date.parse(bound.expiresAt)));
  });
  it("keeps a shorter wall expiry when the slot quote remains valid longer", async () => {
    const f = fixture(), bound = quote({ expiresAt: new Date(Date.now() + 25_250).toISOString() });
    const intent = applyFeeQuote(buyIntent([row], { bps: 500n, address: owner }), bound);
    const tx = Transaction.fromCBORHex((await buildUnsignedTx({ client: f.client, wallet, network: "mainnet", intent })).cbor);
    expect(tx.body.ttl).toBe(Time.unixTimeToSlot(BigInt(Date.parse(bound.expiresAt)), mainnet.slotConfig));
  });
  it("fails before finalization when the quote's slot has expired or its network differs", async () => {
    for (const bound of [quote({ expiresAtSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString() }), quote({ network: "preview" }), quote({ network: "unknown" })]) {
      const f = fixture();
      await expect(finishTransaction(f.client, f.client.newTx(), { ...wallet, feeQuote: bound }, [f.cash])).rejects.toThrow(/expired|network/);
      expect(f.client.getProtocolParameters).not.toHaveBeenCalled();
    }
  });
  it("retains an exact compatible protocol interval and rejects one exceeding the quote instead of changing it", async () => {
    const f = fixture(), bound = quote(), now = BigInt(Date.now());
    const deadline = Time.slotToUnixTime(BigInt(bound.expiresAtSlot), mainnet.slotConfig);
    const validity = { from: now / 1000n * 1000n, until: deadline - 10_000n };
    const tx = Transaction.fromCBORHex((await finishTransaction(f.client, f.client.newTx(), { ...wallet, feeQuote: bound, operationValidity: validity }, [f.cash])).cbor);
    expect(Time.slotToUnixTime(tx.body.validityIntervalStart!, mainnet.slotConfig)).toBe(validity.from);
    expect(Time.slotToUnixTime(tx.body.ttl!, mainnet.slotConfig)).toBe(validity.until);
    const incompatible = { ...validity, until: deadline + 1000n }, checked = { ...incompatible }, other = fixture();
    await expect(finishTransaction(other.client, other.client.newTx(), { ...wallet, feeQuote: bound, operationValidity: incompatible }, [other.cash])).rejects.toThrow(/incompatible.*expiry/);
    expect(incompatible).toEqual(checked);
    expect(other.client.getProtocolParameters).not.toHaveBeenCalled();
  });
  it("keeps the finished-body expiry-slot guard even if a builder changes the requested validity", async () => {
    const f = fixture(), bound = quote(), builder = f.client.newTx(), setValidity = builder.setValidity.bind(builder);
    vi.spyOn(builder, "setValidity").mockImplementation(input => setValidity({ ...input, to: Time.slotToUnixTime(BigInt(bound.expiresAtSlot) + 1n, mainnet.slotConfig) }));
    await expect(finishTransaction(f.client, builder, { ...wallet, feeQuote: bound }, [f.cash])).rejects.toThrow(/exceeds the fee quote expiry slot/);
  });
});
