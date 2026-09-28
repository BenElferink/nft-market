import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { HeroBand } from "./hero-band";

const originalGetContext = HTMLCanvasElement.prototype.getContext;

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  HTMLCanvasElement.prototype.getContext = originalGetContext;
});

describe("HeroBand", () => {
  it("keeps copy in a left column and the nexus on a 24rem stage", () => {
    vi.stubGlobal(
      "matchMedia",
      (query: string) =>
        ({
          matches: query.includes("prefers-reduced-motion: reduce"),
          media: query,
          addEventListener: () => {},
          removeEventListener: () => {},
          addListener: () => {},
          removeListener: () => {},
          dispatchEvent: () => false,
        }) as MediaQueryList,
    );
    class FakeObserver {
      observe() {}
      disconnect() {}
      unobserve() {}
    }
    vi.stubGlobal("ResizeObserver", FakeObserver);
    vi.stubGlobal("IntersectionObserver", FakeObserver);
    vi.stubGlobal("MutationObserver", FakeObserver);
    HTMLCanvasElement.prototype.getContext = () => null;

    const { container } = render(
      <HeroBand>
        <h1>One feed.</h1>
      </HeroBand>,
    );
    const section = container.querySelector("section");
    expect(section).toHaveClass("md:min-h-[40rem]", "md:items-center");
    expect(container.querySelector(".hero-stage")).toHaveClass(
      "h-[24rem]",
      "-mx-4",
      "w-[calc(100%+2rem)]",
      "md:w-[76%]",
    );
    expect(screen.getByRole("heading", { name: "One feed." }).parentElement).toHaveClass(
      "mx-auto",
      "items-center",
      "text-center",
      "md:w-[28%]",
      "md:items-start",
      "md:text-left",
    );
    expect(screen.getByTestId("hero-nexus")).toBeInTheDocument();
  });
});
