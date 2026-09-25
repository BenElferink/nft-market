import { DEFAULT_COLLECTION_TWITTER } from "./constants.ts";

const HANDLE = /^[A-Za-z0-9_]{1,15}$/;
const PROFILE =
  /^(?:https?:\/\/)?(?:www\.)?(?:x\.com|twitter\.com)\/@?([A-Za-z0-9_]{1,15})(?:[/?#]|$)/i;

/** Bare X username from a handle, @handle, or profile URL. */
export function xUsername(input: unknown): string | undefined {
  if (typeof input !== "string") return undefined;
  const text = input.trim();
  if (!text) return undefined;
  const fromUrl = text.match(PROFILE);
  if (fromUrl?.[1] && HANDLE.test(fromUrl[1])) return fromUrl[1];
  const handle = text.startsWith("@") ? text.slice(1) : text;
  return HANDLE.test(handle) ? handle : undefined;
}

export function xProfileUrl(input: unknown): string {
  const handle = xUsername(input) ?? DEFAULT_COLLECTION_TWITTER;
  return `https://x.com/${handle}`;
}

export function isDefaultCollectionTwitter(input?: string): boolean {
  const handle = xUsername(input);
  return Boolean(handle && handle.toLowerCase() === DEFAULT_COLLECTION_TWITTER.toLowerCase());
}
