import { canonicalMediaRef, parseIpfsReference, rewriteMediaUrl } from "@aggro/types";

/** Percent-encode every character outside printable ASCII (UTF-8), leaving existing %XX escapes intact. */
function encodePath(path: string): string | null {
  let out = "";
  for (const char of path) {
    if (/[\x21-\x7e]/.test(char)) { out += char; continue; }
    try { out += encodeURIComponent(char); } catch { return null; }
  }
  return out;
}

/**
 * The API-deliverable form of a stored IPFS reference (`ipfs://{cid}{path}{?filename=}`),
 * or null. Every stored form is accepted (ipfs:// reference, bare CID, gateway URL,
 * including old rows whose path holds spaces or non-ASCII text, which are encoded once
 * here). A base32upper CIDv1 is served lowercased; storage keeps it as written.
 */
function deliverableReference(source: string) {
  const canonical = canonicalMediaRef(source.trim());
  if (!canonical.startsWith("ipfs://")) return null;
  const rest = canonical.slice("ipfs://".length);
  const query = rest.indexOf("?");
  const content = query < 0 ? rest : rest.slice(0, query);
  const slash = content.indexOf("/");
  let cid = slash < 0 ? content : content.slice(0, slash);
  const path = encodePath(slash < 0 ? "" : content.slice(slash));
  if (path === null) return null;
  if (/^B[A-Z2-7]+$/.test(cid)) cid = cid.toLowerCase();
  const search = query < 0 ? "" : rest.slice(query);
  const ref = parseIpfsReference(`ipfs://${cid}${path}${search}`);
  return ref ? { ref, search } : null;
}

/**
 * One API media request; public gateway delivery stays backend-only. Accepts
 * every stored IPFS form and never returns a gateway URL. An ipfs:// reference that
 * is not valid has no fetchable form and yields "".
 */
export function browserGatewayUrl(source: string): string {
  const apiOrigin = new URL(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro").origin;
  const delivered = deliverableReference(source);
  if (delivered) return `${apiOrigin}/ipfs/${delivered.ref.cid}${delivered.ref.path}${delivered.search}`;
  const next = rewriteMediaUrl(source);
  return next.startsWith("ipfs://") ? "" : next;
}
