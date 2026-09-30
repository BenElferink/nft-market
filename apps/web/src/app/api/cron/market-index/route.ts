import { send } from "@vercel/queue";
import { NextResponse } from "next/server";
import {
  isMarketIndexerAtCapacity,
  MARKET_FILL_DELAY_SECONDS,
  MESSAGE_RETENTION_SECONDS,
  TOPICS,
  type IndexerJob,
  marketWatchAddresses,
} from "@aggro/indexer";
import { LIVE_CHAINS } from "@aggro/types";

export const runtime = "nodejs";
export const maxDuration = 10;

export async function GET(req: Request) {
  const secret = process.env.CRON_SECRET;
  if (secret) {
    const auth = req.headers.get("authorization");
    if (auth !== `Bearer ${secret}`) {
      return NextResponse.json({ error: "unauthorized" }, { status: 401 });
    }
  } else if (process.env.NEXT_PUBLIC_NETWORK === "mainnet") {
    return NextResponse.json({ error: "cron secret required" }, { status: 503 });
  }
  const bucket = Math.floor(Date.now() / (MARKET_FILL_DELAY_SECONDS * 1000));
  const queued: string[] = [];
  const skipped: string[] = [];
  for (const chain of LIVE_CHAINS) {
    const addresses = chain === "cardano" ? marketWatchAddresses() : [];
    if (addresses.length && (await isMarketIndexerAtCapacity(chain, addresses))) {
      skipped.push(chain);
      continue;
    }
    await send<IndexerJob>(
      TOPICS.market,
      { type: "market-start", chain, cronFlow: true },
      {
        idempotencyKey: `market-start:${chain}:${bucket}`,
        retentionSeconds: MESSAGE_RETENTION_SECONDS,
      },
    );
    queued.push(chain);
  }
  return NextResponse.json({
    queued: queued.length > 0,
    pipeline: "market",
    chains: LIVE_CHAINS,
    ...(queued.length ? { triggered: queued } : {}),
    ...(skipped.length ? { skipped } : {}),
  });
}
