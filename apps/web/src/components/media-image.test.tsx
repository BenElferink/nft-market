import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { imageLoadState, MediaImage } from "./media-image";

afterEach(cleanup);

describe("imageLoadState", () => {
  it("detects cached and failed images", () => {
    const pending = document.createElement("img");
    Object.defineProperty(pending, "complete", { value: false });
    expect(imageLoadState(pending)).toBe("pending");

    const cached = document.createElement("img");
    Object.defineProperty(cached, "complete", { value: true });
    Object.defineProperty(cached, "naturalWidth", { value: 120 });
    expect(imageLoadState(cached)).toBe("ready");

    const broken = document.createElement("img");
    Object.defineProperty(broken, "complete", { value: true });
    Object.defineProperty(broken, "naturalWidth", { value: 0 });
    expect(imageLoadState(broken)).toBe("failed");
  });
});

describe("MediaImage", () => {
  it("skips the skeleton when the image is already cached on mount", () => {
    const origCreateElement = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation((tag, options) => {
      const el = origCreateElement(tag, options);
      if (tag === "img") {
        Object.defineProperty(el, "complete", { value: true, configurable: true });
        Object.defineProperty(el, "naturalWidth", { value: 120, configurable: true });
      }
      return el;
    });

    render(
      <div className="relative h-10 w-10">
        <MediaImage src="/cached.png" alt="Cached" className="h-full w-full" />
      </div>,
    );

    expect(screen.queryByTestId("media-skeleton")).not.toBeInTheDocument();
    vi.restoreAllMocks();
  });

  it("covers the image with a skeleton until load, then removes it", () => {
    const { container } = render(
      <div className="relative h-10 w-10">
        <MediaImage src="/art.svg" alt="Alpha" className="h-full w-full" />
      </div>,
    );
    const img = screen.getByRole("img", { name: "Alpha" });
    expect(screen.getByTestId("media-skeleton")).toBeInTheDocument();
    fireEvent.load(img);
    expect(screen.queryByTestId("media-skeleton")).not.toBeInTheDocument();
    expect(container.querySelector("img")).toBe(img);
  });

  it("folds generated art onto the locked stock url", () => {
    render(
      <div className="relative h-10 w-10">
        <MediaImage src="/api/art/unique-unit?kind=token" alt="Stock" />
      </div>,
    );
    expect(screen.getByRole("img", { name: "Stock" })).toHaveAttribute(
      "src",
      "/api/art/aggro-chain?kind=token",
    );
  });

  it("hides the image and skeleton when loading fails", () => {
    const { container } = render(
      <div className="relative h-10 w-10">
        <MediaImage src="/missing.png" alt="Gone" />
      </div>,
    );
    fireEvent.error(screen.getByRole("img", { name: "Gone" }));
    expect(container.querySelector("img")).toBeNull();
    expect(screen.queryByTestId("media-skeleton")).not.toBeInTheDocument();
  });
});
