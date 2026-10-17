import { parseIpfsReference } from "@aggro/types";

/** One API media request; gateway order and credentials stay backend-only. */
export function browserGatewayUrl(source: string): string {
  const raw = source.trim();
  const ref = parseIpfsReference(raw);
  if (!ref) return source;
  const apiOrigin = new URL(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro").origin;
  const query = raw.indexOf("?");
  return `${apiOrigin}/ipfs/${ref.cid}${ref.path}${query < 0 ? "" : raw.slice(query)}`;
}
