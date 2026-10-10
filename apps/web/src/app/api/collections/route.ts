import { NextResponse } from "next/server";
import { loadCollections, loadCollectionsByPolicyIds } from "@aggro/indexer";

export const runtime = "nodejs";

export async function GET(req: Request) {
  const url = new URL(req.url);
  const requested = Number(url.searchParams.get("limit") ?? "200");
  const limit = Number.isFinite(requested) ? Math.min(Math.max(Math.floor(requested), 1), 500) : 200;
  return NextResponse.json(await loadCollections(limit));
}

export async function POST(req: Request) {
  const body = (await req.json().catch(() => null)) as { policyIds?: unknown } | null;
  const ids = Array.isArray(body?.policyIds)
    ? body.policyIds.filter((id): id is string => typeof id === "string").slice(0, 240)
    : [];
  return NextResponse.json({ collections: await loadCollectionsByPolicyIds(ids) });
}
