import { NextResponse } from "next/server";
import { loadLatestMintImage } from "@aggro/indexer";
import { chainFromSegment } from "@aggro/types";
import { sanitizePolicyId } from "@/lib/sanitize";

export const runtime = "nodejs";
export const revalidate = 120;

export async function GET(_req: Request, ctx: { params: Promise<{ chain: string; policy: string }> }) {
  const { chain: chainSegment, policy: raw } = await ctx.params;
  const chain = chainFromSegment(chainSegment);
  if (!chain) {
    return NextResponse.json({ error: "Unknown chain." }, { status: 404 });
  }
  const policy = sanitizePolicyId(raw);
  if (!policy) {
    return NextResponse.json({ error: "invalid policy id" }, { status: 400 });
  }
  const image = await loadLatestMintImage(policy, chain);
  return NextResponse.json({ image });
}
