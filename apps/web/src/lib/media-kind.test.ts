import { describe, expect, it } from "vitest";
import { classifyMedia, extensionOf, listingFiles } from "./media-kind";

describe("classifyMedia", () => {
  it("reads image, video, audio, and odd files from the url", () => {
    expect(classifyMedia("https://cdn.example/a.png")).toBe("image");
    expect(classifyMedia("/media/x.GIF")).toBe("image");
    expect(classifyMedia("ipfs://Qm/clip.mp4")).toBe("video");
    expect(classifyMedia("https://cdn.example/loop.webm?w=800")).toBe("video");
    expect(classifyMedia("https://cdn.example/drop.mp3")).toBe("audio");
    expect(classifyMedia("hero.glb")).toBe("model");
    expect(classifyMedia("page.html")).toBe("html");
  });

  it("prefers mime when the url has no extension", () => {
    expect(classifyMedia("https://cdn.example/cid", "video/mp4")).toBe("video");
    expect(classifyMedia("https://cdn.example/cid", "audio/mpeg")).toBe("audio");
    expect(extensionOf("https://a/b/c.mp4?foo=1#x")).toBe("mp4");
  });

  it("uses explicit unsupported MIME for file actions while retaining recognized extensions", () => {
    expect(classifyMedia("ipfs://Qm/file.bin", "application/octet-stream")).toBe("unknown");
    expect(classifyMedia("/file.pdf", "application/pdf")).toBe("unknown");
    expect(classifyMedia("/clip.mp4", "application/octet-stream")).toBe("video");
    expect(classifyMedia("/art", "  ")).toBe("image");
  });

  it("treats extensionless marketplace art as an image", () => {
    expect(classifyMedia("/api/art/seed?kind=token")).toBe("image");
  });
});

describe("ipfs:// references classify like the equivalent gateway URL", () => {
  const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
  it.each([
    ["image.png?filename=x.png", "image"],
    ["image.png", "image"],
    ["art.webp", "image"],
    ["clip.mp4", "video"],
    ["track.mp3?filename=t.mp3", "audio"],
    ["model.glb", "model"],
    ["index.html", "html"],
    ["", "image"],
    ["?filename=x.png", "image"],
  ])("%s", (tail, kind) => {
    const path = tail && !tail.startsWith("?") ? `/${tail}` : tail;
    expect(classifyMedia(`ipfs://${cid}${path}`)).toBe(kind);
    expect(classifyMedia(`ipfs://${cid}${path}`)).toBe(classifyMedia(`https://gateway.pinata.cloud/ipfs/${cid}${path}`));
    expect(classifyMedia(`ipfs://${cid}${path}`, "application/octet-stream")).toBe(classifyMedia(`https://gateway.pinata.cloud/ipfs/${cid}${path}`, "application/octet-stream"));
  });
});

describe("listingFiles", () => {
  it("dedupes an image stored as an old gateway URL against its ipfs:// files entry", () => {
    const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
    expect(listingFiles({ image: `https://gateway.pinata.cloud/ipfs/${cid}/a.png`, files: [{ src: `ipfs://${cid}/a.png` }, { src: `ipfs://${cid}/b.mp3` }] }))
      .toEqual([{ src: `https://gateway.pinata.cloud/ipfs/${cid}/a.png` }, { src: `ipfs://${cid}/b.mp3` }]);
  });
  it("prepends the primary image and skips duplicate srcs", () => {
    expect(listingFiles({ image: "/a.svg" })).toEqual([{ src: "/a.svg" }]);
    expect(
      listingFiles({
        image: "/a.svg",
        files: [
          { src: "/a.svg", mime: "image/svg+xml" },
          { src: "/clip.webm", mime: "video/webm", name: "Video" },
        ],
      }),
    ).toEqual([
      { src: "/a.svg" },
      { src: "/clip.webm", mime: "video/webm", name: "Video" },
    ]);
  });
});
