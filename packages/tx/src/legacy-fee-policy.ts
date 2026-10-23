import { blake2b } from "@noble/hashes/blake2.js";
import { bytesToHex, hexToBytes } from "./hex.ts";

/** Canonical native requireSig policy hash, usable without loading the SDK. */
export function legacyFeePolicy(authorizationKey: string): string {
  if (!/^[a-f0-9]{56}$/.test(authorizationKey)) throw new Error("Invalid fee authorization key.");
  return bytesToHex(blake2b(hexToBytes(`008200581c${authorizationKey}`), { dkLen: 28 }));
}
