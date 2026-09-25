import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MediaImage } from "./media-image";

afterEach(cleanup);

describe("MediaImage", () => {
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
