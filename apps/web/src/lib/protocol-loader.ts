import "server-only";
import { cache } from "react";
import { connection } from "next/server";
import { createAPIClient, type PublicConfig } from "@aggro/api";
import type { ProtocolOverview } from "@/lib/protocol";

const api = createAPIClient(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro", { deadlineMs: 8000 });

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
