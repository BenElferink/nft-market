import { NextResponse } from "next/server";
import { readMedia } from "@/lib/media";

export const runtime = "nodejs";

export async function GET(_req: Request, ctx: { params: Promise<{ id: string }> }) {
  const { id: raw } = await ctx.params;
  const id = raw.replace(/[^A-Za-z0-9_-]/g, "").slice(0, 80);
  if (!id) {
    return NextResponse.json({ error: "not found" }, { status: 404 });
  }
  const file = await readMedia(id);
  if (!file) {
    return NextResponse.json({ error: "not found" }, { status: 404 });
  }
  return new NextResponse(Buffer.from(file.bytes), {
    headers: {
      "content-type": file.contentType,
      "cache-control": "public, max-age=31536000, immutable",
    },
  });
}
