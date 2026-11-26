import "server-only";
import { cache } from "react";
import { connection } from "next/server";
import { createAPIClient, type PublicConfig } from "@aggro/api";
import type { ProtocolChain, ProtocolOverview } from "@/lib/protocol";

const api = createAPIClient(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro", { deadlineMs: 8000 });
// A not-found page must not wait long on an optional fact.
const quickApi = createAPIClient(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro", { deadlineMs: 2500 });

export type ProtocolPageData = { overview: ProtocolOverview; config: PublicConfig; loadedAt: number };

/** Both reads are required; `null` means the page should render its unavailable state. */
export const loadProtocolPage = cache(async (): Promise<ProtocolPageData | null> => {
  await connection();
  try {
    const [overview, config] = await Promise.all([api.protocolOverview(), api.publicConfig()]);
    return { overview, config, loadedAt: Date.now() };
  } catch {
    return null;
  }
});

export type CatalogueCoverage = { coveredSlot: string; network: ProtocolChain["network"] };

/**
 * How far the catalogue's Cardano chain history reaches: collections first minted after `coveredSlot`
 * are not indexed yet. `null` when the overview is unavailable or reports no coverage.
 */
export const loadCatalogueCoverage = cache(async (): Promise<CatalogueCoverage | null> => {
  await connection();
  try {
    const overview = await quickApi.protocolOverview();
    const cardano = overview.chains.find((chain) => chain.chain === "cardano");
    return cardano?.tip.coveredSlot ? { coveredSlot: cardano.tip.coveredSlot, network: cardano.network } : null;
  } catch {
    return null;
  }
});
