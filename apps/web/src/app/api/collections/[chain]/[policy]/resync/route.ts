import { send } from "@vercel/queue";
import { NextResponse } from "next/server";
import {
  MESSAGE_RETENTION_SECONDS,
  indexerTopic,
  prepareCollectionResync,
  type IndexerJob,
} from "@aggro/indexer";
import { chainFromSegment } from "@aggro/types";
import { sanitizePolicyId } from "@/lib/sanitize";

export const runtime = "nodejs";

export async function POST(
  _req: Request,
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
  const result = await prepareCollectionResync(policy, chain);
  if (!result.ok) {
    return NextResponse.json({ error: result.error }, { status: result.status });
  }
  await send<IndexerJob>(indexerTopic(result.job.type), result.job, {
    idempotencyKey: result.idempotencyKey,
    retentionSeconds: MESSAGE_RETENTION_SECONDS,
  });
  return NextResponse.json({ queued: true });
}
