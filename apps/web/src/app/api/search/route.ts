import { NextResponse } from "next/server";
import { searchMarket } from "@aggro/indexer";

export const runtime = "nodejs";

export async function GET(req: Request) {
  const query = new URL(req.url).searchParams.get("q") ?? "";
  return NextResponse.json(await searchMarket(query));
}
