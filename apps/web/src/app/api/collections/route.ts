import { NextResponse } from "next/server";
import { loadCatalog } from "@aggro/indexer";

export const runtime = "nodejs";

export async function GET() {
  return NextResponse.json((await loadCatalog()).collections);
}
