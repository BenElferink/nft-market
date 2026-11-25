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

/** The fast collection document. Only a genuine 404 is "not found"; other failures propagate to the route error boundary. */
export const loadCollectionHead = cache(async (policy: string, chain: ChainId) => {
  try { return await loadCollectionByPolicy(policy, chain); }
  catch (error) {
    if (error instanceof APIError && error.status === 404) return undefined;
    throw error;
  }
});

/** The asset/offer desk page. Never rejects: header and stats do not depend on it. */
export const loadCollectionDeskPart = cache((policy: string, chain: ChainId) =>
  settle(() => loadCollectionDesk(policy, chain, { view: "all", sort: "price", dir: "asc", limit: COLLECTION_PAGE_SIZE })));

/** Collection activity. Never rejects. */
export const loadCollectionActivityPart = cache((policy: string, chain: ChainId) =>
  settle(() => loadCollectionActivity(policy, chain)));
