import { send } from "@vercel/queue";
import { NextResponse } from "next/server";
import {
  FILL_DELAY_SECONDS,
  MESSAGE_RETENTION_SECONDS,
  indexerHalted,
  indexerTopic,
  type IndexerJob,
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
  if (indexerHalted()) {
    return NextResponse.json({ halted: true });
  }
  const bucket = Math.floor(Date.now() / (FILL_DELAY_SECONDS * 1000));
  for (const chain of LIVE_CHAINS) {
    await send<IndexerJob>(
      indexerTopic("start"),
      { type: "start", chain },
      {
        idempotencyKey: `start:${chain}:${bucket}`,
        retentionSeconds: MESSAGE_RETENTION_SECONDS,
      },
    );
  }
  return NextResponse.json({ queued: true, chains: LIVE_CHAINS });
}
