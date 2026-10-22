import { Data } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import { decodeDatumCbor } from "./datum-codec.ts";
import { datumFromCborHex } from "./plutus-data.ts";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";

const variants = [
  ["5b000000000000000100", "4100"],
  ["5b0000000000000000", "40"],
  ["9b00000000000000020001", "820001"],
  ["9b0000000000000000", "80"],
  ["bb00000000000000010001", "a10001"],
  ["bb0000000000000000", "a0"],
  ["5f5b0000000000000001005b000000000000000101ff", "420001"],
  ["d8799b00000000000000020001", "d879820001"],
  ["d8669b0000000000000002009b000000000000000101", "d8798101"],
  ["c25b000000000000000100", "00"],
] as const;
describe("bounded semantic Plutus decoding retains authenticated eight-byte wire lengths", () => {
  it.each(variants)("reads %s without changing its hash preimage", (raw, preferred) => {
    const expected = Data.fromCBORHex(preferred), decoded = decodeDatumCbor(raw);
    expect(Data.equals(decoded, expected)).toBe(true);
    expect(Data.equals(datumFromCborHex(raw)!, expected)).toBe(true);
    const hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
    expect(authenticateDatum(raw, hash)).toMatchObject({ hash, cbor: raw });
    expect(Data.equals(authenticateDatum(raw, hash).data, expected)).toBe(true);
    expect(() => authenticateDatum(preferred, hash)).toThrow(/hash does not match/);
  });
  it.each([
    "5bffffffffffffffff", "9bffffffffffffffff", "bbffffffffffffffff", "5b0000000000000002ff",
    "9b000000000000000200", "bb000000000000000100", "5b00000000000000010000",
    "d8795b0000000000000000", "d8669b000000000000000100", "d866822080", "d866820000",
    "5f5b0000000000000041" + "aa".repeat(65) + "ff", "5f5f40ffff", "d82080", "6161", "f4",
    "bb00000000000000020001180002", "a20001c2410002",
    "a25b00000000000000010001410002", "a25f4100ff01410002",
    "a2d8798001d86682008002", "a2a20000010101a20101000002",
    "81".repeat(66) + "00", "9f" + "00".repeat(16000) + "ff",
  ])("rejects malformed, excessive or semantically duplicate datum before a domain read", raw => {
    expect(() => decodeDatumCbor(raw), raw.slice(0, 100)).toThrow();
    expect(datumFromCborHex(raw)).toBeNull();
  });
});
