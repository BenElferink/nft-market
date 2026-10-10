import { NextResponse } from "next/server";
import { chainFromSegment } from "@aggro/types";
import { loadAssetHolder, parseAssetUnit } from "@/lib/asset-holder";
import { allowRequest, requestClientKey } from "@/lib/rate-limit";

export const runtime = "nodejs";

const EMPTY = { address: null, stakeAddress: null };

export async function GET(request: Request, ctx: { params: Promise<{ chain: string; unit: string }> }) {
  if (!allowRequest(`owner:${requestClientKey(request)}`, 60)) {
    return NextResponse.json({ error: "Too many requests." }, { status: 429 });
  }
  const { chain: chainSegment, unit: unitSegment } = await ctx.params;
  const chain = chainFromSegment(chainSegment);
  if (!chain) return NextResponse.json({ error: "Unknown chain." }, { status: 404 });
  const unit = decodeURIComponent(unitSegment);
  if (!parseAssetUnit(unit)) {
    return NextResponse.json({ error: "Invalid asset." }, { status: 400 });
  }
  if (chain !== "cardano") {
    return NextResponse.json(EMPTY, { headers: { "cache-control": "no-store" } });
  }
  const holder = await loadAssetHolder(chain, unit);
  return NextResponse.json(holder ?? EMPTY, { headers: { "cache-control": "no-store" } });
}
