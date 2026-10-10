import { NextResponse } from "next/server";
import {
  beginCollectionResync,
  enqueueIndexerJob,
  indexerTopic,
  loadCollectionByPolicy,
  prepareCollectionResync,
} from "@aggro/indexer";
import { chainFromSegment, SERVICE_STAKE_KEY } from "@aggro/types";
import { unauthorizedCollection } from "@/lib/collection-auth";
import { collectionResyncMessage } from "@/lib/cip30-sign";
import { stakeAddressFrom } from "@/lib/cardano-address";
import { sanitizePolicyId } from "@/lib/sanitize";

export const runtime = "nodejs";

export async function POST(
  req: Request,
  ctx: { params: Promise<{ chain: string; policy: string }> },
) {
  const { chain: chainSegment, policy: raw } = await ctx.params;
  const chain = chainFromSegment(chainSegment);
  if (!chain) {
    return NextResponse.json({ error: "Unknown chain." }, { status: 404 });
  }
  const policy = sanitizePolicyId(raw);
  if (!policy) {
    return NextResponse.json({ error: "invalid policy id" }, { status: 400 });
  }
  const body = (await req.json().catch(() => null)) as Record<string, unknown> | null;
  const existing = await loadCollectionByPolicy(policy, chain);
  const owner = existing?.ownerStakeKey ?? stakeAddressFrom(existing?.ownerAddress) ?? SERVICE_STAKE_KEY;
  const denied = unauthorizedCollection(body ?? {}, collectionResyncMessage(chain, policy), owner);
  if (denied) return denied;
  const result = await prepareCollectionResync(policy, chain);
  if (!result.ok) {
    return NextResponse.json({ error: result.error }, { status: result.status });
  }
  try {
    await enqueueIndexerJob(indexerTopic(result.job.type), result.job, {
      idempotencyKey: result.idempotencyKey,
    });
  } catch (error) {
    console.error("[resync]", error);
    return NextResponse.json({ error: "indexer queue unavailable" }, { status: 503 });
  }
  await beginCollectionResync(policy, chain);
  return NextResponse.json({ queued: true });
}
