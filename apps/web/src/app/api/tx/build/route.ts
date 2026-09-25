import { NextResponse } from "next/server";
import type { TxIntent } from "@aggro/types";
import { blockfrostProjectId, readAppNetwork } from "@aggro/tx";
import { buildUnsignedTx } from "@aggro/tx/build";
import { makeBlockfrostClient } from "@aggro/tx/evolution";

export const runtime = "nodejs";

type Body = {
  intent?: TxIntent;
  changeAddress?: string;
  addresses?: string[];
  stakeAddress?: string | null;
};

export async function POST(req: Request) {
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
  const projectId = blockfrostProjectId(network);
  if (!projectId) {
    return NextResponse.json(
      { error: "Blockfrost is not configured for this network." },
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
      client: makeBlockfrostClient(network, projectId),
    });
    return NextResponse.json(built);
  } catch (error) {
    const message = error instanceof Error ? error.message : "Transaction build failed.";
    return NextResponse.json({ error: message }, { status: 400 });
  }
}
