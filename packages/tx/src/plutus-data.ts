import { Data } from "@evolution-sdk/evolution";
import { bytesToHex, hexToBytes } from "./hex.ts";

export type AskDatumFields = {
  sellerVkh: string;
  policyId: string;
  assetName: string;
  price: bigint;
  stakeHex: string | null;
  continuation?: { txHash: string; index: number } | null;
  maxRoyaltyBps?: bigint;
};

export type BidKindFields =
  | { kind: "asset"; policyId: string; assetName: string }
  | { kind: "collection"; policyId: string };

export type BidDatumFields = {
  offerorVkh: string;
  amount: bigint;
  stakeHex: string | null;
} & BidKindFields;

export type RegistryDatumFields = {
  policyId: string;
  ownerVkh: string;
  royaltyBps: bigint;
  metadataHash: string;
  ownerStake?: string | null;
  nextPolicy?: string | null;
};

export const PayRole = {
  Seller: 0,
  Royalty: 1,
  Refund: 2,
  Nft: 3,
  Owner: 4,
  Service: 5,
} as const;

export const REGISTRY_THREAD_NAME = "414747524f5f5245474953545259";

function optionHex(hex: string | null): Data.Data {
  if (!hex) return constr(1, []);
  return constr(0, [hexToBytes(hex)]);
}

function parseOptionHex(data: Data.Data): string | null {
  const body = asConstr(data);
  if (!body || body.index === 1n) return null;
  if (body.index !== 0n || body.fields.length < 1) return null;
  return hexField(body.fields[0]!);
}

function validOption(data: Data.Data, bytes: number): boolean {
  const body = asConstr(data);
  return Boolean(body && ((body.index === 1n && body.fields.length === 0) ||
    (body.index === 0n && body.fields.length === 1 && asBytes(body.fields[0]!)?.length === bytes)));
}

export function outputReference(ref: { txHash: string; index: number }): Data.Constr {
  return constr(0, [hexToBytes(ref.txHash), BigInt(ref.index)]);
}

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

function assetNameBytes(name: string): Uint8Array {
  // Cardano permits a zero-byte asset name; an empty name is distinct from a
  // missing field and remains bound to its nonempty policy ID.
  return name === "" ? new Uint8Array() : hexToBytes(name);
}

export function askDatum(fields: AskDatumFields): Data.Constr {
  return constr(0, [
    hexToBytes(fields.sellerVkh),
    hexToBytes(fields.policyId),
    assetNameBytes(fields.assetName),
    fields.price,
    optionHex(fields.stakeHex),
    fields.continuation ? constr(0, [outputReference(fields.continuation)]) : constr(1, []),
    fields.maxRoyaltyBps ?? 0n,
  ]);
}

export function bidKindData(kind: BidKindFields): Data.Constr {
  if (kind.kind === "collection") {
    return constr(1, [hexToBytes(kind.policyId)]);
  }
  return constr(0, [hexToBytes(kind.policyId), assetNameBytes(kind.assetName)]);
}

export function bidDatum(fields: BidDatumFields): Data.Constr {
  return constr(0, [
    hexToBytes(fields.offerorVkh),
    fields.amount,
    bidKindData(fields),
    optionHex(fields.stakeHex),
  ]);
}

export const askRedeemer = {
  cancel: () => constr(0, []),
  update: (newPrice: bigint) => constr(1, [newPrice]),
  buy: (buyerVkh: string, buyerStake: string | null) =>
    constr(2, [hexToBytes(buyerVkh), optionHex(buyerStake)]),
};

export const bidRedeemer = {
  cancel: () => constr(0, []),
  reject: () => constr(1, []),
  accept: () => constr(2, []),
};

/** Legacy fixture helper only. Live venue redeemers require their script-specific ABI. */
export const marketRedeemer = {
  buy: () => constr(1, []),
  cancel: () => constr(0, []),
};

/** CNFT.io: buy and cancel share Constr 0; cancel requires the seller signature. */
export const cnftioRedeemer = {
  buy: () => constr(0, []),
  cancel: () => constr(0, []),
};

/** Distinct transaction-wide service marker; never reused for seller or royalty payments. */
export function serviceTag(): Data.Constr { return constr(2, []); }

/** Binds a payment to the spent outref so another script input cannot reuse it. */
export function payTag(txHash: string, outputIndex: number, role: number): Data.Constr {
  if (!/^[a-fA-F0-9]{64}$/.test(txHash) || !Number.isInteger(outputIndex) || outputIndex < 0 || outputIndex > 65535 || !Number.isInteger(role) || role < 0 || role > 5) {
    throw new Error("Invalid settlement payment reference or role.");
  }
  return constr(0, [outputReference({ txHash, index: outputIndex }), constr(role, [])]);
}

export function registryDatum(fields: RegistryDatumFields): Data.Constr {
  return constr(0, [
    hexToBytes(fields.policyId),
    hexToBytes(fields.ownerVkh),
    fields.royaltyBps,
    hexToBytes(fields.metadataHash),
    optionHex(fields.ownerStake ?? null),
    optionHex(fields.nextPolicy ?? null),
  ]);
}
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

/** Historical escrow fixture shape; this alone never authorizes a venue spending action. */
export function parseEscrowListingDatum(data: Data.Data): EscrowListingDatumFields | null {
  const body = asConstr(data);
  if (!body || body.index !== 0n || body.fields.length < 4) return null;
  const sellerVkh = hexField(body.fields[0]!);
  const price = asInt(body.fields[1]!);
  const policyId = hexField(body.fields[2]!);
  const assetName = hexField(body.fields[3]!);
  if (sellerVkh?.length !== 56 || price == null || price <= 0n || policyId?.length !== 56 || assetName === null || assetName.length > 64) return null;
  return { sellerVkh, price, policyId, assetName };
}

export function decodeEscrowListingDatum(raw: unknown): EscrowListingDatumFields | null {
  if (typeof raw !== "string") return null;
  const data = datumFromCborHex(raw);
  return data ? parseEscrowListingDatum(data) : null;
}

export function parseAskDatum(data: Data.Data): AskDatumFields | null {
  const body = asConstr(data);
  if (!body || body.index !== 0n || body.fields.length !== 7) return null;
  const sellerVkh = hexField(body.fields[0]!);
  const policyId = hexField(body.fields[1]!);
  const assetName = hexField(body.fields[2]!);
  const price = asInt(body.fields[3]!);
  const stakeHex = parseOptionHex(body.fields[4]!);
  const maxRoyaltyBps = asInt(body.fields[6]!);
  if (maxRoyaltyBps == null || maxRoyaltyBps < 0n || maxRoyaltyBps > 2500n) return null;
  if (sellerVkh?.length !== 56 || policyId?.length !== 56 || assetName === null || assetName.length > 64 || price == null || price <= 0n) return null;
  if (!validOption(body.fields[4]!, 28)) return null;
  const option = asConstr(body.fields[5]!);
  if (!option) return null;
  if (option.index === 1n && option.fields.length === 0) return { sellerVkh, policyId, assetName, price, stakeHex, continuation: null, maxRoyaltyBps };
  const ref = option.index === 0n && option.fields.length === 1 ? asConstr(option.fields[0]!) : null;
  if (!ref || ref.index !== 0n || ref.fields.length !== 2) return null;
  const txHash = hexField(ref.fields[0]!);
  const index = asInt(ref.fields[1]!);
  if (txHash?.length !== 64 || index == null || index < 0n || index > 65535n) return null;
  return { sellerVkh, policyId, assetName, price, stakeHex, continuation: { txHash, index: Number(index) }, maxRoyaltyBps };
}

export function parseBidKind(data: Data.Data): BidKindFields | null {
  const body = asConstr(data);
  if (!body) return null;
  const policyId = hexField(body.fields[0]!);
  if (policyId?.length !== 56) return null;
  if (body.index === 1n && body.fields.length === 1) return { kind: "collection", policyId };
  if (body.index !== 0n) return null;
  const assetName = hexField(body.fields[1]!);
  if (assetName === null || assetName.length > 64 || body.fields.length !== 2) return null;
  return { kind: "asset", policyId, assetName };
}

export function parseBidDatum(data: Data.Data): BidDatumFields | null {
  const body = asConstr(data);
  if (!body || body.index !== 0n || body.fields.length !== 4) return null;
  const offerorVkh = hexField(body.fields[0]!);
  const amount = asInt(body.fields[1]!);
  const kind = parseBidKind(body.fields[2]!);
  const stakeHex = parseOptionHex(body.fields[3]!);
  if (offerorVkh?.length !== 56 || amount == null || amount <= 0n || !kind) return null;
  if (!validOption(body.fields[3]!, 28)) return null;
  return { offerorVkh, amount, stakeHex, ...kind };
}

export function parseRegistryDatum(data: Data.Data): RegistryDatumFields | null {
  const body = asConstr(data);
  if (!body || body.index !== 0n || body.fields.length !== 6) return null;
  const policyId = hexField(body.fields[0]!);
  const ownerVkh = hexField(body.fields[1]!);
  const royaltyBps = asInt(body.fields[2]!);
  const metadataHash = hexField(body.fields[3]!);
  if (policyId?.length !== 56 || ownerVkh?.length !== 56 || royaltyBps == null || metadataHash?.length !== 64) return null;
  if (royaltyBps < 0n || royaltyBps > 2_500n) return null;
  if (!validOption(body.fields[4]!, 28) || !validOption(body.fields[5]!, 28)) return null;
  return { policyId, ownerVkh, royaltyBps, metadataHash, ownerStake: parseOptionHex(body.fields[4]!), nextPolicy: parseOptionHex(body.fields[5]!) };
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
