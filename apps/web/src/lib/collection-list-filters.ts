import { CHAIN_ORDER, type ChainId } from "@aggro/types";
import { COLLECTION_SORTS, POLICY_FILTERS, type CollectionSort, type PolicyFilter, type SortDir } from "./catalog-sort";

/** The /collections list's filters as they live in the address bar (archived NFT-456). */
export type CollectionListFilters = {
  query: string;
  policy: PolicyFilter;
  sort: CollectionSort;
  dir: SortDir;
  /** `"all"` is an explicit choice that wins over the connected wallet's chain; `undefined` follows the wallet. */
  chain: ChainId | "all" | undefined;
};

export const COLLECTION_QUERY_MAX = 200;

/** URL data is untrusted: anything unknown falls back to the default. */
export function parseCollectionListFilters(params: Pick<URLSearchParams, "get">): CollectionListFilters {
  const query = params.get("q") ?? "";
  const policy = params.get("policy");
  const sort = params.get("sort");
  const chain = params.get("chain");
  return {
    query: query.length <= COLLECTION_QUERY_MAX && !query.includes("\0") ? query : "",
    policy: POLICY_FILTERS.find(option => option.value === policy)?.value ?? "all",
    sort: COLLECTION_SORTS.find(option => option.value === sort)?.value ?? "volume",
    dir: params.get("dir") === "asc" ? "asc" : "desc",
    chain: chain === "all" ? "all" : CHAIN_ORDER.find(known => known === chain),
  };
}
