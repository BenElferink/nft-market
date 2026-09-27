import { NextResponse } from "next/server";
import { loadCollections, loadCollectionsByPolicyIds } from "@aggro/indexer";

export const runtime = "nodejs";

export async function GET() {
  return NextResponse.json(await loadCollections());
}

export async function POST(req: Request) {
  const body = (await req.json().catch(() => null)) as { policyIds?: unknown } | null;
  const ids = Array.isArray(body?.policyIds)
    ? body.policyIds.filter((id): id is string => typeof id === "string").slice(0, 240)
    : [];
  return NextResponse.json({ collections: await loadCollectionsByPolicyIds(ids) });
}
