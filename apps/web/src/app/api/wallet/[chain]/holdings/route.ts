import { NextResponse } from "next/server";
import { chainFromAddress, chainFromSegment } from "@aggro/types";
import { sanitizeAddress } from "@/lib/sanitize";
import { loadWalletHoldings } from "@/lib/wallet-holdings";
import { stakeAddressFrom } from "@/lib/cardano-address";
import { allowRequest, requestClientKey } from "@/lib/rate-limit";

export const runtime = "nodejs";

export async function GET(request: Request, ctx: { params: Promise<{ chain: string }> }) {
  if (!allowRequest(`holdings:${requestClientKey(request)}`, 30)) {
    return NextResponse.json({ error: "Too many requests." }, { status: 429 });
  }
  const { chain: chainSegment } = await ctx.params;
  const chain = chainFromSegment(chainSegment);
  if (!chain) {
    return NextResponse.json({ error: "Unknown chain." }, { status: 404 });
  }
  const address = sanitizeAddress(new URL(request.url).searchParams.get("address"));
  if (!address) {
    return NextResponse.json({ error: "Invalid address." }, { status: 400 });
  }
  if (chainFromAddress(address) !== chain) {
    return NextResponse.json({ error: "Address does not belong to this chain." }, { status: 400 });
  }
  if (chain === "cardano" && stakeAddressFrom(address)?.toLowerCase() !== address.toLowerCase()) {
    return NextResponse.json({ error: "Use the wallet stake key." }, { status: 400 });
  }
  if (chain !== "cardano") {
    return NextResponse.json({
      assets: [],
      addresses: [address],
      stakeAddress: null,
      reason: "chain-soon",
    });
  }
  return NextResponse.json(await loadWalletHoldings(address));
}
