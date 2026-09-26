import { NextResponse } from "next/server";
import { loadRecentOffers, SHELL_LISTING_CAP } from "@aggro/indexer";

export const runtime = "nodejs";

export async function GET() {
  return NextResponse.json(await loadRecentOffers(SHELL_LISTING_CAP));
}
