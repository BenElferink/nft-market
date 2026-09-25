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

  it("treats extensionless marketplace art as an image", () => {
    expect(classifyMedia("/api/art/seed?kind=token")).toBe("image");
  });
});

describe("listingFiles", () => {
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
