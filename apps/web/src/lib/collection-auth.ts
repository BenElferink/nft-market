import { NextResponse } from "next/server";
import { verifyCollectionSignature } from "@/lib/cip30-sign";

export function unauthorizedCollection(
  body: Record<string, unknown>,
  message: string,
  ownerStakeKey: string,
): NextResponse | null {
  const signature = body.signature;
  const key = body.key;
  if (typeof signature !== "string" || typeof key !== "string" || !signature || !key) {
    return NextResponse.json({ error: "Sign with the collection owner wallet." }, { status: 401 });
  }
  if (
    !verifyCollectionSignature({
      message,
      signatureHex: signature,
      keyHex: key,
      ownerStakeKey,
    })
  ) {
    return NextResponse.json({ error: "Wallet signature rejected." }, { status: 403 });
  }
  return null;
}
