import { createPublicKey, verify as verifyEd25519 } from "node:crypto";
import { blake2b224 } from "@/lib/blake2b";
import {
  cardanoHexToBech32,
  paymentCredentialHex,
  stakeAddressFrom,
  stakeCredentialHex,
} from "@/lib/cardano-address";
import { decodeCbor, encodeCbor, type CborValue } from "@/lib/cbor-min";

export type Cip30Signature = {
  signature: string;
  key: string;
};

function hexToBytes(hex: string): Uint8Array | null {
  const raw = hex.trim().toLowerCase().replace(/^0x/, "");
  if (!raw || raw.length % 2 !== 0 || /[^0-9a-f]/.test(raw)) return null;
  const out = new Uint8Array(raw.length / 2);
  for (let i = 0; i < out.length; i += 1) out[i] = Number.parseInt(raw.slice(i * 2, i * 2 + 2), 16);
  return out;
}

function bytesToHex(bytes: Uint8Array): string {
  let out = "";
  for (const value of bytes) out += value.toString(16).padStart(2, "0");
  return out;
}

function asBytes(value: CborValue | undefined): Uint8Array | null {
  return value && Object.prototype.toString.call(value) === "[object Uint8Array]"
    ? (value as Uint8Array)
    : null;
}

function mapGet(map: Map<CborValue, CborValue>, key: CborValue): CborValue | undefined {
  for (const [item, value] of map) {
    if (item === key) return value;
    if (typeof item === "string" && typeof key === "string" && item === key) return value;
  }
  return undefined;
}

function publicKeyBytes(keyHex: string): Uint8Array | null {
  const raw = hexToBytes(keyHex);
  if (!raw) return null;
  let decoded: CborValue;
  try {
    decoded = decodeCbor(raw);
  } catch {
    return null;
  }
  if (!(decoded instanceof Map)) return null;
  const x = asBytes(mapGet(decoded, -2));
  return x && x.length === 32 ? x : null;
}

function signingAddress(protectedBytes: Uint8Array): string | null {
  let decoded: CborValue;
  try {
    decoded = decodeCbor(protectedBytes);
  } catch {
    return null;
  }
  if (!(decoded instanceof Map)) return null;
  const address = mapGet(decoded, "address");
  if (address instanceof Uint8Array) return cardanoHexToBech32(bytesToHex(address));
  if (typeof address === "string") return cardanoHexToBech32(address);
  return null;
}

function credentialMatches(address: string, keyHash: string): boolean {
  return paymentCredentialHex(address) === keyHash || stakeCredentialHex(address) === keyHash;
}

function keyControlsOwner(address: string, keyHash: string, ownerStakeKey: string): boolean {
  if (!credentialMatches(address, keyHash)) return false;
  const owner = ownerStakeKey.trim().toLowerCase();
  if (address.toLowerCase() === owner) return true;
  const stake = stakeAddressFrom(address);
  return Boolean(stake && stake.toLowerCase() === owner);
}

export function verifyCollectionSignature(input: {
  message: string;
  signatureHex: string;
  keyHex: string;
  ownerStakeKey: string;
}): boolean {
  const signatureBytes = hexToBytes(input.signatureHex);
  const pub = publicKeyBytes(input.keyHex);
  if (!signatureBytes || !pub) return false;
  let decoded: CborValue;
  try {
    decoded = decodeCbor(signatureBytes);
  } catch {
    return false;
  }
  if (!Array.isArray(decoded) || decoded.length < 4) return false;
  const protectedBytes = asBytes(decoded[0]);
  const payload = asBytes(decoded[2]);
  const signature = asBytes(decoded[3]);
  if (!protectedBytes || !payload || !signature || signature.length !== 64) return false;
  const expected = new TextEncoder().encode(input.message);
  if (payload.length !== expected.length || payload.some((byte, index) => byte !== expected[index])) return false;
  const address = signingAddress(protectedBytes);
  if (!address) return false;
  const keyHash = bytesToHex(blake2b224(pub));
  if (!keyControlsOwner(address, keyHash, input.ownerStakeKey)) return false;
  const structure = encodeCbor(["Signature1", protectedBytes, new Uint8Array(), payload]);
  try {
    const key = createPublicKey({
      key: {
        kty: "OKP",
        crv: "Ed25519",
        x: Buffer.from(pub).toString("base64url"),
      },
      format: "jwk",
    });
    return verifyEd25519(null, structure, key, signature);
  } catch {
    return false;
  }
}

export function collectionSettingsMessage(input: {
  chain: string;
  policyId: string;
  title: string;
  description: string;
  ownerStakeKey: string;
  ownerAddress: string;
  royaltyBps: number;
  logo: string;
  banner: string;
  twitter: string;
  discord: string;
  website: string;
}): string {
  return [
    "aggro.settings.v1",
    input.chain,
    input.policyId,
    input.title,
    input.description,
    input.ownerStakeKey,
    input.ownerAddress,
    String(input.royaltyBps),
    input.logo,
    input.banner,
    input.twitter,
    input.discord,
    input.website,
  ].join("\n");
}

export function collectionResyncMessage(chain: string, policyId: string): string {
  return ["aggro.resync.v1", chain, policyId].join("\n");
}
