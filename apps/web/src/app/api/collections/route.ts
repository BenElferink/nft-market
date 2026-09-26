import { NextResponse } from "next/server";
import { loadCollections } from "@aggro/indexer";

export const runtime = "nodejs";

export async function GET() {
  return NextResponse.json(await loadCollections());
}
