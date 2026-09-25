import { NextResponse } from "next/server";
import { renderArtSvg, type ArtKind } from "@/lib/art";

export const runtime = "nodejs";

export async function GET(req: Request, ctx: { params: Promise<{ seed: string }> }) {
  const { seed } = await ctx.params;
  const kindParam = new URL(req.url).searchParams.get("kind");
  const kind: ArtKind = kindParam === "banner" || kindParam === "logo" ? kindParam : "token";
  const svg = renderArtSvg(decodeURIComponent(seed), kind);
  return new NextResponse(svg, {
    headers: {
      "content-type": "image/svg+xml; charset=utf-8",
      "cache-control": "public, max-age=31536000, immutable",
    },
  });
}
