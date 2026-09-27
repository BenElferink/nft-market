import { NextResponse } from "next/server";

export const runtime = "nodejs";
export const maxDuration = 10;

/** Indexer halted: Blockfrost was rate-limited; do not enqueue scan jobs. */
export async function GET(req: Request) {
  const secret = process.env.CRON_SECRET;
  if (secret) {
    const auth = req.headers.get("authorization");
    if (auth !== `Bearer ${secret}`) {
      return NextResponse.json({ error: "unauthorized" }, { status: 401 });
    }
  }
  return NextResponse.json({ disabled: true, reason: "indexer halted" }, { status: 503 });
}
