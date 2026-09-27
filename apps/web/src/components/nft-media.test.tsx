import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render } from "@testing-library/react";
import { NftMedia } from "./nft-media";

afterEach(cleanup);

describe("NftMedia", () => {
  it("renders video, audio, html, and model from mime", () => {
    const { rerender, container } = render(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Clip" image="/demo/clip.webm" mime="video/webm" controls />
      </div>,
    );
    expect(container.querySelector("video")).toHaveAttribute("src", "/demo/clip.webm");

    rerender(
      <div className="relative h-40 w-40">
        <NftMedia seed="u" name="Tone" image="/demo/tone.wav" mime="audio/wav" controls />
      </div>,
    );
    expect(container.querySelector("audio")).toHaveAttribute("src", "/demo/tone.wav");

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
    expect(frame).toHaveAttribute("sandbox", "allow-scripts allow-popups-to-escape-sandbox");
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
});
