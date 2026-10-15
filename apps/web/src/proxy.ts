import { NextRequest, NextResponse } from "next/server";
import { contentSecurityPolicy } from "./lib/csp";

export function proxy(request: NextRequest) {
  const nonce = Buffer.from(crypto.randomUUID()).toString("base64");
  const csp = contentSecurityPolicy(nonce, process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro", process.env.NODE_ENV === "development");
  const headers = new Headers(request.headers);
  // Overwrite supplied values: a caller cannot choose the renderer's nonce.
  headers.set("x-nonce", nonce);
  headers.set("Content-Security-Policy", csp);
  const response = NextResponse.next({ request: { headers } });
  response.headers.set("Content-Security-Policy", csp);
  return response;
}

export const config = { matcher: ["/((?!_next/static|_next/image|_vercel/|favicon.ico).*)"] };
