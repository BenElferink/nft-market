import { generateKeyPairSync, sign } from "node:crypto";
import { describe, expect, it } from "vitest";
import { blake2b } from "@/lib/blake2b";
import { stakeAddressForKeyHash } from "@/lib/cardano-address";
import { encodeCbor, type CborValue } from "@/lib/cbor-min";
import { blake2b224 } from "@/lib/blake2b";
import { collectionResyncMessage, verifyCollectionSignature } from "@/lib/cip30-sign";

function bytesToHex(bytes: Uint8Array): string {
  return [...bytes].map((value) => value.toString(16).padStart(2, "0")).join("");
}

describe("blake2b", () => {
  it("matches the empty-string test vectors", () => {
    expect(bytesToHex(blake2b(new Uint8Array(), 64))).toBe(
      "786a02f742015903c6c6fd852552d272912f4740e15847618a86e217f71f5419d25e1031afee585313896444934eb04b903a685b1448b755d56f701afe9be2ce",
    );
    expect(bytesToHex(blake2b224(new Uint8Array()))).toBe(
      "836cc68931c2e4e3e838602eca1902591d216837bafddfe6f0c8cb07",
    );
  });
});

describe("collection signature", () => {
  it("accepts an Ed25519 COSE signature from the owner stake key", () => {
    const { publicKey, privateKey } = generateKeyPairSync("ed25519");
    const der = publicKey.export({ type: "spki", format: "der" });
    const pub = new Uint8Array(der.subarray(der.length - 32));
    const owner = stakeAddressForKeyHash(bytesToHex(blake2b224(pub)));
    expect(owner).toBeTruthy();
    const message = collectionResyncMessage("cardano", "ab".repeat(28));
    const payload = new TextEncoder().encode(message);
    const addressBytes = new Uint8Array(29);
    addressBytes[0] = 0xe1;
    addressBytes.set(blake2b224(pub), 1);
    const protectedBytes = encodeCbor(new Map<CborValue, CborValue>([["address", addressBytes]]));
    const structure = encodeCbor(["Signature1", protectedBytes, new Uint8Array(), payload]);
    const signature = new Uint8Array(sign(null, structure, privateKey));
    const key = encodeCbor(
      new Map<CborValue, CborValue>([
        [1, 1],
        [3, -8],
        [-1, 6],
        [-2, pub],
      ]),
    );
    const cose = encodeCbor([protectedBytes, new Map(), payload, signature]);
    const proof = { signatureHex: bytesToHex(cose), keyHex: bytesToHex(key), ownerStakeKey: owner! };
    expect(verifyCollectionSignature({ message, ...proof })).toBe(true);
    expect(verifyCollectionSignature({ message: `${message}\n`, ...proof })).toBe(false);
    expect(
      verifyCollectionSignature({
        message,
        ...proof,
        ownerStakeKey: stakeAddressForKeyHash("11".repeat(28))!,
      }),
    ).toBe(false);
  });

  it("rejects a payment key on an address that only copies the owner stake", () => {
    const ownerKeys = generateKeyPairSync("ed25519");
    const attackerKeys = generateKeyPairSync("ed25519");
    const ownerPub = new Uint8Array(ownerKeys.publicKey.export({ type: "spki", format: "der" }).subarray(-32));
    const attackerPub = new Uint8Array(
      attackerKeys.publicKey.export({ type: "spki", format: "der" }).subarray(-32),
    );
    const owner = stakeAddressForKeyHash(bytesToHex(blake2b224(ownerPub)));
    expect(owner).toBeTruthy();
    const message = collectionResyncMessage("cardano", "ab".repeat(28));
    const payload = new TextEncoder().encode(message);
    const addressBytes = new Uint8Array(57);
    addressBytes[0] = 0x01;
    addressBytes.set(blake2b224(attackerPub), 1);
    addressBytes.set(blake2b224(ownerPub), 29);
    const protectedBytes = encodeCbor(new Map<CborValue, CborValue>([["address", addressBytes]]));
    const structure = encodeCbor(["Signature1", protectedBytes, new Uint8Array(), payload]);
    const signature = new Uint8Array(sign(null, structure, attackerKeys.privateKey));
    const key = encodeCbor(
      new Map<CborValue, CborValue>([
        [1, 1],
        [3, -8],
        [-1, 6],
        [-2, attackerPub],
      ]),
    );
    const cose = encodeCbor([protectedBytes, new Map(), payload, signature]);
    expect(
      verifyCollectionSignature({
        message,
        signatureHex: bytesToHex(cose),
        keyHex: bytesToHex(key),
        ownerStakeKey: owner!,
      }),
    ).toBe(false);
  });
});
