import { cache } from "react";
import { APIError } from "@aggro/api";
import { loadCollectionActivity, loadCollectionByPolicy, loadCollectionDesk } from "./catalog-loaders";
import type { ChainId } from "@aggro/types";

import { DESK_PAGE_SIZE } from "./desk-page";

export const COLLECTION_PAGE_SIZE = DESK_PAGE_SIZE;

/** Settled result of one slow collection read, so a failure stays local to its panel. */
export type Settled<T> = { ok: true; data: T } | { ok: false };

async function settle<T>(read: () => Promise<T>): Promise<Settled<T>> {
  try { return { ok: true, data: await read() }; } catch { return { ok: false }; }
}

/** A collection id the API can never know: not 56 lowercase hex characters (the API answers these with 400). */
export function isPolicyId(value: string): boolean { return /^[0-9a-f]{56}$/.test(value); }

/** An API answer that means "this id names nothing": 404, or 400 for a malformed id. Anything else is an outage. */
export function isUnknownIdError(error: unknown): boolean {
  return error instanceof APIError && (error.status === 404 || error.status === 400);
}

/** The fast collection document. Only an unknown id is "not found"; other failures propagate to the route error boundary. */
export const loadCollectionHead = cache(async (policy: string, chain: ChainId) => {
  if (!isPolicyId(policy)) return undefined;
  try { return await loadCollectionByPolicy(policy, chain); }
  catch (error) {
    if (isUnknownIdError(error)) return undefined;
    throw error;
  }
});

/** The asset/offer desk page. Never rejects: header and stats do not depend on it. */
export const loadCollectionDeskPart = cache((policy: string, chain: ChainId) =>
  settle(() => loadCollectionDesk(policy, chain, { view: "all", sort: "price", dir: "asc", limit: COLLECTION_PAGE_SIZE })));

/** Collection activity. Never rejects. */
export const loadCollectionActivityPart = cache((policy: string, chain: ChainId) =>
  settle(() => loadCollectionActivity(policy, chain)));
