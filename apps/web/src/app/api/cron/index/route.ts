import { NextResponse } from "next/server";
import { readAppNetwork } from "@aggro/tx";
import { runIndexer } from "@aggro/indexer";

export const runtime = "nodejs";
export const maxDuration = 300;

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
  const result = await runIndexer();
  console.info("[cron/index]", network, result);
  return NextResponse.json(result);
}
