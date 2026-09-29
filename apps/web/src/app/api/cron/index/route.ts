import { NextResponse } from "next/server";

export const runtime = "nodejs";
export const maxDuration = 10;

/** Deprecated — use /api/cron/chain-index and /api/cron/market-index. */
export async function GET() {
  return NextResponse.json(
    {
      error: "deprecated",
      chainIndexer: "/api/cron/chain-index",
      marketIndexer: "/api/cron/market-index",
    },
    { status: 410 },
  );
}
