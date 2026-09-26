import { NextResponse } from "next/server";
import { send } from "@vercel/queue";
import { INDEXER_TOPIC, type IndexerJob } from "@aggro/indexer";
import { readAppNetwork } from "@aggro/tx";

export const runtime = "nodejs";
export const maxDuration = 10;

export async function GET(req: Request) {
  const secret = process.env.CRON_SECRET;
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  if (network === "mainnet" && !secret) {
    return NextResponse.json({ error: "CRON_SECRET required on mainnet" }, { status: 503 });
  }
  if (secret) {
    const auth = req.headers.get("authorization");
    if (auth !== `Bearer ${secret}`) {
      return NextResponse.json({ error: "unauthorized" }, { status: 401 });
    }
  }
  try {
    const { messageId } = await send<IndexerJob>(
      INDEXER_TOPIC,
      { type: "start" },
      { idempotencyKey: `indexer-start-${Math.floor(Date.now() / 120_000)}` },
    );
    console.info("[cron/index] queued", network, messageId);
    return NextResponse.json({ queued: true, messageId });
  } catch (error) {
    const name = error instanceof Error ? error.name : "";
    if (name === "DuplicateMessageError") {
      return NextResponse.json({ queued: true, duplicate: true });
    }
    throw error;
  }
}
