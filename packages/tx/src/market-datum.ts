import { Data } from "@evolution-sdk/evolution";
import { bytesToHex } from "./hex.ts";
import { readAppNetwork } from "./network.ts";
import { bech32FromAddressBytes, enterpriseFromKeyHashHex } from "./scripts.ts";

export type MarketDatum = {
  owner?: string;
  seller?: string;
  beneficier?: string;
  offeror?: string;
  price?: string;
  amount?: string;
  payouts?: Array<{ amount?: string }>;
  policyId?: string;
  assetName?: string;
  kind?: "asset" | "collection";
};

const MIN_LOVELACE = 1_000_000n;
const MAX_LOVELACE = 100_000_000_000_000n; // 100M ADA

function isLovelace(value: bigint): boolean {
  return value >= MIN_LOVELACE && value <= MAX_LOVELACE;
}

function asConstr(data: Data.Data): Data.Constr | null {
  return data instanceof Data.Constr ? data : null;
}

function collect(data: Data.Data): {
  ints: bigint[];
  payouts: bigint[];
  ambiguous: boolean;
  addresses: string[];
  vkhs: string[];
} {
  const ints: bigint[] = [];
  const payouts: bigint[] = [];
  const addresses: string[] = [];
  const vkhs: string[] = [];
  let ambiguous = false;
  const seenAddr = new Set<string>();
  const seenVkh = new Set<string>();

  const pushAddr = (value: string) => {
    if (!value || seenAddr.has(value)) return;
    seenAddr.add(value);
    addresses.push(value);
  };
  const pushVkh = (hex: string) => {
    if (seenVkh.has(hex)) return;
    seenVkh.add(hex);
    vkhs.push(hex);
  };

  const walk = (node: Data.Data): void => {
    if (typeof node === "bigint") {
      ints.push(node);
      return;
    }
    if (node instanceof Uint8Array) {
      if (node.length === 29 || node.length === 57) {
        const bech32 = bech32FromAddressBytes(node);
        if (bech32) pushAddr(bech32);
      } else if (node.length === 28) {
        pushVkh(bytesToHex(node));
      }
      return;
    }
    if (Array.isArray(node)) {
      for (const item of node) walk(item);
      return;
    }
    if (node instanceof Map) {
      for (const [key, value] of node) {
        walk(key);
        walk(value);
      }
      return;
    }
    const body = asConstr(node);
    if (!body) return;
    const lovelaceFields = body.fields.filter(
      (field): field is bigint =>
        typeof field === "bigint" && field > 0n && field <= MAX_LOVELACE,
    );
    if (lovelaceFields.length > 1) ambiguous = true;
    if (lovelaceFields.length === 1) payouts.push(lovelaceFields[0]!);
    for (const field of body.fields) walk(field);
  };

  walk(data);
  return { ints, payouts, addresses, vkhs, ambiguous };
}

function sellerFrom(extracted: ReturnType<typeof collect>): string | undefined {
  if (extracted.addresses[0]) return extracted.addresses[0];
  const vkh = extracted.vkhs[0];
  if (!vkh) return undefined;
  try {
    return enterpriseFromKeyHashHex(
      vkh,
      readAppNetwork(process.env.NEXT_PUBLIC_NETWORK),
    );
  } catch {
    return undefined;
  }
}

export function marketDatumFromData(data: Data.Data): MarketDatum {
  const extracted = collect(data);
  const positive = extracted.ints.filter((amount) => amount > 0n);
  if (extracted.ambiguous || positive.length > 1 || positive.some((amount) => !isLovelace(amount))) {
    throw new Error("Payout datum requires a pinned decoder for every payment leg.");
  }
  const payouts = extracted.payouts.map((amount) => ({
    amount: amount.toString(),
  }));
  const amount = positive[0];
  const seller = sellerFrom(extracted);
  const out: MarketDatum = {};
  if (amount != null) {
    out.amount = amount.toString();
    out.price = amount.toString();
  }
  if (payouts.length) out.payouts = payouts;
  if (seller) {
    out.owner = seller;
    out.seller = seller;
    out.beneficier = seller;
    out.offeror = seller;
  }
  return out;
}

function isPlainDatum(raw: unknown): raw is MarketDatum {
  return (
    Boolean(raw) &&
    typeof raw === "object" &&
    !Array.isArray(raw) &&
    !(raw instanceof Uint8Array)
  );
}

/** Map Blockfrost inline_datum CBOR (or a JSON fixture) into adapter listing/offer fields. */
export function normalizeMarketDatum(raw: unknown): MarketDatum {
  if (isPlainDatum(raw)) return raw;
  if (typeof raw !== "string") return {};
  const trimmed = raw.trim();
  if (!trimmed) return {};
  if (trimmed.startsWith("{") || trimmed.startsWith("[")) {
    try {
      const parsed = JSON.parse(trimmed) as unknown;
      if (isPlainDatum(parsed)) return parsed;
    } catch {
      // Not JSON - treat as CBOR hex.
    }
  }
  const data = (() => {
    try {
      return Data.fromCBORHex(trimmed);
    } catch {
      return null;
    }
  })();
  return data ? marketDatumFromData(data) : {};
}
