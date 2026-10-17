import {
  Address,
  KeyHash,
  PlutusV3,
  ScriptHash,
} from "@evolution-sdk/evolution";
import { SERVICE_ADDRESS } from "@aggro/types";
import type { ContractRelease } from "@aggro/api";
import { approvedReleases } from "./approved-release.ts";
import { bytesToHex } from "./hex.ts";
import type { NetworkId } from "./network.ts";
function networkNum(network: NetworkId): number {
  return network === "mainnet" ? 1 : 0;
}

export function paymentKeyHash(bech32: string): KeyHash.KeyHash {
  const address = Address.fromBech32(bech32);
  if (address.paymentCredential._tag !== "KeyHash") {
    throw new Error("Expected a payment-key address");
  }
  return address.paymentCredential;
}

export function paymentKeyHashHex(bech32: string): string {
  return KeyHash.toHex(paymentKeyHash(bech32));
}

export function enterpriseFromKeyHash(hash: KeyHash.KeyHash, network: NetworkId): string {
  return Address.toBech32(
    new Address.Address({
      networkId: networkNum(network),
      paymentCredential: hash,
    }),
  );
}

export function enterpriseFromKeyHashHex(hashHex: string, network: NetworkId): string {
  return enterpriseFromKeyHash(KeyHash.fromHex(hashHex), network);
}

/** Base address when the datum stored a stake key, otherwise enterprise. */
export function addressFromPaymentStake(
  paymentHex: string,
  stakeHex: string | null | undefined,
  network: NetworkId,
): string {
  const paymentCredential = KeyHash.fromHex(paymentHex);
  const stakingCredential = stakeHex ? KeyHash.fromHex(stakeHex) : undefined;
  return Address.toBech32(
    new Address.Address({
      networkId: networkNum(network),
      paymentCredential,
      stakingCredential,
    }),
  );
}

/** Stake verification key from a base address. Enterprise addresses return null. */
export function stakeKeyHex(bech32: string): string | null {
  const address = Address.fromBech32(bech32);
  const stake = address.stakingCredential;
  if (!stake || stake._tag !== "KeyHash") return null;
  return KeyHash.toHex(stake);
}

export function serviceAddressForNetwork(network: NetworkId, holderRelease = approvedReleases[network]?.serviceFeeVersion === "holder-v1"): string {
  return addressFromPaymentStake(paymentKeyHashHex(SERVICE_ADDRESS),holderRelease ? null : stakeKeyHex(SERVICE_ADDRESS),network);
}

/** Decode a CIP-19 address from raw header+payload bytes. */
export function bech32FromAddressBytes(bytes: Uint8Array): string | null {
  try {
    return Address.toBech32(Address.fromBytes(bytes));
  } catch {
    try {
      return Address.toBech32(Address.fromHex(bytesToHex(bytes)));
    } catch {
      return null;
    }
  }
}

export function scriptAddressFromHash(hash: ScriptHash.ScriptHash, network: NetworkId): string {
  return Address.toBech32(
    new Address.Address({
      networkId: networkNum(network),
      paymentCredential: hash,
    }),
  );
}

export type AggroScripts = {
  network: NetworkId;
  ask: PlutusV3.PlutusV3;
  bid: PlutusV3.PlutusV3;
  registry: PlutusV3.PlutusV3;
  askAddress: string;
  bidAddress: string;
  registryAddress: string;
  serviceKey: KeyHash.KeyHash;
};

/** Only versioned operator releases are used by normal browser construction. */
export function contractRelease(network: NetworkId): ContractRelease {
  const release = approvedReleases[network];
  if (!release) throw new Error("Aggro trading is unavailable until an approved contract release is installed.");
  return release;
}

export function registrySeed(network: NetworkId, release = contractRelease(network)): { txHash: string; index: number } {
  const match = /^([a-f0-9]{64})#([0-9]+)$/.exec(release.seed);
  if (release.network !== network || !match || Number(match[2]) > 65535) throw new Error("Invalid contract release seed.");
  return { txHash: match[1]!, index: Number(match[2]) };
}

export function verifyContractRelease(release: ContractRelease, network: NetworkId): AggroScripts {
  registrySeed(network, release);
  if (release.serviceAddress !== serviceAddressForNetwork(network, release.serviceFeeVersion === "holder-v1")) throw new Error("Contract release service identity does not match this storefront.");
  if (release.serviceFeeVersion !== undefined && (release.serviceFeeVersion !== "holder-v1" || !/^[a-f0-9]{56}$/.test(release.feeAuthorizationKeyHash ?? "") || release.feeAuthorizationKeyHash === paymentKeyHashHex(SERVICE_ADDRESS))) throw new Error("Invalid dedicated fee authorization key.");
  if (release.feeAuthorizationKeyHash && release.serviceFeeVersion !== "holder-v1") throw new Error("Fee authorization key requires a holder release.");
  const decoded = Object.fromEntries((["ask", "bid", "registry"] as const).map(name => {
    const record = release.scripts[name]!;
    if (!record || record.language !== "PlutusV3" || !/^(?:[a-f0-9]{2})+$/.test(record.cbor)) throw new Error("Invalid contract release script.");
    const bytes = new Uint8Array(record.cbor.match(/../g)!.map(byte => Number.parseInt(byte, 16)));
    const script = new PlutusV3.PlutusV3({ bytes });
    const hash = ScriptHash.fromScript(script);
    if (ScriptHash.toHex(hash) !== record.hash || scriptAddressFromHash(hash, network) !== record.address) throw new Error("Contract release script hash or address mismatch.");
    return [name, script];
  })) as Record<"ask" | "bid" | "registry", PlutusV3.PlutusV3>;
  return { network, ...decoded, askAddress: release.scripts.ask!.address!, bidAddress: release.scripts.bid!.address!, registryAddress: release.scripts.registry!.address!, serviceKey: paymentKeyHash(SERVICE_ADDRESS) };
}

export function aggroScripts(network: NetworkId, release = contractRelease(network)): AggroScripts {
  return verifyContractRelease(release, network);
}

/** Compare every immutable field with the storefront's approved release. */
export function assertApprovedRelease(release: ContractRelease, network: NetworkId): AggroScripts {
  const approved = contractRelease(network);
  for (const key of ["id", "network", "seed", "blueprintSha256", "serviceAddress", "feeAuthorizationKeyHash", "serviceFeeVersion"] as const) {
    if (release[key] !== approved[key]) throw new Error("The API contract release does not match this storefront release.");
  }
  for (const name of ["ask", "bid", "registry"] as const) {
    for (const key of ["cbor", "hash", "address", "language"] as const) {
      if (release.scripts[name]?.[key] !== approved.scripts[name]?.[key]) throw new Error("The API contract release does not match this storefront release.");
    }
  }
  return verifyContractRelease(release, network);
}

export function aggroWatchAddresses(network: NetworkId): string[] {
  const scripts = aggroScripts(network);
  return [scripts.askAddress, scripts.bidAddress, scripts.registryAddress];
}
