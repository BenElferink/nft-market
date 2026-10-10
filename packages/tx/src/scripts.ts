import {
  Address,
  Bytes,
  KeyHash,
  PlutusV3,
  ScriptHash,
  UPLC,
} from "@evolution-sdk/evolution";
import { SERVICE_ADDRESS } from "@aggro/types";
import blueprint from "../../contracts/plutus.json";
import { bytesToHex } from "./hex.ts";
import type { NetworkId } from "./network.ts";

type BlueprintValidator = {
  title: string;
  compiledCode?: string;
  hash?: string;
};

const validators = (blueprint as { validators: BlueprintValidator[] }).validators;

function compiled(title: string): string {
  const row = validators.find((item) => item.title === title);
  if (!row?.compiledCode) {
    throw new Error(`plutus.json is missing ${title}`);
  }
  return row.compiledCode;
}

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

function apply(compiledCode: string, params: Uint8Array[]): PlutusV3.PlutusV3 {
  const applied = UPLC.applyParamsToScript(compiledCode, params);
  return new PlutusV3.PlutusV3({ bytes: Bytes.fromHex(applied) });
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

const appliedCache: {
  ask?: PlutusV3.PlutusV3;
  bid?: PlutusV3.PlutusV3;
  registry?: PlutusV3.PlutusV3;
  serviceKey?: KeyHash.KeyHash;
} = {};

function appliedScripts() {
  if (appliedCache.ask && appliedCache.bid && appliedCache.registry) return appliedCache;
  const serviceKey = paymentKeyHash(SERVICE_ADDRESS);
  const serviceBytes = KeyHash.toBytes(serviceKey);
  appliedCache.serviceKey = serviceKey;
  appliedCache.registry = apply(compiled("registry.registry.spend"), [serviceBytes]);
  const registryHash = ScriptHash.fromScript(appliedCache.registry);
  appliedCache.ask = apply(compiled("ask.ask.spend"), [
    serviceBytes,
    ScriptHash.toBytes(registryHash),
  ]);
  const askHash = ScriptHash.fromScript(appliedCache.ask);
  appliedCache.bid = apply(compiled("bid.bid.spend"), [
    serviceBytes,
    ScriptHash.toBytes(askHash),
    ScriptHash.toBytes(registryHash),
  ]);
  return appliedCache;
}

const addressCache = new Map<NetworkId, AggroScripts>();

export function aggroScripts(network: NetworkId): AggroScripts {
  const hit = addressCache.get(network);
  if (hit) return hit;
  const applied = appliedScripts();
  const ask = applied.ask!;
  const bid = applied.bid!;
  const registry = applied.registry!;
  const scripts: AggroScripts = {
    network,
    ask,
    bid,
    registry,
    askAddress: scriptAddressFromHash(ScriptHash.fromScript(ask), network),
    bidAddress: scriptAddressFromHash(ScriptHash.fromScript(bid), network),
    registryAddress: scriptAddressFromHash(ScriptHash.fromScript(registry), network),
    serviceKey: applied.serviceKey!,
  };
  addressCache.set(network, scripts);
  return scripts;
}

/** Ask + Bid + registry enterprise addresses for this network. */
export function aggroWatchAddresses(network: NetworkId): string[] {
  const scripts = aggroScripts(network);
  return [scripts.askAddress, scripts.bidAddress, scripts.registryAddress];
}
