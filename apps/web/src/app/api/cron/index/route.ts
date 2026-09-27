import { send } from "@vercel/queue";
import { NextResponse } from "next/server";
import { INDEXER_TOPIC, type IndexerJob } from "@aggro/indexer";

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
  await send<IndexerJob>(INDEXER_TOPIC, { type: "start" }, { idempotencyKey: `start:${Math.floor(Date.now() / 60_000)}` });
  return NextResponse.json({ queued: true });
}
