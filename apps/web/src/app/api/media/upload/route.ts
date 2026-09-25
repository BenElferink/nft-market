import { NextResponse } from "next/server";
import { newMediaId, saveMedia } from "@/lib/media";
import { scanUpload, type UploadKind } from "@/lib/upload-scan";

export const runtime = "nodejs";

export async function POST(req: Request) {
  const form = await req.formData();
  const file = form.get("file");
  if (!(file instanceof File)) {
    return NextResponse.json({ error: "file required" }, { status: 400 });
  }
  const kind: UploadKind = form.get("kind") === "banner" ? "banner" : "logo";
  const bytes = new Uint8Array(await file.arrayBuffer());
  try {
    const scanned = scanUpload(file, bytes, kind);
    const id = newMediaId();
    await saveMedia(id, scanned.bytes, scanned.contentType);
    return NextResponse.json({ id, url: `/media/${id}` });
  } catch (error) {
    const message = error instanceof Error ? error.message : "invalid file";
    return NextResponse.json({ error: message }, { status: 400 });
  }
}
