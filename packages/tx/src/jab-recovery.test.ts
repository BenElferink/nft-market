import { Address, Data, KeyHash } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import { parseJabRecoveryDatum } from "./jab-recovery.ts";
import { jabAddressData, jabAddressFromBech32 } from "./jab-market.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { hexToBytes } from "./hex.ts";
import { decodeDatumCbor } from "./datum-codec.ts";
import vectors from "../test-fixtures/jab-recovery-program-vectors.json";

const key = "11".repeat(28), address = addressFromPaymentStake(key, "22".repeat(28), "mainnet");
const c = (index: bigint, fields: Data.Data[]) => new Data.Constr({ index, fields });
function datum(offer = false, price = 100_000_000n) {
  const f: Data.Data[] = [jabAddressData(jabAddressFromBech32(address)), c(1n, [c(0n, [hexToBytes("33".repeat(28)), 5n])]), c(1n, []), price];
  if (offer) f.push(c(0n, [c(0n, [hexToBytes("44".repeat(28)), new Uint8Array([1])])]));
  f.push(c(1n, [])); return c(0n, f);
}
describe("JOB V2 typed cancellation datum independent of sale economics", () => {
  it.each(["jab-instant-buy", "jab-offer"] as const)("accepts typed nonstandard %s economics without inventing a sale price", profile => {
    const offer = profile === "jab-offer";
    for (const price of [-1n, 0n, 1n, 1_000_000n]) {
      const parsed = parseJabRecoveryDatum(datum(offer, price), profile, "mainnet");
      expect(parsed?.owner).toBe(key); expect(parsed?.address).toBe(address);
      expect(parsed).not.toHaveProperty("price");
      if (offer) expect(parsed?.target).toEqual({ kind: "asset", policyId: "44".repeat(28), assetName: "01" });
    }
    const f = [...datum(offer, -1n).fields];
    f[1] = c(1n, [c(0n, [new Uint8Array([1]), -1n])]);
    f[2] = c(0n, [c(0n, [jabAddressData({ payment: { kind: "script", hash: "99".repeat(28) }, stake: null })])]);
    f[offer ? 5 : 4] = c(0n, [c(0n, [-100n, c(1n, [c(0n, [new Uint8Array([2]), 0n])])])]);
    expect(parseJabRecoveryDatum(c(0n, f), profile, "mainnet")?.owner).toBe(key);
  });
  it.each(["jab-instant-buy", "jab-offer"] as const)("rejects malformed %s typed fields even though they are unused by cancellation", profile => {
    const d = datum(profile === "jab-offer");
    for (const field of [1, 2, 3, d.fields.length - 1, ...(profile === "jab-offer" ? [4] : [])]) {
      const f = [...d.fields]; f[field] = field === 3 ? new Uint8Array() : 0n;
      expect(parseJabRecoveryDatum(c(0n, f), profile, "mainnet")).toBeNull();
    }
    const f = [...d.fields]; f[1] = c(1n, [c(0n, [new Uint8Array(), new Uint8Array()])]);
    expect(parseJabRecoveryDatum(c(0n, f), profile, "mainnet")).toBeNull();
    expect(parseJabRecoveryDatum(c(0n, [...d.fields, 0n]), profile, "mainnet")).toBeNull();
    expect(parseJabRecoveryDatum(d, profile, "preview")).toBeNull();
    expect(parseJabRecoveryDatum(d, "tokhun-v1", "mainnet")).toBeNull();
  });
  it("retains a collection offer's exact authenticated target regardless of underfunded escrow", () => {
    const f = [...datum(true, -1n).fields]; f[4] = c(1n, [hexToBytes("44".repeat(28))]);
    expect(parseJabRecoveryDatum(c(0n, f), "jab-offer", "mainnet")?.target).toEqual({ kind: "collection", policyId: "44".repeat(28) });
    f[4] = c(1n, [new Uint8Array([1])]);
    const typed = parseJabRecoveryDatum(c(0n, f), "jab-offer", "mainnet");
    expect(typed?.owner).toBe(key); expect(typed?.target).toBeUndefined();
  });
  it("preserves valid pointer-owner refunds with the same authenticated payment authority", () => {
    const f = [...datum().fields]; f[0] = c(0n, [c(0n, [hexToBytes(key)]), c(0n, [c(1n, [1n, 2n, 3n])])]);
    expect(parseJabRecoveryDatum(c(0n, f), "jab-instant-buy", "mainnet")).toEqual({ owner: key, address: Address.toBech32(new Address.Address({networkId:1,paymentCredential:KeyHash.fromHex(key),pointer:{slot:1,txIndex:2,certIndex:3}})) });
  });
  it("rejects script-owned cancellation and malformed owner credentials", () => {
    for (const owner of [c(0n, [c(1n, [hexToBytes(key)]), c(1n, [])]), c(0n, [c(0n, [new Uint8Array(27)]), c(1n, [])]), 0n]) {
      const f = [...datum().fields]; f[0] = owner;
      expect(parseJabRecoveryDatum(c(0n, f), "jab-instant-buy", "mainnet")).toBeNull();
    }
  });
  it("qualifies actual deployed-program datum vectors without granting branch or signature authority", () => {
    for (const vector of vectors.vectors) {
      const parsed = parseJabRecoveryDatum(decodeDatumCbor(vector.datumCBOR), vector.profile, "mainnet");
      if (vector.name.startsWith("cancel-malformed-") || vector.name === "cancel-script-owner") expect(parsed, `${vector.profile}:${vector.name}`).toBeNull();
      else if (vector.name === "cancel-owner-pointer-stake") { expect(parsed?.owner).toBe(key); expect(Address.fromBech32(parsed!.address).paymentCredential).toEqual(KeyHash.fromHex(key)); expect(Address.fromBech32(parsed!.address).pointer).toBeDefined(); }
      else expect(parsed, `${vector.profile}:${vector.name}`).not.toBeNull();
    }
  });
});

it.each(["jab-instant-buy","jab-offer"] as const)("uses the authenticated payment key for typed out-of-range %s pointers",profile=>{
 for(const point of [[0x100000000n,0n,0n],[0n,0x10000n,0n],[0n,0n,0x10000n],[-1n,0n,0n]]){
  const f=[...datum(profile==="jab-offer").fields];f[0]=c(0n,[c(0n,[hexToBytes(key)]),c(0n,[c(1n,point)])]);
  expect(parseJabRecoveryDatum(c(0n,f),profile,"mainnet")).toMatchObject({owner:key,address:addressFromPaymentStake(key,null,"mainnet")});
 }
});
