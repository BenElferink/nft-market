import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render } from "@testing-library/react";
import { NftMedia } from "./nft-media";

afterEach(cleanup);

describe("NftMedia", () => {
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
  it("renders video, audio, html, and model from mime", () => {
    const { rerender, container } = render(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Clip" image="/demo/clip.webm" mime="video/webm" controls />
      </div>,
    );
    expect(container.querySelector("video")).toHaveAttribute("src", "/demo/clip.webm");
    expect(container.querySelector("video")).toHaveAttribute("preload", "metadata");

    rerender(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Tone" image="/demo/tone.wav" mime="audio/wav" controls />
      </div>,
    );
    expect(container.querySelector("audio")).toHaveAttribute("src", "/demo/tone.wav");
    expect(container.querySelector("audio")).toHaveAttribute("preload", "metadata");

    rerender(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Page" image="/demo/interactive.html" mime="text/html" controls />
      </div>,
    );
    expect(container.querySelector("iframe")).toHaveAttribute("src", "/demo/interactive.html");

    rerender(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Mesh" image="/hero.glb" mime="model/gltf-binary" controls />
      </div>,
    );
    expect(container.querySelector("video")).toBeNull();
    expect(container.textContent).toMatch(/3d/i);
  });

  it("skeletons raster media until the image loads", () => {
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
        <NftMedia seed="u" name="Page" image="/demo/interactive.html" mime="text/html" controls />
      </div>,
    );
    const frame = container.querySelector("iframe");
    expect(frame).toHaveAttribute("sandbox", "allow-scripts");
    expect(frame).toHaveAttribute("referrerPolicy", "no-referrer");
    rerender(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Clip" image="/demo/clip.webm" mime="video/webm" controls />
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

  it("passes optimized image variants and priority into detail media", () => {
    const delivery = { small: "https://images.example/small", large: "https://images.example/large" };
    const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
    const { container } = render(<NftMedia seed="asset" name="Art" image={`ipfs://${cid}`} delivery={delivery} sizes="50vw" priority controls />);
    expect(container.querySelector("img")).toHaveAttribute("src", delivery.large);
    expect(container.querySelector("img")).toHaveAttribute("sizes", "50vw");
    expect(container.querySelector("img")).toHaveAttribute("loading", "eager");
    expect(container.querySelector("img")).toHaveAttribute("fetchpriority", "high");
    expect(container.querySelector("img")).toHaveAttribute("srcset", `${delivery.small} 384w, ${delivery.large} 1024w`);
  });
});
