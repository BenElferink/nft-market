import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render } from "@testing-library/react";
import { NftMedia } from "./nft-media";

beforeEach(() => { vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.aggro.pro"); });
afterEach(() => { cleanup(); vi.unstubAllEnvs(); });

const fileUnit = `${"a".repeat(56)}01`;
const fileRef = { unit: fileUnit, index: 2 };
const fileUrl = `https://api.aggro.pro/ipfs/asset/${fileUnit}/files/2`;

describe("NftMedia", () => {
  it("keeps the critical banner eager while allowing native decode scheduling", () => {
    const { getByRole } = render(<NftMedia seed="collection" name="Collection banner" image="/banner.png" kind="banner" priority />);
    expect(getByRole("img")).toHaveAttribute("src", "/banner.png");
    expect(getByRole("img")).toHaveAttribute("loading", "eager");
    expect(getByRole("img")).toHaveAttribute("fetchpriority", "high");
    expect(getByRole("img")).toHaveAttribute("decoding", "auto");
  });
  it.each([
    { kind: "logo" as const, stock: "logo" },
    { compact: true, stock: "token" },
    { kind: "banner" as const, stock: "banner" },
    { kind: "token" as const, stock: "token" },
  ])("uses the matching stock artwork for exhausted image media %j", ({ stock, ...props }) => {
    const { container, getByRole, queryByText } = render(<NftMedia seed="small" name="Small media" image="/small.png" {...props} />);
    fireEvent.error(container.querySelector("img")!);
    expect(getByRole("status", { name: "Small media unavailable" }).querySelector("img")).toHaveAttribute("src", `/art/${stock}.svg`);
    expect(queryByText("Media unavailable")).toBeNull();
    expect(queryByText("◇")).toBeNull();
  });
  it("keeps detail recovery actions over the artwork and retries the original source", () => {
    const { container, getByRole } = render(<NftMedia seed="asset" name="Artwork" image="/missing.png" controls fit="contain" />);
    fireEvent.error(getByRole("img"));
    expect(container.querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(container.querySelector("img")).toHaveClass("object-contain");
    expect(getByRole("link", { name: "Open original" })).toHaveAttribute("href", "/missing.png");
    fireEvent.click(getByRole("button", { name: "Retry media" }));
    expect(getByRole("img", { name: "Artwork" })).toHaveAttribute("src", "/missing.png");
  });
  it("renders video, audio, html, and model from mime through the files route", () => {
    const { rerender, container } = render(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Clip" image="/demo/clip.webm" mime="video/webm" file={fileRef} controls />
      </div>,
    );
    expect(container.querySelector("video")).toHaveAttribute("src", fileUrl);
    expect(container.querySelector("video")).toHaveAttribute("preload", "metadata");

    rerender(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Tone" image="/demo/tone.wav" mime="audio/wav" file={fileRef} controls />
      </div>,
    );
    expect(container.querySelector("audio")).toHaveAttribute("src", fileUrl);
    expect(container.querySelector("audio")).toHaveAttribute("preload", "metadata");

    rerender(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Page" image="/demo/interactive.html" mime="text/html" file={fileRef} controls />
      </div>,
    );
    expect(container.querySelector("iframe")).toHaveAttribute("src", `${fileUrl}/`);

    rerender(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Mesh" image="/hero.glb" mime="model/gltf-binary" controls />
      </div>,
    );
    expect(container.querySelector("video")).toBeNull();
    expect(container.textContent).toMatch(/3d/i);
  });

  it("shows the poster and Media unavailable for audio and video without a file reference", () => {
    const { container, getByRole, rerender } = render(<NftMedia seed="u" name="Clip" image="/demo/clip.webm" mime="video/webm" controls />);
    expect(container.querySelector("video")).toBeNull();
    expect(container.querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(getByRole("status", { name: "Clip unavailable" })).toHaveTextContent("Media unavailable");
    rerender(<NftMedia seed="u" name="Tone" image={`ipfs://${"Qm".padEnd(46, "a")}/a.mp3`} mime="audio/mpeg" controls />);
    expect(container.querySelector("audio")).toBeNull();
    expect(getByRole("status", { name: "Tone unavailable" })).toHaveTextContent("Media unavailable");
    expect(container.innerHTML).not.toMatch(/\/ipfs\/(?!asset\/)/);
  });

  it("shows the poster and a badge, with no frame or link, for HTML and files without a file reference", () => {
    const { container, queryByRole, rerender } = render(<NftMedia seed="u" name="Page" image="/demo/interactive.html" mime="text/html" controls />);
    expect(container.querySelector("iframe")).toBeNull();
    expect(container.querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(container.textContent).toMatch(/html/i);
    rerender(<NftMedia seed="u" name="File" image="https://files.example/file.bin" mime="application/octet-stream" controls />);
    expect(queryByRole("link")).toBeNull();
    expect(container.querySelector("img")).toHaveAttribute("src", "/art/token.svg");
  });

  it("renders native images immediately with a skeleton while pending", () => {
    const { container } = render(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Alpha" image="/hero.svg" />
      </div>,
    );
    const img = container.querySelector("img");
    expect(img).toHaveAttribute("alt", "Alpha");
    expect(img).toHaveAttribute("loading", "lazy");
    expect(img).toHaveAttribute("decoding", "async");
    expect(container.querySelector("[data-testid=media-skeleton]")).toBeInTheDocument();
    fireEvent.load(img!);
    expect(container.querySelector("[data-testid=media-skeleton]")).toBeNull();
  });

  it("sandboxes HTML and never autoplays a controls video", () => {
    const { container, rerender } = render(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Page" image="/demo/interactive.html" mime="text/html" file={fileRef} controls />
      </div>,
    );
    const frame = container.querySelector("iframe");
    expect(frame).toHaveAttribute("sandbox", "allow-scripts");
    expect(frame).toHaveAttribute("referrerPolicy", "no-referrer");
    rerender(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Clip" image="/demo/clip.webm" mime="video/webm" file={fileRef} controls />
      </div>,
    );
    expect(container.querySelector("video")).toHaveAttribute("controls");
    expect(container.querySelector("video")?.hasAttribute("autoplay")).toBe(false);
  });

  it("badges non-image thumbs instead of embedding media", () => {
    const { container } = render(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Clip" image="/demo/clip.webm" mime="video/webm" variant="thumb" />
      </div>,
    );
    expect(container.querySelector("video")).toBeNull();
    expect(container.textContent).toMatch(/video/i);
  });

  it("passes the priority into detail media and never emits an API /ipfs/{cid} source", () => {
    const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
    const { container } = render(<NftMedia seed="asset" name="Art" image={`ipfs://${cid}`} sizes="50vw" priority controls />);
    expect(container.querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(container.querySelector("img")).toHaveAttribute("sizes", "50vw");
    expect(container.querySelector("img")).toHaveAttribute("loading", "eager");
    expect(container.querySelector("img")).toHaveAttribute("fetchpriority", "high");
    expect(container.querySelector("img")).not.toHaveAttribute("srcset");
  });
});

const mediaCid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";

describe("NftMedia API delivery", () => {
  it.each(["audio", "video"] as const)("uses one files-route source for %s and retries it only after explicit action", kind => {
    const { container, getByRole, queryByRole, rerender } = render(<NftMedia seed="u" name="Playback" image={`ipfs://${mediaCid}/media?filename=Art%20One`} mime={`${kind}/mp4`} file={fileRef} controls />);
    const primary = container.querySelector(kind)!;
    expect(primary).toHaveAttribute("src", fileUrl);
    expect(primary).toHaveAttribute("preload", "metadata");
    expect(primary).not.toHaveAttribute("crossorigin");
    expect(primary.getAttribute("src")).not.toMatch(/pinata|token/i);
    fireEvent.loadedData(primary);
    fireEvent.error(primary);
    expect(container.querySelector(kind)).toBeNull();
    expect(getByRole("status", { name: "Playback unavailable" })).toBeInTheDocument();
    fireEvent.click(getByRole("button", { name: "Retry media" }));
    const retried = container.querySelector(kind)!;
    expect(retried).not.toBe(primary);
    expect(retried).toHaveAttribute("src", fileUrl);
    fireEvent.error(primary); fireEvent.loadedData(primary);
    expect(container.querySelector(kind)).toBe(retried);
    expect(queryByRole("status")).toBeNull();
    rerender(<NftMedia seed="u" name="New playback" image="/replacement.mp4" mime={`${kind}/mp4`} file={{ unit: fileUnit, index: 5 }} controls />);
    fireEvent.error(retried); fireEvent.loadedData(retried);
    expect(container.querySelector(kind)).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${fileUnit}/files/5`);
    fireEvent.error(container.querySelector(kind)!);
    expect(getByRole("status", { name: "New playback unavailable" })).toBeInTheDocument();
  });

  it("recognizes cached video data during mount", () => {
    const ready = vi.spyOn(HTMLMediaElement.prototype, "readyState", "get").mockReturnValue(HTMLMediaElement.HAVE_CURRENT_DATA);
    try {
      const { container } = render(<NftMedia seed="u" name="Cached clip" image="/cached.mp4" file={fileRef} controls />);
      expect(container.querySelector("video")).toHaveAttribute("src", fileUrl);
      expect(container.querySelector("[data-testid=media-skeleton]")).toBeNull();
    } finally { ready.mockRestore(); }
  });

  it("keeps a pending API video native until ready and clears pending state after terminal error", () => {
    const { container, getByRole } = render(<NftMedia seed="u" name="Clip" image={`ipfs://${mediaCid}`} mime="video/mp4" file={fileRef} controls />);
    const primary = container.querySelector("video")!;
    expect(container.querySelector("[data-testid=media-skeleton]")).toBeInTheDocument();
    fireEvent.loadedData(primary);
    expect(container.querySelector("[data-testid=media-skeleton]")).toBeNull();
    fireEvent.error(primary);
    expect(container.querySelector("[data-testid=media-skeleton]")).toBeNull();
    fireEvent.click(getByRole("button", { name: "Retry media" }));
    fireEvent.loadedData(primary);
    expect(container.querySelector("[data-testid=media-skeleton]")).toBeInTheDocument();
    fireEvent.loadedData(container.querySelector("video")!);
    expect(container.querySelector("[data-testid=media-skeleton]")).toBeNull();
  });

  it("renders one isolated HTML API frame without client gateway controls", () => {
    const { container, queryByRole, rerender } = render(<NftMedia seed="u" name="HTML" image={`ipfs://${mediaCid}/index.html?filename=Art%20One`} mime="text/html" file={fileRef} controls />);
    const primary = container.querySelector("iframe")!;
    expect(primary).toHaveAttribute("src", `${fileUrl}/`);
    expect(primary).toHaveAttribute("sandbox", "allow-scripts");
    expect(primary).toHaveAttribute("referrerpolicy", "no-referrer");
    expect(queryByRole("button")).toBeNull();
    fireEvent.error(primary);
    expect(container.querySelector("iframe")).toBe(primary);
    rerender(<NftMedia seed="u" name="New HTML" image={`ipfs://${mediaCid}/new.html`} mime="text/html" file={{ unit: fileUnit, index: 4 }} controls />);
    const replacement = container.querySelector("iframe")!;
    expect(replacement).not.toBe(primary);
    expect(replacement).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${fileUnit}/files/4/`);
    fireEvent.load(primary);
    expect(container.querySelector("[data-testid=media-skeleton]")).toBeInTheDocument();
    fireEvent.load(replacement);
    expect(container.querySelector("[data-testid=media-skeleton]")).toBeNull();
  });

  it.each(["application/octet-stream", "model/gltf-binary"])("gives %s files one files-route link", mime => {
    const { getAllByRole, getByRole } = render(<NftMedia seed="u" name="File" image={`ipfs://${mediaCid}/file.bin?filename=Art%20One`} mime={mime} file={fileRef} controls />);
    expect(getAllByRole("link")).toHaveLength(1);
    expect(getByRole("link", { name: "Open file" })).toHaveAttribute("href", fileUrl);
  });

  it("loads an extra image file through the files route and never the unit-less IPFS path", () => {
    const { container } = render(<NftMedia seed="u" name="Extra" image={`ipfs://${mediaCid}/two.png`} file={fileRef} controls />);
    expect(container.querySelector("img")).toHaveAttribute("src", fileUrl);
    const thumb = render(<NftMedia seed="u" name="Extra thumb" image={`ipfs://${mediaCid}/two.png`} file={fileRef} />);
    expect(thumb.container.querySelector("img")).toHaveAttribute("src", fileUrl);
  });

  it.each(["audio/mpeg", "video/mp4", "text/html"])("never mounts thumbnail players or gateway controls for %s", mime => {
    const { container, queryByRole } = render(<NftMedia seed="u" name="Thumb" image={`ipfs://${mediaCid}`} mime={mime} />);
    expect(container.querySelector("audio, video, iframe")).toBeNull();
    expect(queryByRole("button")).toBeNull();
  });
});

describe("NftMedia asset route", () => {
  const unit = "b".repeat(56) + "48656c64";
  const base = `https://api.aggro.pro/ipfs/asset/${unit}`;
  const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";

  it("serves cards from thumb256 with a 512 candidate and native lazy loading", () => {
    const { container } = render(<NftMedia seed="u" name="Card" image={`ipfs://${cid}/one.png`} unit={unit} sizes="50vw" />);
    const img = container.querySelector("img")!;
    expect(img).toHaveAttribute("src", `${base}/thumb256`);
    expect(img).toHaveAttribute("srcset", `${base}/thumb256 256w, ${base}/thumb512 512w`);
    expect(img).toHaveAttribute("sizes", "50vw");
    expect(img).toHaveAttribute("loading", "lazy");
    expect(img).not.toHaveAttribute("crossorigin");
  });

  it("serves detail artwork from large with eager loading and no srcset", () => {
    const { container } = render(<NftMedia seed="u" name="Hero" image={`ipfs://${cid}/one.png`} unit={unit} controls priority />);
    const img = container.querySelector("img")!;
    expect(img).toHaveAttribute("src", `${base}/large`);
    expect(img).not.toHaveAttribute("srcset");
    expect(img).toHaveAttribute("loading", "eager");
  });

  it.each([
    ["video", { image: "ipfs://" + cid + "/a.mp4", mime: "video/mp4", controls: true }, "video"],
    ["audio", { image: "ipfs://" + cid + "/a.mp3", mime: "audio/mpeg", controls: true }, "audio"],
    ["html", { image: "ipfs://" + cid + "/a.html", mime: "text/html", controls: true }, "iframe"],
  ])("never loads %s through the image variants or an /ipfs/{cid} path with only a unit", (_name, props, selector) => {
    const { container } = render(<NftMedia seed="u" name="Rich" unit={unit} {...props} />);
    expect(container.querySelector(selector)).toBeNull();
    expect(container.innerHTML).not.toContain("/ipfs/");
  });

  it("keeps non-image thumbnails as stock previews", () => {
    const { container } = render(<NftMedia seed="u" name="Clip" image={`ipfs://${cid}/a.mp4`} mime="video/mp4" unit={unit} />);
    expect(container.innerHTML).not.toContain("/ipfs/asset/");
  });

  it.each([
    ["no unit", { image: `ipfs://${cid}/one.png` }, "/art/token.svg"],
    ["a non-hex unit", { image: `ipfs://${cid}/one.png`, unit: "nope" }, "/art/token.svg"],
    ["collection art", { image: `ipfs://${cid}/one.png`, kind: "logo" as const }, "/art/logo.svg"],
    ["an owner upload", { image: "/media/abc123" }, "/media/abc123"],
    ["a data URI", { image: "data:image/png;base64,AAAA" }, "data:image/png;base64,AAAA"],
  ])("never emits an /ipfs/ request for %s", (_name, props, expected) => {
    const withUnit = "unit" in props ? props : { ...props, unit: props.kind || props.image.startsWith("/") || props.image.startsWith("data:") ? unit : undefined };
    const { container } = render(<NftMedia seed="u" name="Legacy" {...withUnit} />);
    expect(container.querySelector("img")!.getAttribute("src")).toBe(expected);
    expect(container.querySelector("img")).not.toHaveAttribute("srcset");
  });

  it("sends a failed card straight to stock art without retry controls", () => {
    const { container, getByRole, queryByRole } = render(<NftMedia seed="u" name="Card" image={`ipfs://${cid}/one.png`} unit={unit} />);
    fireEvent.error(container.querySelector("img")!);
    const status = getByRole("status", { name: "Card unavailable" });
    expect(status.querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(status.querySelector("img")).not.toHaveAttribute("srcset");
    expect(queryByRole("button")).toBeNull();
    expect(container.querySelectorAll(`img[src*="/ipfs/"]`)).toHaveLength(0);
  });

  it("retries the same large URL on detail and opens the original", () => {
    const { container, getByRole } = render(<NftMedia seed="u" name="Hero" image={`ipfs://${cid}/one.png`} unit={unit} controls />);
    fireEvent.error(container.querySelector("img")!);
    expect(getByRole("link", { name: "Open original" })).toHaveAttribute("href", `${base}/original`);
    fireEvent.click(getByRole("button", { name: "Retry media" }));
    expect(getByRole("img", { name: "Hero" })).toHaveAttribute("src", `${base}/large`);
    fireEvent.error(getByRole("img", { name: "Hero" }));
    expect(getByRole("status", { name: "Hero unavailable" }).querySelector("img")).toHaveAttribute("src", "/art/token.svg");
  });

  describe("API files route", () => {
    const unit = `${"a".repeat(56)}01`;
    const file = { unit, index: 3 };
    const base = `https://api.aggro.pro/ipfs/asset/${unit}/files/3`;

    it("loads HTML through the files route directory form, still sandboxed without referrer", () => {
      const image = `ipfs://${cid}/index.html`;
      const { container } = render(<NftMedia seed="u" name="Page" image={image} mime="text/html" file={file} controls />);
      const frame = container.querySelector("iframe");
      expect(frame).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${file.unit}/files/${file.index}/`);
      expect(frame).toHaveAttribute("sandbox", "allow-scripts");
      expect(frame).toHaveAttribute("referrerPolicy", "no-referrer");
    });

    it("serves audio and video through the bare file URL", () => {
      const { container, rerender } = render(<NftMedia seed="u" name="Clip" image={`ipfs://${cid}/a.mp4`} mime="video/mp4" file={file} controls />);
      expect(container.querySelector("video")).toHaveAttribute("src", base);
      rerender(<NftMedia seed="u" name="Tone" image={`https://gateway.pinata.cloud/ipfs/${cid}/a.mp3`} mime="audio/mpeg" file={file} controls />);
      expect(container.querySelector("audio")).toHaveAttribute("src", base);
    });

    it.each([
      ["no file reference", undefined],
      ["an invalid unit", { unit: "not-a-unit", index: 0 }],
      ["a negative index", { unit, index: -1 }],
      ["an index beyond the route", { unit, index: 256 }],
    ])("shows the poster with %s and loads nothing", (_name, ref) => {
      const image = `ipfs://${cid}/index.html`;
      const { container, rerender } = render(<NftMedia seed="u" name="Page" image={image} mime="text/html" file={ref} controls />);
      expect(container.querySelector("iframe")).toBeNull();
      expect(container.querySelector("img")).toHaveAttribute("src", "/art/token.svg");
      rerender(<NftMedia seed="u" name="Clip" image="/clip.webm" mime="video/webm" file={ref} controls />);
      expect(container.querySelector("video")).toBeNull();
      expect(container.textContent).toContain("Media unavailable");
    });

    it("leaves image media on the image variants and never on the files route", () => {
      const { container } = render(<NftMedia seed="u" name="Art" image={`ipfs://${cid}/a.png`} unit={unit} file={file} controls />);
      expect(container.querySelector("img")).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${unit}/large`);
    });

    it("shows only a badge for HTML and video thumbnails", () => {
      const { container } = render(<NftMedia seed="u" name="Page" image="/p.html" mime="text/html" file={file} variant="thumb" />);
      expect(container.querySelector("iframe")).toBeNull();
      expect(container.textContent).toMatch(/html/i);
    });

    it("shows unavailable on the first files-route error with retry on the same source and no fallback", () => {
      const { container, getByRole } = render(<NftMedia seed="u" name="Clip" image={`ipfs://${cid}/a.mp4`} mime="video/mp4" file={file} controls />);
      expect(container.querySelector("video")).toHaveAttribute("src", base);
      fireEvent.error(container.querySelector("video")!);
      expect(getByRole("status", { name: "Clip unavailable" })).toBeInTheDocument();
      fireEvent.click(getByRole("button", { name: "Retry media" }));
      expect(container.querySelector("video")).toHaveAttribute("src", base);
      expect(container.innerHTML).not.toMatch(/\/ipfs\/(?!asset\/)/);
    });
  });
});
