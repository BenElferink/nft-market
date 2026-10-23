import { Address, Assets, Bytes, Data, DatumHash, InlineDatum, TransactionHash, UTxO } from "@evolution-sdk/evolution";
import { describe, expect, it, vi } from "vitest";
import { blake2b } from "@noble/hashes/blake2.js";
import { marketProfileCan } from "@aggro/types";
import scripts from "../test-fixtures/jpg-deployments.json";
import wayupDeployment from "../test-fixtures/wayup-deployment.json";
import type { ChainClient } from "./evolution.ts";
import { authenticateDatum } from "./datum-witness.ts";
import { hexToBytes } from "./hex.ts";
import { plutusAddress, JPG_V3_HASH } from "./jpg-market.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { ScriptHash } from "@evolution-sdk/evolution";
import { listingFieldsFrom, resolveVenueOrder, resolveVenueScript, scriptFromCbor } from "./venue-spend.ts";
import { wayupCancellationAuthority, WAYUP_HASH } from "./wayup-market.ts";
vi.mock("@aggro/types", async original => { const actual = await original<typeof import("@aggro/types")>(); return { ...actual, marketProfileCan: vi.fn(actual.marketProfileCan) }; });
const owner = "aa".repeat(28), policy = "bb".repeat(28), name = "41";
const ownerAddress = addressFromPaymentStake(owner, "cc".repeat(28), "mainnet");
const data = new Data.Constr({ index: 0n, fields: [[new Data.Constr({ index: 0n, fields: [plutusAddress(ownerAddress), 49_000_000n] })], hexToBytes(owner)] });
const cbor = Data.toCBORHex(data), datumHash = DatumHash.toHex(Data.toDatumHash(data));
const address = scriptAddressFromHash(ScriptHash.fromHex(JPG_V3_HASH), "mainnet");
function utxo(hashDatum = false) { return new UTxO.UTxO({ transactionId: TransactionHash.fromHex("11".repeat(32)), index: 0n, address: Address.fromBech32(address), assets: Assets.fromHexStrings(policy, name, 1n, 2_000_000n), datumOption: hashDatum ? DatumHash.fromHex(datumHash) : new InlineDatum.InlineDatum({ data }) }); }
function client() { return { scriptByHash: vi.fn(async () => ({ language: "PlutusV2", cbor: scripts.profiles[1]!.cbor })), datumByHash: vi.fn(async () => ({ cbor })) } as unknown as ChainClient; }
const listing = { id: "jpg", venue: "jpg-v3" as const, chain: "cardano" as const, utxo: { txHash: "11".repeat(32), index: 0 }, asset: { policyId: policy, assetName: name, unit: policy + name }, name: "NFT", image: "", seller: ownerAddress, priceLovelace: "50000000", collectionPolicyId: policy, marketProfile: "jpg-v3-ask", marketAddress: address };

describe("authenticated marketplace spend selection", () => {
  it("keeps all unverified actions gated even with a known label, address, and datum", async () => {
    vi.mocked(marketProfileCan).mockReturnValueOnce(false);
    await expect(resolveVenueOrder(client(), utxo(), listing, "mainnet", "buy", new Map())).rejects.toThrow(/remains disabled/);
    expect(() => listingFieldsFrom(utxo(), listing)).toThrow(/authenticated script-specific/);
  });
  it("binds the ABI to actual script bytes/hash, language, network, and advertised profile", async () => {
    vi.mocked(marketProfileCan).mockReturnValue(true);
    const resolved = await resolveVenueOrder(client(), utxo(), listing, "mainnet", "buy", new Map());
    expect(resolved.profile.id).toBe("jpg-v3-ask");
    expect(listingFieldsFrom(utxo(), listing, resolved)).toMatchObject({ sellerVkh: owner, sellerAddress: ownerAddress, price: 50_000_000n });
    await expect(resolveVenueOrder(client(), utxo(), { ...listing, marketProfile: "jpg-v2-swap" }, "mainnet", "buy", new Map())).rejects.toThrow(/does not match/);
    await expect(resolveVenueOrder(client(), utxo(), listing, "preprod", "buy", new Map())).rejects.toThrow(/another network/);
    const wrong = client(); vi.mocked(wrong.scriptByHash).mockResolvedValue({ language: "PlutusV1", cbor: scripts.profiles[1]!.cbor });
    await expect(resolveVenueOrder(wrong, utxo(), listing, "mainnet", "buy", new Map())).rejects.toThrow(/hash mismatch/);
  });
  it("resolves a hash datum from its original CBOR while retaining the original output's hash datum", async () => {
    vi.mocked(marketProfileCan).mockReturnValue(true);
    const input = utxo(true), resolved = await resolveVenueOrder(client(), input, listing, "mainnet", "buy", new Map());
    expect(input.datumOption?._tag).toBe("DatumHash");
    expect(resolved.datumWitness).toMatchObject({ cbor, hash: datumHash });
    const wrong = client(); vi.mocked(wrong.datumByHash!).mockResolvedValue({ cbor: "01" });
    await expect(resolveVenueOrder(wrong, input, listing, "mainnet", "buy", new Map())).rejects.toThrow(/hash does not match/);
  });
  it("retains bounded eight-byte lengths and rejects mismatched or malformed original preimages", () => {
    expect(() => authenticateDatum("1801", DatumHash.toHex(Data.toDatumHash(1n)))).toThrow(/hash does not match/);
    const wide = "5b000000000000000100", hash = Bytes.toHex(blake2b(hexToBytes(wide), { dkLen: 32 }));
    expect(authenticateDatum(wide, hash)).toMatchObject({ cbor: wide, hash, data: new Uint8Array([0]) });
    const malformed = "5b000000000000000200", malformedHash = Bytes.toHex(blake2b(hexToBytes(malformed), { dkLen: 32 }));
    expect(() => authenticateDatum(malformed, malformedHash)).toThrow();
    expect(authenticateDatum(cbor, datumHash).cbor).toBe(cbor);
  });
  it("retains authenticated Wayup stake-owner authority for full-value bundle recovery", async () => {
    const refund = addressFromPaymentStake("22".repeat(28), owner, "mainnet");
    const datum = new Data.Constr({ index: 0n, fields: [[new Data.Constr({ index: 0n, fields: [plutusAddress(refund), -1n] })], hexToBytes(owner)] });
    const raw = Data.toCBORHex(datum), hash = DatumHash.toHex(Data.toDatumHash(datum));
    const marketAddress = scriptAddressFromHash(ScriptHash.fromHex(WAYUP_HASH), "mainnet");
    const input = new UTxO.UTxO({ ...utxo(), address: Address.fromBech32(marketAddress), assets: Assets.merge(utxo().assets, Assets.fromHexStrings("dd".repeat(28), "", 9n, 0n)), datumOption: DatumHash.fromHex(hash) });
    const provider = client();
    vi.mocked(provider.scriptByHash).mockResolvedValue({ language: "PlutusV2", cbor: wayupDeployment.cbor });
    vi.mocked(provider.datumByHash!).mockResolvedValue({ cbor: raw });
    const identity = { venue: "wayup", marketProfile: "wayup-ask", marketAddress, marketOwnerKey: owner, recoveryOnly: true };
    const resolved = await resolveVenueOrder(provider, input, identity, "mainnet", "unlist", new Map());
    expect(resolved.recovery).toMatchObject({ owner, address: refund, authority: "payment-or-stake" });
    expect(resolved.datumWitness).toMatchObject({ cbor: raw, hash });
    expect(wayupCancellationAuthority(resolved.wayupDatum!, refund)).toEqual({ kind: "stake", keyHash: owner });
    expect(wayupCancellationAuthority(resolved.wayupDatum!, addressFromPaymentStake("22".repeat(28), "33".repeat(28), "mainnet"))).toBeNull();
    await expect(resolveVenueOrder(provider, input, identity, "mainnet", "buy", new Map())).rejects.toThrow(/recovery only/);
    await expect(resolveVenueOrder(provider, input, { ...identity, marketOwnerKey: "ff".repeat(28) }, "mainnet", "unlist", new Map())).rejects.toThrow(/authenticated owner recovery/);
  });
  it("preserves V1, V2, and V3 script envelopes and authenticates reference scripts", async () => {
    for (const type of ["plutusV1", "plutusV2", "plutusV3"] as const) expect(scriptFromCbor("4100", type)._tag).toBe(type === "plutusV1" ? "PlutusV1" : type === "plutusV2" ? "PlutusV2" : "PlutusV3");
    const raw = utxo(), input = new UTxO.UTxO({ ...raw, scriptRef: scriptFromCbor(scripts.profiles[1]!.cbor!, "plutusV2") });
    expect(Bytes.toHex((await resolveVenueScript(client(), input, new Map(), "mainnet")).bytes)).toBe(scripts.profiles[1]!.cbor);
  });
});
