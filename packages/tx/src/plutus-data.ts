import { Data } from "@evolution-sdk/evolution";
import { bytesToHex, hexToBytes } from "./hex.ts";

export type AskDatumFields = {
  sellerVkh: string;
  policyId: string;
  assetName: string;
  price: bigint;
};

export type BidKindFields =
  | { kind: "asset"; policyId: string; assetName: string }
  | { kind: "collection"; policyId: string };

export type BidDatumFields = {
  offerorVkh: string;
  amount: bigint;
} & BidKindFields;

export type RegistryDatumFields = {
  policyId: string;
  ownerVkh: string;
  royaltyBps: bigint;
};

function constr(index: number, fields: Data.Data[]): Data.Constr {
  return new Data.Constr({ index: BigInt(index), fields });
}

function asConstr(data: Data.Data): Data.Constr | null {
  return data instanceof Data.Constr ? data : null;
}

function asBytes(data: Data.Data): Uint8Array | null {
  return data instanceof Uint8Array ? data : null;
}

function asInt(data: Data.Data): bigint | null {
  return typeof data === "bigint" ? data : null;
}

function hexField(data: Data.Data): string | null {
  const bytes = asBytes(data);
  return bytes ? bytesToHex(bytes) : null;
}

export function askDatum(fields: AskDatumFields): Data.Constr {
  return constr(0, [
    hexToBytes(fields.sellerVkh),
    hexToBytes(fields.policyId),
    hexToBytes(fields.assetName),
    fields.price,
  ]);
}

export function bidKindData(kind: BidKindFields): Data.Constr {
  if (kind.kind === "collection") {
    return constr(1, [hexToBytes(kind.policyId)]);
  }
  return constr(0, [hexToBytes(kind.policyId), hexToBytes(kind.assetName)]);
}

export function bidDatum(fields: BidDatumFields): Data.Constr {
  return constr(0, [hexToBytes(fields.offerorVkh), fields.amount, bidKindData(fields)]);
}

export const askRedeemer = {
  cancel: () => constr(0, []),
  update: (newPrice: bigint) => constr(1, [newPrice]),
  buy: () => constr(2, []),
};

export const bidRedeemer = {
  cancel: () => constr(0, []),
  reject: () => constr(1, []),
  accept: () => constr(2, []),
};

/** Flipr v2, JPG, Wayup, Crashr, Jam on Bread InstantBuy, Genesis House, Token Riot. */
export const marketRedeemer = {
  buy: () => constr(1, []),
  cancel: () => constr(0, []),
};

/** CNFT.io: buy and cancel share Constr 0; cancel requires the seller signature. */
export const cnftioRedeemer = {
  buy: () => constr(0, []),
  cancel: () => constr(0, []),
};

/** Tokhun buy uses an empty redeemer; cancel uses Constr 0 plus seller signature. */
export const tokhunRedeemer = {
  buy: () => new Uint8Array(0),
  cancel: () => constr(0, []),
};

export type EscrowListingDatumFields = {
  sellerVkh: string;
  price: bigint;
  policyId: string;
  assetName: string;
};

/** Flipr / CNFT.io listing datum: Constr 0 [seller, price, policy, name, seller, reserved]. */
export function parseEscrowListingDatum(data: Data.Data): EscrowListingDatumFields | null {
  const body = asConstr(data);
  if (!body || body.index !== 0n || body.fields.length < 4) return null;
  const sellerVkh = hexField(body.fields[0]!);
  const price = asInt(body.fields[1]!);
  const policyId = hexField(body.fields[2]!);
  const assetName = hexField(body.fields[3]!);
  if (!sellerVkh || price == null || price <= 0n || !policyId || assetName == null) return null;
  return { sellerVkh, price, policyId, assetName };
}

export function decodeEscrowListingDatum(raw: unknown): EscrowListingDatumFields | null {
  if (typeof raw !== "string") return null;
  const data = datumFromCborHex(raw);
  return data ? parseEscrowListingDatum(data) : null;
}

export function parseAskDatum(data: Data.Data): AskDatumFields | null {
  const body = asConstr(data);
  if (!body || body.index !== 0n || body.fields.length !== 4) return null;
  const sellerVkh = hexField(body.fields[0]!);
  const policyId = hexField(body.fields[1]!);
  const assetName = hexField(body.fields[2]!);
  const price = asInt(body.fields[3]!);
  if (!sellerVkh || !policyId || assetName == null || price == null || price <= 0n) return null;
  return { sellerVkh, policyId, assetName, price };
}

export function parseBidKind(data: Data.Data): BidKindFields | null {
  const body = asConstr(data);
  if (!body) return null;
  const policyId = hexField(body.fields[0]!);
  if (!policyId) return null;
  if (body.index === 1n) return { kind: "collection", policyId };
  if (body.index !== 0n) return null;
  const assetName = hexField(body.fields[1]!);
  if (assetName == null) return null;
  return { kind: "asset", policyId, assetName };
}

export function parseBidDatum(data: Data.Data): BidDatumFields | null {
  const body = asConstr(data);
  if (!body || body.index !== 0n || body.fields.length !== 3) return null;
  const offerorVkh = hexField(body.fields[0]!);
  const amount = asInt(body.fields[1]!);
  const kind = parseBidKind(body.fields[2]!);
  if (!offerorVkh || amount == null || amount <= 0n || !kind) return null;
  return { offerorVkh, amount, ...kind };
}

export function parseRegistryDatum(data: Data.Data): RegistryDatumFields | null {
  const body = asConstr(data);
  if (!body || body.index !== 0n || body.fields.length < 3) return null;
  const policyId = hexField(body.fields[0]!);
  const ownerVkh = hexField(body.fields[1]!);
  const royaltyBps = asInt(body.fields[2]!);
  if (!policyId || !ownerVkh || royaltyBps == null) return null;
  if (royaltyBps < 0n || royaltyBps > 10_000n) return null;
  return { policyId, ownerVkh, royaltyBps };
}

export function datumFromCborHex(hex: string): Data.Data | null {
  try {
    return Data.fromCBORHex(hex.trim());
  } catch {
    return null;
  }
}

export function decodeAskDatum(raw: unknown): AskDatumFields | null {
  if (typeof raw === "string") {
    const data = datumFromCborHex(raw);
    return data ? parseAskDatum(data) : null;
  }
  return null;
}

export function decodeBidDatum(raw: unknown): BidDatumFields | null {
  if (typeof raw === "string") {
    const data = datumFromCborHex(raw);
    return data ? parseBidDatum(data) : null;
  }
  return null;
}

export { metadataRecordFromDatumCbor } from "./onchain-metadata.ts";
export { normalizeMarketDatum, marketDatumFromData } from "./market-datum.ts";
export type { MarketDatum } from "./market-datum.ts";
