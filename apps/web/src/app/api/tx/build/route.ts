import { NextResponse } from "next/server";
import type { TxIntent } from "@aggro/types";
import { readAppNetwork } from "@aggro/tx";
import { buildUnsignedTx } from "@aggro/tx/build";
import { makeChainClient } from "@aggro/tx/evolution";
import { allowRequest, requestClientKey } from "@/lib/rate-limit";

function publicBuildError(error: unknown): string {
  const message = error instanceof Error ? error.message.trim() : "";
  if (
    message &&
    message.length <= 200 &&
    !/[\r\n]/.test(message) &&
    !/password|secret|database_url|stack/i.test(message)
  ) {
    return message;
  }
  return "Transaction build failed.";
}

export const runtime = "nodejs";

type Body = {
  intent?: TxIntent;
  changeAddress?: string;
  addresses?: string[];
  stakeAddress?: string | null;
};

export async function POST(req: Request) {
  if (!allowRequest(`tx-build:${requestClientKey(req)}`, 20)) {
    return NextResponse.json({ error: "Too many requests." }, { status: 429 });
  }
  let body: Body;
  try {
    body = (await req.json()) as Body;
  } catch {
    return NextResponse.json({ error: "Invalid JSON" }, { status: 400 });
  }
  if (!body.intent || !body.changeAddress) {
    return NextResponse.json({ error: "intent and changeAddress are required" }, { status: 400 });
  }
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const client = makeChainClient(network);
  if (!client) {
    return NextResponse.json(
      { error: "Set OGMIOS_URL + KUPO_URL (Demeter) or a Blockfrost project id for this network." },
      { status: 503 },
    );
  }
  try {
    const built = await buildUnsignedTx({
      intent: body.intent,
      wallet: {
        changeAddress: body.changeAddress,
        addresses: body.addresses,
        stakeAddress: body.stakeAddress,
      },
      network,
      client,
    });
    return NextResponse.json(built);
  } catch (error) {
    console.error("[tx/build]", error);
    return NextResponse.json({ error: publicBuildError(error) }, { status: 400 });
  }
}
