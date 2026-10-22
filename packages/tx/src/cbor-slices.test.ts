import { describe, expect, it } from "vitest";
import { cborForSemanticRead, rawDatumWitnesses, readCborSlices, replaceTransactionWitness, transactionBodyBytes, transactionWitnessField } from "./cbor-slices.ts";
import { bytesToHex } from "./hex.ts";

describe("bounded CBOR wire slices", () => {
  it.each(["84a0a0f5f6", "9804bfffbffff5f6"])("adds only wallet witnesses without changing original body/metadata for %s", raw => {
    const before = readCborSlices(raw);
    const after = replaceTransactionWitness(raw, 0n, "d9010281825820" + "11".repeat(32) + "5840" + "22".repeat(64));
    const decoded = readCborSlices(after);
    for (const index of [0, 2, 3]) {
      const a = before.root.children[index]!, b = decoded.root.children[index]!;
      expect(decoded.bytes.subarray(b.start, b.end)).toEqual(before.bytes.subarray(a.start, a.end));
    }
    expect(transactionWitnessField(after, 0n)).toMatch(/^d90102/);
    expect(transactionWitnessField(after, 4n)).toBeUndefined();
  });
  it("replaces one witness in an indefinite map while preserving unrelated original bytes", () => {
    const raw = "84a0bf04d901028158010005a0fff5f6";
    const result = replaceTransactionWitness(raw, 0n, "80");
    expect(rawDatumWitnesses(result)).toEqual(["580100"]);
    expect(transactionWitnessField(result, 5n)).toBe("a0");
    const replaced = replaceTransactionWitness(raw, 4n, "d901028159000100");
    expect(replaced).toBe("84a0bf04d90102815900010005a0fff5f6");
  });
  it("extracts tagged and legacy untagged datum arrays without re-encoding", () => {
    for (const set of ["d901029f580100c2420000ff", "9f580100c2420000ff"]) {
      const tx = replaceTransactionWitness("84a0a0f5f6", 4n, set);
      expect(rawDatumWitnesses(tx)).toEqual(["580100", "c2420000"]);
    }
  });
  it.each([
    "", "00ff", "ff", "1c", "1b00", "5f5fff", "9f", "bf0000", "bf00ff",
    "9bffffffffffffffff", "5bffffffffffffffff", "81".repeat(66) + "00", "00".repeat(131073),
  ])("rejects malformed/trailing/excessive input before decoder allocation", raw => {
    expect(() => readCborSlices(raw)).toThrow(/CBOR wire structure/);
  });
  it.each(["84a20080180080a0f5f6", "84a0a20080180080f5f6", "84a0a1410080f5f6"])("rejects duplicate/noninteger transaction fields in %s", raw => {
    expect(() => replaceTransactionWitness(raw, 0n, "80")).toThrow(/CBOR wire structure/);
  });
  it("retains nonminimal scalar and container headers at every slice", () => {
    const raw = "9f580100d900799800ff", wire = readCborSlices(raw);
    expect(bytesToHex(wire.bytes.subarray(wire.root.start, wire.root.end))).toBe(raw);
    expect(wire.root.children).toHaveLength(2);
  });
});


describe("disposable semantic CBOR copies", () => {
  it.each([
    ["5b000000000000000100", "4100"], ["7b000000000000000161", "6161"],
    ["9b00000000000000011800", "811800"], ["bb000000000000000118001801", "a118001801"],
    ["5f5b000000000000000100580101ff", "5f4100580101ff"],
    ["d900799b00000000000000015b000000000000000100", "d90079814100"],
    ["9f1b0000000000000000d8005b000000000000000100ff", "9f1b0000000000000000d8004100ff"],
  ])("narrows only eight-byte length headers in %s", (raw, semantic) => {
    expect(cborForSemanticRead(raw)).toBe(semantic);
    expect(cborForSemanticRead(semantic)).toBe(semantic);
    expect(bytesToHex(readCborSlices(raw).bytes)).toBe(raw);
  });
  it("preserves all original transaction fields outside the replaced datum witness", () => {
    const raw = "84bfffbf049b00000000000000015b00000000000000010005a00080fff5f6";
    const datum = transactionWitnessField(raw, 4n)!;
    const semantic = replaceTransactionWitness(raw, 4n, cborForSemanticRead(datum));
    expect(rawDatumWitnesses(raw)).toEqual(["5b000000000000000100"]);
    expect(rawDatumWitnesses(semantic)).toEqual(["4100"]);
    expect(transactionBodyBytes(semantic)).toEqual(transactionBodyBytes(raw));
    expect(transactionWitnessField(semantic, 5n)).toBe(transactionWitnessField(raw, 5n));
    expect(transactionWitnessField(semantic, 0n)).toBe(transactionWitnessField(raw, 0n));
  });
  it.each(["5bffffffffffffffff", "9b00000000000000010000", "bb000000000000000100", "5b000000000000000100ff"])("bounds the original bytes before SDK reads", raw => {
    expect(() => cborForSemanticRead(raw)).toThrow(/CBOR wire structure/);
  });
});
