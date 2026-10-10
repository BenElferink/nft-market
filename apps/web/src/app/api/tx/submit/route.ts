import { NextResponse } from "next/server";
import { readAppNetwork } from "@aggro/tx";
import { makeChainClient } from "@aggro/tx/evolution";
import { assembleSignedCbor } from "@aggro/tx/witness";
import { submitSignedCbor } from "@aggro/tx/build";
import { allowRequest, requestClientKey } from "@/lib/rate-limit";

export const runtime = "nodejs";

type Body = {
  unsignedCbor?: string;
  witnessCbor?: string;
  signedCbor?: string;
};

export async function POST(req: Request) {
  if (!allowRequest(`tx-submit:${requestClientKey(req)}`, 20)) {
    return NextResponse.json({ error: "Too many requests." }, { status: 429 });
  }
  let body: Body;
  try {
    body = (await req.json()) as Body;
  } catch {
    return NextResponse.json({ error: "Invalid JSON" }, { status: 400 });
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
    const signed =
      body.signedCbor ??
      (body.unsignedCbor && body.witnessCbor
        ? assembleSignedCbor(body.unsignedCbor, body.witnessCbor).cbor
        : null);
    if (!signed) {
      return NextResponse.json(
        { error: "signedCbor or unsignedCbor+witnessCbor is required" },
        { status: 400 },
      );
    }
    const hash = await submitSignedCbor(client, signed);
    return NextResponse.json({ hash, cbor: signed });
  } catch (error) {
    console.error("[tx/submit]", error);
    return NextResponse.json({ error: "Submit failed." }, { status: 400 });
  }
}
