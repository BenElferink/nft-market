import { NextResponse } from "next/server";
import { blockfrostProjectId, readAppNetwork } from "@aggro/tx";
import { makeBlockfrostClient } from "@aggro/tx/evolution";
import { assembleSignedCbor } from "@aggro/tx/witness";
import { submitSignedCbor } from "@aggro/tx/build";

export const runtime = "nodejs";

type Body = {
  unsignedCbor?: string;
  witnessCbor?: string;
  signedCbor?: string;
};

export async function POST(req: Request) {
  let body: Body;
  try {
    body = (await req.json()) as Body;
  } catch {
    return NextResponse.json({ error: "Invalid JSON" }, { status: 400 });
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
    const hash = await submitSignedCbor(makeBlockfrostClient(network, projectId), signed);
    return NextResponse.json({ hash, cbor: signed });
  } catch (error) {
    const message = error instanceof Error ? error.message : "Submit failed.";
    return NextResponse.json({ error: message }, { status: 400 });
  }
}
