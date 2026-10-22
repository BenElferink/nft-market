import { CBOR, Data, DatumHash, PlutusV1, ScriptHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import programs from "../test-fixtures/cnft-protocol-programs.json";
import { CNFT_ACTIVITY_NAME, CNFT_ACTIVITY_POLICY, CNFT_BID_POLICY, CNFT_EXCHANGER_CONFIG, CNFT_HASHES, CNFT_INCOMPATIBLE_ACTIVITY_POLICY, cnftValueData, parseCnftDirectDatum, parseCnftValue, planCnftDirectSpend, planCnftEscrowCancel, planCnftExchange, type CnftProfile, type CnftSource, type CnftValue } from "./cnft-protocol.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
const owner = "11".repeat(28), buyer = "22".repeat(28), royalty = "33".repeat(28), fee = "44".repeat(28), boostPolicy = "55".repeat(28), incidental = "66".repeat(28) + "61", nft = "aa".repeat(28) + "41";
const c = (index: number, fields: Data.Data[] = []) => new Data.Constr({ index: BigInt(index), fields });
const b = (s: string) => s ? hexToBytes(s) : new Uint8Array(), v = (lovelace: bigint, assets: CnftValue["assets"] = []): CnftValue => ({ lovelace, assets });
const address = (key: string) => addressFromPaymentStake(key, null, "mainnet");
function source(profile: CnftProfile, datum: Data.Data, lovelace = 2_000_000n, assets = [{ unit: nft, quantity: "1" }]): CnftSource {
  return { profile, sourceAddress: scriptAddressFromHash(ScriptHash.fromHex(CNFT_HASHES[profile]), "mainnet"), datumType: "hash", datumCbor: Data.toCBORHex(datum), datumHash: DatumHash.toHex(Data.toDatumHash(datum)), inputLovelace: lovelace, inputAssets: assets, network: "mainnet" };
}
function direct(payouts: Data.Data[] = [c(0, [b(owner), cnftValueData(v(100_000_000n))])], close: Data.Data = c(1), activity = CNFT_ACTIVITY_POLICY): Data.Constr {
  return c(0, [b(owner), payouts, close, b(CNFT_ACTIVITY_NAME), b(activity), b("434e4654"), b(boostPolicy), b(fee)]);
}
function escrow(k = owner, policy = CNFT_BID_POLICY) { return c(0, [b(k), c(0, [100_000_000n, cnftValueData(v(0n, [{ unit: nft, quantity: "1" }])), 10n, 20n]), b(CNFT_HASHES["cnft-v3-direct"]), b(policy)]); }
function counter(policy = CNFT_ACTIVITY_POLICY, count = 10n) { return c(1, [c(0, [count, b(policy), b(CNFT_ACTIVITY_NAME)])]); }
function exchangeEscrow(k: string) { return c(0, [c(0, [b(k)])]); }
function aggregate(values: CnftValue[]): Map<string, bigint> { const out = new Map<string, bigint>(); for (const value of values) { out.set("", (out.get("") ?? 0n) + value.lovelace); for (const a of value.assets) out.set(a.unit, (out.get(a.unit) ?? 0n) + BigInt(a.quantity)); } return out; }

describe("exact CNFT protocol plans", () => {
  it("pins every deployed and authenticated auxiliary program independently", () => {
    for (const p of Object.values(programs.programs)) {
      expect(ScriptHash.toHex(ScriptHash.fromScript(new PlutusV1.PlutusV1({ bytes: b(p.cbor) })))).toBe(p.hash);
      if ("publishedEnvelopeCbor" in p) expect(bytesToHex(CBOR.fromCBORHex(p.publishedEnvelopeCbor) as Uint8Array)).toBe(p.cbor);
    }
  });
  it("partitions all ask source Value, forwards boost and authenticates the exact Activity mint", () => {
    const boost = boostPolicy + "434e4654", s = source("cnft-v3-direct", direct(), 3_000_000n, [{ unit: nft, quantity: "1" }, { unit: boost, quantity: "7" }, { unit: incidental, quantity: "2" }]);
    const p = planCnftDirectSpend({ source: s, actorAddress: address(buyer), action: "buy", selectedUnit: nft });
    expect(p).toMatchObject({ requiredSigner: buyer, requiresSingleSigner: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true });
    expect(p.redeemer.index).toBe(1n);
    expect(p.outputs.find(o => o.address === address(buyer))!.value.assets).toEqual([{ unit: nft, quantity: "1" }]);
    expect(p.outputs.find(o => o.address === address(owner))!.value).toEqual(v(103_000_000n, [{ unit: incidental, quantity: "2" }]));
    expect(p.outputs.find(o => o.address === address(fee))!.value.assets).toEqual([{ unit: boost, quantity: "7" }]);
    expect(aggregate(p.sourceTransfers.map(x => x.value))).toEqual(aggregate([p.sourceValue]));
    expect(p.externalFunding).toEqual(v(104_000_000n));
    expect(p.mint).toHaveLength(1); expect(p.mint[0]).toMatchObject({ policy: CNFT_ACTIVITY_POLICY, name: CNFT_ACTIVITY_NAME, quantity: 10n, redeemer: c(0), language: "PlutusV1" });
    expect(ScriptHash.toHex(ScriptHash.fromScript(new PlutusV1.PlutusV1({ bytes: b(p.mint[0]!.cbor) })))).toBe(CNFT_ACTIVITY_POLICY);
    const extras = p.outputs.filter(o => o.datumCbor); expect(extras).toHaveLength(2);
    for (const o of extras) expect(bytesToHex(blake2b(hexToBytes(o.datumCbor!), {dkLen:32}))).toBe(o.datumHash);
    expect(extras.map(o => (Data.fromCBORHex(o.datumCbor!) as Data.Constr).index)).toEqual([0n, 0n]);
  });
  it("fills an existing exact NFT offer and preserves aliases by adding their Values", () => {
    const d = direct([c(0, [b(owner), cnftValueData(v(0n, [{ unit: nft, quantity: "1" }]))]), c(0, [b(fee), cnftValueData(v(1_000_000n))]), c(0, [b(fee), cnftValueData(v(1_000_000n))])]);
    const p = planCnftDirectSpend({ source: source("cnft-v3-direct", d, 100_000_000n, [{ unit: incidental, quantity: "3" }]), actorAddress: address(buyer), action: "accept", selectedUnit: nft });
    expect(p.outputs.find(o => o.address === address(buyer))!.value).toEqual(v(98_000_000n, [{ unit: incidental, quantity: "3" }]));
    expect(p.outputs.find(o => o.address === address(owner))!.value.assets).toEqual([{ unit: nft, quantity: "1" }]);
    expect(p.outputs.find(o => o.address === address(fee))!.value.lovelace).toBe(2_000_000n);
    expect(p.externalFunding).toEqual(v(4_000_000n, [{ unit: nft, quantity: "1" }])); expect(p.mint[0]!.quantity).toBe(2n);
    expect(() => planCnftDirectSpend({ source: source("cnft-v3-direct", d, 1_000_000n, []), actorAddress: address(buyer), action: "accept", selectedUnit: nft })).toThrow(/negative/);
  });
  it("enforces immutable policy pairs, byte authentication, actor authority, expiry and full recovery", () => {
    const close = c(0, [c(0, [c(0, [1_000n]), c(0, [b(royalty)]), cnftValueData(v(1_000_000n, [{ unit: nft, quantity: "1" }]))])]), d = direct(undefined, close), s = source("cnft-v3-direct", d);
    expect(planCnftDirectSpend({ source: s, actorAddress: address(buyer), action: "buy", selectedUnit: nft, validFromMs: 100n, validToMs: 1_000n }).validToMs).toBe(1_000n);
    expect(() => planCnftDirectSpend({ source: s, actorAddress: address(buyer), action: "buy", selectedUnit: nft, validToMs: 1_001n })).toThrow(/expiry/);
    expect(() => planCnftDirectSpend({ source: s, actorAddress: address(owner), action: "close", validFromMs: 1_000n })).toThrow(/expired/);
    expect(planCnftDirectSpend({ source: s, actorAddress: address(buyer), action: "close", validFromMs: 1_001n }).outputs).toHaveLength(1);
    expect(planCnftDirectSpend({ source: s, actorAddress: address(royalty), action: "emergency-close" }).redeemer.index).toBe(3n);
    expect(() => planCnftDirectSpend({ source: s, actorAddress: address(buyer), action: "cancel" })).toThrow(/authority/);
    expect(planCnftDirectSpend({ source: s, actorAddress: address(owner), action: "cancel" }).outputs[0]!.value).toEqual(v(2_000_000n, [{ unit: nft, quantity: "1" }]));
    for (const changed of [{ ...s, datumHash: "00".repeat(32) }, { ...s, network: "preprod" as const }, { ...s, datumType: "inline" as "hash" }]) expect(() => planCnftDirectSpend({ source: changed, actorAddress: address(buyer), action: "buy", selectedUnit: nft })).toThrow();
    expect(() => planCnftDirectSpend({ source: source("cnft-v3-direct", direct(undefined, c(1), CNFT_INCOMPATIBLE_ACTIVITY_POLICY)), actorAddress: address(buyer), action: "buy", selectedUnit: nft })).toThrow(/Activity policy/);
  });
  it("burns only an authenticated existing Escrow bid witness and refunds every other unit", () => {
    const witness = CNFT_BID_POLICY + CNFT_HASHES["cnft-v3-escrow"], s = source("cnft-v3-escrow", escrow(), 100_000_000n, [{ unit: witness, quantity: "1" }, { unit: incidental, quantity: "3" }]), p = planCnftEscrowCancel(s, address(owner));
    expect(p.outputs[0]!.value).toEqual(v(100_000_000n, [{ unit: incidental, quantity: "3" }]));
    expect(p.forbiddenOutputPolicies).toEqual([CNFT_BID_POLICY]); expect(p.mint[0]).toMatchObject({ policy: CNFT_BID_POLICY, name: CNFT_HASHES["cnft-v3-escrow"], quantity: -1n, redeemer: c(1) });
    expect(p.externalFunding).toEqual(v(0n)); expect(() => planCnftEscrowCancel(s, address(buyer))).toThrow(/owner/);
    expect(() => planCnftEscrowCancel(source("cnft-v3-escrow", escrow(owner, boostPolicy), 100_000_000n, [{ unit: boostPolicy + "41", quantity: "1" }]), address(owner))).toThrow(/burn is not authenticated/);
    expect(planCnftEscrowCancel(source("cnft-v3-escrow", escrow(), 100_000_000n, []), address(owner)).mint).toEqual([]);
  });
  it.each([CNFT_ACTIVITY_POLICY, CNFT_INCOMPATIBLE_ACTIVITY_POLICY])("redeems Activity under %s independently of its mint allowlist", policy => {
    const original = source("cnft-v3-exchanger", counter(policy), 5_000_000n, [{ unit: CNFT_EXCHANGER_CONFIG.counterUnit, quantity: "1" }, { unit: CNFT_EXCHANGER_CONFIG.rewardUnit, quantity: "100" }, { unit: incidental, quantity: "7" }]);
    const escrows = [source("cnft-v3-exchanger", exchangeEscrow(owner), 2_000_000n, [{ unit: policy + CNFT_ACTIVITY_NAME, quantity: "3" }, { unit: incidental, quantity: "5" }]), source("cnft-v3-exchanger", exchangeEscrow(buyer), 3_000_000n, [{ unit: policy + CNFT_ACTIVITY_NAME, quantity: "4" }])];
    const p = planCnftExchange({ counter: original, escrows, actorAddress: address(buyer) });
    expect(p.mint[0]).toMatchObject({ policy, name: CNFT_ACTIVITY_NAME, quantity: -7n, redeemer: c(1) }); expect(p.externalFunding).toEqual(v(0n)); expect(p.requiresSingleScriptInput).toBe(false);
    expect(p.outputs.find(o => o.address === address(owner))!.value).toEqual(v(2_000_000n, [{ unit: incidental, quantity: "5" }, { unit: CNFT_EXCHANGER_CONFIG.rewardUnit, quantity: "3" }].sort((a,b) => a.unit.localeCompare(b.unit))));
    const continued = p.outputs.find(o => o.datumCbor)!; expect(continued.value).toEqual(v(5_000_000n, [{ unit: CNFT_EXCHANGER_CONFIG.rewardUnit, quantity: "93" }, { unit: CNFT_EXCHANGER_CONFIG.counterUnit, quantity: "1" }, { unit: incidental, quantity: "7" }].sort((a,b) => a.unit.localeCompare(b.unit))));
    const datum = Data.fromCBORHex(continued.datumCbor!) as Data.Constr; expect((datum.fields[0] as Data.Constr).fields[0]).toBe(17n);
    expect(() => planCnftExchange({ counter: { ...original, inputAssets: original.inputAssets.filter(a => a.unit !== CNFT_EXCHANGER_CONFIG.rewardUnit) }, escrows, actorAddress: address(buyer) })).toThrow(/negative/);
  });
  it("rejects ambiguous or excessive Values and malformed nested ABIs", () => {
    expect(parseCnftValue(new Map([[b(""), new Map([[b(""), -1n]])]]))).toBeNull();
    expect(parseCnftValue(new Map([[b(""), new Map([[b(""), 1n << 64n]])]]))).toBeNull();
    expect(parseCnftValue(new Map([[b(boostPolicy), new Map([[b("41"), 1n], [b("41"), 2n]])]]))).toBeNull();
    const d = direct(); for (const field of [c(9), 0n]) expect(parseCnftDirectDatum(c(0, [...d.fields.slice(0, 2), field, ...d.fields.slice(3)]))).toBeNull();
  });
});
