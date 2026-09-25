import { NextResponse } from "next/server";
import { fetchAdaUsdRate } from "@/lib/ada-usd";

export const runtime = "nodejs";
export const revalidate = 120;

export async function GET() {
  const usdPerAda = await fetchAdaUsdRate();
  if (usdPerAda == null) {
    return NextResponse.json({ usdPerAda: null }, { status: 503 });
  }
  return NextResponse.json({ usdPerAda });
}
