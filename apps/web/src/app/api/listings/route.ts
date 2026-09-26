import { NextResponse } from "next/server";
import { loadRecentListings, SHELL_LISTING_CAP } from "@aggro/indexer";

export const runtime = "nodejs";

export async function GET() {
  return NextResponse.json(await loadRecentListings(SHELL_LISTING_CAP));
}
