export function collectionSettingsMessage(input: {
  revision: number;
  timestamp: number;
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
  const fields = [input.chain,input.policyId,String(input.revision),String(input.timestamp),input.title,input.description,input.ownerStakeKey,input.ownerAddress,String(input.royaltyBps),input.logo,input.banner,input.twitter,input.discord,input.website];
  return "aggro.settings.v2" + fields.map(value => `\n${new TextEncoder().encode(value).length}:${value}`).join("");
}

export function collectionResyncMessage(chain: string, policyId: string, timestamp: number): string {
  return ["aggro.resync.v2", chain, policyId, String(timestamp)].join("\n");
}

/** Signed write proofs expire after five minutes and reject future timestamps. */
export function signatureTimestampValid(timestamp: unknown, now = Date.now()): timestamp is number {
  return typeof timestamp === "number" && Number.isSafeInteger(timestamp) && timestamp <= now + 30_000 && timestamp >= now - 300_000;
}

export function collectionUploadMessage(chain: string, policyId: string, kind: string, hash: string, timestamp: number): string {
  return ["aggro.upload.v1", chain, policyId, kind, hash, String(timestamp)].join("\n");
}
