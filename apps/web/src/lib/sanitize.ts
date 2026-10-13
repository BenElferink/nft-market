import { collectionMediaLocked, isCollectionOwnerMedia, storedCollectionMedia, xUsername } from "@aggro/types";

const CONTROL = /[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F]/g;
const TAGS = /<[^>]*>/g;

export function sanitizeText(input: unknown, max = 200): string {
  if (typeof input !== "string") return "";
  return input.replace(CONTROL, "").replace(TAGS, "").trim().slice(0, max);
}

export function sanitizeMultiline(input: unknown, max = 4000): string {
  if (typeof input !== "string") return "";
  return input.replace(CONTROL, "").replace(TAGS, "").trim().slice(0, max);
}

const ADDRESS = /^(addr1|addr_test1|stake1|stake_test1|DdzFF)[0-9a-z]+$|^0x[0-9a-fA-F]{40}$|^[1-9A-HJ-NP-Za-km-z]{32,64}$/;

export function sanitizeAddress(input: unknown): string {
  const text = sanitizeText(input, 128);
  if (!text) return "";
  if (ADDRESS.test(text)) return text;
  if (/^[0-9a-zA-Z:_-]+$/.test(text) && text.length <= 128) return text;
  return "";
}

export function sanitizePolicyId(input: unknown): string {
  const text = sanitizeText(input, 64).toLowerCase();
  return /^[0-9a-f]{56}$/.test(text) ? text : "";
}

/** Same-origin media paths or https URLs. */
export function sanitizeMediaRef(input: unknown): string {
  const text = sanitizeText(input, 500);
  if (/^\/(media|api\/art)\/[A-Za-z0-9_\-./?=&%]+$/.test(text)) return text;
  return sanitizeUrl(text) ?? "";
}

/** New owner uploads only. Stored last-mint URLs are kept by `collectionMediaForSave`. */
export function sanitizeCollectionMediaRef(input: unknown): string {
  const text = sanitizeMediaRef(input);
  return isCollectionOwnerMedia(text) ? text : "";
}

/**
 * A settings save keeps the stored logo and banner unless the owner uploaded a
 * new `/media/` file. Changing either file sets `mediaOwnerSet`, which stops
 * the indexer from assigning art from an asset.
 */
export function collectionMediaForSave(
  incomingLogo: unknown,
  incomingBanner: unknown,
  existing?: { logo?: string; banner?: string; mediaOwnerSet?: boolean },
): { logo: string; banner: string; mediaOwnerSet?: boolean } {
  const uploadedLogo = sanitizeCollectionMediaRef(incomingLogo);
  const uploadedBanner = sanitizeCollectionMediaRef(incomingBanner);
  const previousLogo = storedCollectionMedia(existing?.logo);
  const previousBanner = storedCollectionMedia(existing?.banner);
  const changed =
    (uploadedLogo !== "" && uploadedLogo !== previousLogo) ||
    (uploadedBanner !== "" && uploadedBanner !== previousBanner);
  return {
    logo: uploadedLogo || previousLogo,
    banner: uploadedBanner || previousBanner,
    mediaOwnerSet: collectionMediaLocked(existing ?? {}) || changed || undefined,
  };
}

export function sanitizeUrl(input: unknown): string | undefined {
  const text = sanitizeText(input, 500);
  if (!text) return undefined;
  try {
    const url = new URL(text);
    if (url.protocol !== "https:" && url.protocol !== "http:") return undefined;
    if (url.username || url.password) return undefined;
    if (url.protocol === "http:" && url.hostname !== "localhost" && url.hostname !== "127.0.0.1") {
      return undefined;
    }
    return url.toString();
  } catch {
    return undefined;
  }
}

export function sanitizeSocial(input: unknown): string | undefined {
  const url = sanitizeUrl(input);
  if (url) return url;
  const handle = sanitizeText(input, 64);
  if (!handle) return undefined;
  if (/^@?[A-Za-z0-9_.-]{1,50}$/.test(handle)) return handle.startsWith("@") ? handle : `@${handle}`;
  return undefined;
}

export function sanitizeXUsername(input: unknown): string | undefined {
  return xUsername(sanitizeText(input, 80));
}

export function sanitizeBps(input: unknown): number | null {
  if (input == null || input === "") return 0;
  const n = typeof input === "number" ? input : Number(input);
  if (!Number.isFinite(n) || n < 0 || n > 10_000) return null;
  return Math.floor(n);
}

export function parseAdaAmount(input: unknown): { ada: string; lovelace: bigint } | { error: string } {
  const raw = typeof input === "string" ? input.trim() : String(input ?? "");
  if (!raw) return { error: "Enter an amount." };
  if (!/^\d+(\.\d{1,6})?$/.test(raw)) return { error: "Use a positive amount with up to 6 decimals." };
  const [whole, frac = ""] = raw.split(".");
  if (whole.length > 12) return { error: "Amount is too large." };
  const lovelace = BigInt(whole) * 1_000_000n + BigInt(frac.padEnd(6, "0"));
  if (lovelace <= 0n) return { error: "Amount must be greater than zero." };
  return { ada: raw, lovelace };
}
